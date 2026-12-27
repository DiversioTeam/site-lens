package report

import (
	"cmp"
	"encoding/json"
	"math"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func issueCodeDeltas(baseCodes, targetCodes map[string]int) []IssueCodeDelta {
	allCodes := make(map[string]bool)
	for code := range baseCodes {
		allCodes[code] = true
	}
	for code := range targetCodes {
		allCodes[code] = true
	}
	var codeDeltas []IssueCodeDelta
	for code := range allCodes {
		bc := baseCodes[code]
		tc := targetCodes[code]
		if bc == tc {
			continue
		}
		def, _ := extract.IssueRuleDefinition(code)
		title := def.Title
		if title == "" {
			title = code
		}
		cat := def.Category
		if cat == "" {
			cat = seo.IssueCategoryTechnical
		}
		codeDeltas = append(codeDeltas, IssueCodeDelta{
			Code:        code,
			Title:       title,
			Category:    cat,
			BaseCount:   bc,
			TargetCount: tc,
			Delta:       tc - bc,
		})
	}
	sort.Slice(codeDeltas, func(i, j int) bool {
		absI := int(math.Abs(float64(codeDeltas[i].Delta)))
		absJ := int(math.Abs(float64(codeDeltas[j].Delta)))
		if absI != absJ {
			return absI > absJ
		}
		return codeDeltas[i].Code < codeDeltas[j].Code
	})

	return codeDeltas
}

// Compare compares measured subjects only. A crawl budget changes the sample,
// but it does not change the meaning of an observation shared by both runs.
func Compare(base, target RunSnapshot) RunDiff {
	return compare(indexRun(base), indexRun(target))
}

func compare(base, target evidence) RunDiff {
	diff := RunDiff{ScoreModel: ScoreModel,
		GeneratorVersion: GeneratorVersion,
		BaseRunID:        base.run.RunID, BaseCreatedAt: base.run.CreatedAt,
		TargetRunID: target.run.RunID, TargetCreatedAt: target.run.CreatedAt,
	}
	reason, note := compatibility(base, target)
	diff.DiscoveryNote = note
	if reason != "" {
		diff.IncompatibleReason = reason
		diff.ScoreUnavailableReason = reason
		return diff
	}
	baseCov, oldBroken, _ := buildCoverage(base)
	targetCov, newBroken, _ := buildCoverage(target)
	_, _, baseCodes, baseGroups := buildIssueGroups(base)
	_, _, targetCodes, targetGroups := buildIssueGroups(target)
	diff.Totals = &ComparisonTotals{BasePages: len(base.distinct), TargetPages: len(target.distinct), BaseIssues: issueCount(baseCodes), TargetIssues: issueCount(targetCodes)}
	diff.SavedPagesDelta = len(target.distinct) - len(base.distinct)
	diff.BrokenURLsDelta = len(newBroken) - len(oldBroken)
	diff.TotalIssuesDelta = diff.Totals.TargetIssues - diff.Totals.BaseIssues
	diff.IssueCodeDeltas = issueCodeDeltas(baseCodes, targetCodes)
	diff.compareURLs(base, target, oldBroken, newBroken)
	diff.compareFindings(base, target)

	switch {
	case base.unavailableReason() != "":
		diff.ScoreUnavailableReason = "Baseline run — " + base.unavailableReason()
	case target.unavailableReason() != "":
		diff.ScoreUnavailableReason = "Target run — " + target.unavailableReason()
	case diff.ComparablePages == 0:
		diff.ScoreUnavailableReason = "No shared HTML pages"
	case slices.ContainsFunc(target.run.Pages, func(p PageFact) bool { return base.capturedLess(target, p.URL) || target.capturedLess(base, p.URL) }):
		diff.ScoreUnavailableReason = olderCrawl
	case diff.URLCounts.Unobserved > 0 && !onlyOmittedAliases(base, target, diff):
		diff.ScoreUnavailableReason = "Some baseline URLs were not retested"
	default:
		before := computeHealthScores(baseCov.forScore(), base.scoreGroups(baseGroups), "")
		after := computeHealthScores(targetCov.forScore(), target.scoreGroups(targetGroups), "")
		if (diff.URLCounts.Unobserved > 0 || diff.URLCounts.Added > 0) && baseCodes["page_alias"] != targetCodes["page_alias"] {
			diff.ScoreUnavailableReason = "Check the same addresses again to compare the search score"
		} else if before.SEO == nil || after.SEO == nil || !sameSearchPages(base, target) {
			diff.ScoreUnavailableReason = "Search, AI search and overall scores cannot be compared. The pages for the search checks changed or none were left"
		} else {
			diff.OverallScoreDelta = new(*after.Overall - *before.Overall)
			diff.SEOScoreDelta = new(*after.SEO - *before.SEO)
		}
		diff.TechnicalScoreDelta = new(*after.Technical - *before.Technical)
		diff.A11yScoreDelta = new(*after.Accessibility - *before.Accessibility)
		if diff.SEOScoreDelta != nil && before.AIGEO != nil && after.AIGEO != nil {
			diff.AIGEOScoreDelta = new(*after.AIGEO - *before.AIGEO)
		}
		// A warning that only became uncertain must not look like progress.
		if *after.Accessibility > *before.Accessibility && slices.ContainsFunc(diff.FindingChanges, func(k FindingChange) bool { return namesOnly(k.Code) && k.Change == "unobserved" }) {
			diff.A11yScoreDelta, diff.OverallScoreDelta = nil, nil
			diff.ScoreUnavailableReason = cmp.Or(diff.ScoreUnavailableReason, "A script or a style rule may name a control that had no name. Check it in a browser")
		}
	}
	return diff
}

func sameSearchPages(a, b evidence) bool {
	if ruleNumber(a.ruleVersion()) < 24 {
		return true
	}
	return sameOpenPages(a, b) && sameOpenPages(b, a)
}

func sameOpenPages(a, b evidence) bool {
	for key, addresses := range a.addresses {
		if len(b.addresses[key]) > 0 && (len(addresses) > 1 || len(b.addresses[key]) > 1) {
			continue
		}
		for _, url := range addresses {
			if q, ok := b.pages[url]; !ok || q.NoIndex {
				return false
			}
		}
	}
	return true
}

// URL coverage still reports every omitted address. A second copy of
// content that was retested need not block a page score comparison.
func onlyOmittedAliases(a, b evidence, d RunDiff) bool {
	if d.URLCounts.Unobserved != len(d.UnobservedURLs) {
		return false
	}
	for _, url := range d.UnobservedURLs {
		key := a.identity[url]
		if key == "" || b.distinct[key] == "" || len(a.addresses[key]) < 2 || a.pages[url].NoIndex {
			return false
		}
	}
	return true
}

// Keep unknown configuration keys in the comparison. The full configuration
// stays private and no raw parameter values appear in mismatch reasons.
func profile(raw string) (map[string]any, bool) {
	cfg := map[string]any{}
	if strings.TrimSpace(raw) != "" && (json.Unmarshal([]byte(raw), &cfg) != nil || cfg == nil) {
		return nil, false
	}
	for _, k := range []string{"audit", "audit_out", "site_profile", "validator_version", "capture_validators", "revalidate_run_id", "max_urls", "max_depth", "max_requests", "max_requests_per_origin", "max_bytes", "max_duration_seconds", "source_revision", "delay", "timeout", "retries", "concurrency"} {
		delete(cfg, k)
	}
	delete(cfg, "original_seed_url")
	key := "seed_url"
	if raw, ok := cfg[key].(string); ok {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			// Compare only the spelling of the seed. Keep query values and escaped slashes intact.
			path := u.EscapedPath()
			if path == "" || !strings.HasSuffix(path, "/") {
				u.Path += "/"
				if u.RawPath != "" {
					u.RawPath += "/"
				}
			}
			cfg[key] = u.String()
		}
	}
	return cfg, true
}

func compatibility(a, b evidence) (reason, note string) {
	switch {
	case a.run.SiteID != b.run.SiteID || !strings.EqualFold(a.run.BaseDomain, b.run.BaseDomain):
		return "Different sites", ""
	case a.run.NormalizationVersion != b.run.NormalizationVersion:
		return "Different URL normalization versions", ""
	case incompleteRules(a.ruleVersion()) || incompleteRules(b.ruleVersion()) || a.ruleVersion() != b.ruleVersion():
		return "Incompatible rule evaluations. Re-evaluate both runs with --re-eval", ""
	}
	before, okBefore := profile(a.run.ConfigJSON)
	after, okAfter := profile(b.run.ConfigJSON)
	return compareProfiles(before, after, okBefore && okAfter)
}

func compareProfiles(before, after map[string]any, valid bool) (reason, note string) {
	if !valid {
		return "Could not read the saved crawl settings. Start a new crawl", ""
	}
	const discovery = "discover_sitemaps"
	for _, cfg := range []map[string]any{before, after} {
		if v, exists := cfg[discovery]; exists {
			if _, ok := v.(bool); !ok {
				return "Could not read the sitemap setting (discover_sitemaps). Start a new crawl", ""
			}
		}
	}
	if (before[discovery] == true) != (after[discovery] == true) {
		note = "The two crawls found their pages in different ways. Only one looked for sitemaps in robots.txt."
	}
	delete(before, discovery)
	delete(after, discovery)
	if reflect.DeepEqual(before, after) {
		return "", note
	}
	return "The " + differentSetting(before, after) + " differs. Use the same setting for both crawls", ""
}

// Compare unknown settings too, but never print private keys or values.
func differentSetting(a, b map[string]any) string {
	for _, setting := range []struct{ key, label string }{
		{"seed_url", "starting address"}, {"original_seed_url", "original starting address"},
		{"user_agent", "crawler name"}, {"accept_language", "requested language"},
		{"follow_redirects", "choice to follow redirects"}, {"respect_robots", "choice to follow robots.txt"},
		{"crawl_external", "choice to visit other sites"}, {"sitemap_urls", "list of sitemaps"},
		{"inventory_digest", "list of required pages"}, {"filter_digest", "address filter"},
		{"include_rules", "list of addresses to include"}, {"exclude_rules", "list of addresses to exclude"},
		{"render", "browser plan"}, {"entity_profiles", "list of entities"},
		{"locale_profile", "language profile"}, {"locale_thresholds", "language threshold"},
		{"normalization_version", "address comparison version"},
	} {
		av, ao := a[setting.key]
		bv, bo := b[setting.key]
		if ao != bo || !reflect.DeepEqual(av, bv) {
			return setting.label + " (" + setting.key + ")"
		}
	}
	if !reflect.DeepEqual(a["growth"], b["growth"]) {
		x, _ := a["growth"].(map[string]any)
		y, _ := b["growth"].(map[string]any)
		for _, key := range []string{"max_calendar_pages", "max_session_paths", "max_query_variants", "query_parameters", "templates"} {
			if !reflect.DeepEqual(x[key], y[key]) {
				return "limit on repeated addresses (crawl.growth." + key + ")"
			}
		}
		return "limit on repeated addresses (crawl.growth)"
	}
	return "saved crawl configuration"
}

func (e evidence) withdrawn(url string) bool {
	a := e.attempts[url]
	return e.run.Dispositions[url] == "withdrawn" || (a.StatusCode != nil && *a.StatusCode == 410)
}

func (e evidence) moved(url string) bool {
	a := e.attempts[url]
	return redirected(a) && a.StatusCode != nil && *a.StatusCode < 400 && !seo.AttemptStatus(a.ErrorType).IsRedirectFailure() && e.observedSuccess(url) && a.FinalURL != "" && a.FinalURL != url
}

// Include observed pages, HTTP failures and other actual requests. A URL
// that was only discovered or blocked cannot establish a prior success.
func (d *RunDiff) compareURLs(base, target evidence, oldBroken, newBroken []BrokenURLEntry) {
	before := make(map[string]bool)
	for u := range base.pages {
		before[u] = true
	}
	for u, a := range base.attempts {
		if !base.excluded(a) {
			before[u] = true
		}
	}
	oldFailures, newFailures := make(map[string]bool), make(map[string]bool)
	for _, entry := range oldBroken {
		oldFailures[entry.URL] = true
	}
	for _, entry := range newBroken {
		u := entry.URL
		newFailures[u] = true
		switch {
		case oldFailures[u]:
			d.StillBrokenURLs = append(d.StillBrokenURLs, u)
		case base.observedSuccess(u):
			d.NewlyBrokenURLs = append(d.NewlyBrokenURLs, u)
		default:
			d.FirstSeenBrokenURLs = append(d.FirstSeenBrokenURLs, u)
		}
	}

	for u := range target.pages {
		if _, ok := base.pages[u]; ok {
			d.ComparablePages++
		} else {
			d.AddedURLs = append(d.AddedURLs, u)
		}
	}
	for u := range before {
		_, wasPage := base.pages[u]
		a := target.attempts[u]
		switch {
		case target.withdrawn(u):
			d.WithdrawnURLs = append(d.WithdrawnURLs, u)
			if wasPage {
				d.RemovedURLs = append(d.RemovedURLs, u)
			}
		case target.moved(u):
			if !base.moved(u) || base.attempts[u].FinalURL != a.FinalURL {
				d.MovedURLs = append(d.MovedURLs, URLMove{From: u, To: a.FinalURL})
			}
		case newFailures[u]:

			if wasPage && a.StatusCode != nil && *a.StatusCode == 404 {
				d.RemovedURLs = append(d.RemovedURLs, u)
			}
		case target.observedSuccess(u) && !redirected(a):
			if _, forwards := target.forward[u]; oldFailures[u] && forwards && !target.landed(u) {
				d.UnobservedBrokenURLs = append(d.UnobservedBrokenURLs, u)
			} else if oldFailures[u] {
				d.FixedBrokenURLs = append(d.FixedBrokenURLs, u)
			}
		default:
			d.UnobservedURLs = append(d.UnobservedURLs, u)
			if wasPage && target.closed(a) {
				d.NowClosedURLs = append(d.NowClosedURLs, u)
			}
			if oldFailures[u] {
				d.UnobservedBrokenURLs = append(d.UnobservedBrokenURLs, u)
			}
		}
	}
	d.URLCounts = URLChangeCounts{
		Added: len(d.AddedURLs), Removed: len(d.RemovedURLs), Moved: len(d.MovedURLs),
		Withdrawn: len(d.WithdrawnURLs), Unobserved: len(d.UnobservedURLs),
		NewlyBroken: len(d.NewlyBrokenURLs), FirstSeenBroken: len(d.FirstSeenBrokenURLs),
		StillBroken: len(d.StillBrokenURLs), FixedBroken: len(d.FixedBrokenURLs),
		UnobservedBroken: len(d.UnobservedBrokenURLs), NowClosed: len(d.NowClosedURLs),
	}
	for _, list := range []*[]string{
		&d.AddedURLs, &d.RemovedURLs, &d.WithdrawnURLs, &d.UnobservedURLs,
		&d.NewlyBrokenURLs, &d.FirstSeenBrokenURLs, &d.StillBrokenURLs, &d.FixedBrokenURLs, &d.UnobservedBrokenURLs, &d.NowClosedURLs,
	} {
		sort.Strings(*list)
		if len(*list) > maxDiffURLExamples {
			*list = (*list)[:maxDiffURLExamples]
		}
	}
	sort.Slice(d.MovedURLs, func(i, j int) bool { return d.MovedURLs[i].From < d.MovedURLs[j].From })
	if len(d.MovedURLs) > maxDiffURLExamples {
		d.MovedURLs = d.MovedURLs[:maxDiffURLExamples]
	}
}

// Reconstruct grouped findings from structured inputs. Details are presentation
// strings containing a bounded sample and cannot identify every target.
func (e evidence) findingKeys() map[FindingChange]bool {
	keys := make(map[FindingChange]bool)
	for _, issue := range e.run.Issues {
		// Training access is a publisher choice. Its count remains in issue deltas.
		if issue.Code == extract.IssueCodeAITrainingCrawlerBlocked {
			continue
		}
		k := FindingChange{Scope: subjectScope(issue.Code), URL: issue.URL, Code: issue.Code}
		matched := false
		record := func(target string) {
			k.Target = target
			keys[k] = true
			matched = true
		}
		switch k.Code {
		case extract.IssueCodeSearchCrawlerBlocked, extract.IssueCodeAITrainingCrawlerBlocked, extract.IssueCodeAISearchCrawlerBlocked:
			if sc := e.run.SiteAIReadiness; sc != nil {
				for _, policy := range sc.Crawlers {
					if crawlerRule(policy) == k.Code && policy.Blocked() {
						record(policy.UserAgent + " " + policy.Target)
					}
				}
			}
		case extract.IssueCodeUnlabelledLink:
			a := e.pages[k.URL].Accessible
			for _, target := range slices.Concat(a.UnnamedTargets, a.HiddenTargets) {
				record(target)
			}
		case extract.IssueCodeMissingImageAlt:
			for url, alt := range e.imageAlt[k.URL] {
				if alt == altMissing {
					record(url)
				}
			}
		case extract.IssueCodeCanonicalDiffers, extract.IssueCodeCanonicalHostDiffers:
			record(e.pages[k.URL].CanonicalURL)
		case extract.IssueCodeTemplateVariableLeak:
			// A known placeholder in one place must not cover a new one elsewhere.
			fields, _, _ := strings.Cut(strings.TrimPrefix(issue.Details, "fields="), " ")
			for field := range strings.SplitSeq(fields, ",") {
				record(field)
			}
		case extract.IssueCodeMultipleTitles:
			// A report asks to remove the extra title first. A comparison still
			// needs the state of the one that search engines read.
			page := e.pages[k.URL]
			if code, _ := extract.TitleProblem(page.Title); code != "" && !(page.NoIndex && extract.SearchOnly(code)) {
				keys[FindingChange{Scope: k.Scope, URL: k.URL, Code: code}] = true
			}
		case extract.IssueCodeBrokenInternalLink, extract.IssueCodeInternalLinkToRedirect, extract.IssueCodeInternalLinkToNoncanonical, extract.IssueCodeEmptyAnchorText:
			for url, link := range e.links[k.URL] {
				if e.linkFailed(k.Code, url, link) {
					record(url)
				}
			}
		}
		if !matched {
			record("")
		}
	}
	return keys
}

func crawlerRule(policy seo.AICrawlerPolicy) string {
	switch policy.Role {
	case seo.CrawlerRoleWeb:
		return extract.IssueCodeSearchCrawlerBlocked
	case seo.AICrawlerRoleTraining:
		return extract.IssueCodeAITrainingCrawlerBlocked
	case seo.AICrawlerRoleSearch:
		return extract.IssueCodeAISearchCrawlerBlocked
	default:
		return ""
	}
}

func (e evidence) linkFailed(code, url string, l linkTarget) bool {
	if !e.linkObserved(code, url, l) {
		return false
	}
	a := e.attempts[url]
	switch code {
	case extract.IssueCodeEmptyAnchorText:
		return l.emptyAnchor
	case extract.IssueCodeBrokenInternalLink:
		return e.broken(a)
	case extract.IssueCodeInternalLinkToRedirect:
		return redirected(a) && !e.broken(a) && a.status() < 400 && (a.StatusCode != nil || a.ErrorType == "")
	case extract.IssueCodeInternalLinkToNoncanonical:
		canonical := e.pages[url].CanonicalURL
		return canonical != "" && canonical != url
	}
	return false
}

// knows reports whether this run settled what became of every page. An
// address that now forwards or fails can no longer be a copy.
func (e evidence) knows(pages map[string]PageFact) bool {
	for u := range pages {
		_, read := e.pages[u]
		_, forwards := e.forward[u]
		a, asked := e.attempts[u]
		if !read && !forwards && !e.moved(u) && !e.withdrawn(u) && !(asked && e.broken(a)) {
			return false
		}
	}
	return true
}

const olderCrawl = "One of the two crawls comes from an older version that checked less of each page. Compare two crawls of this version"

// capturedLess reports that only the later capture of a page has the facts that
// rules version 27 added: buttons by role, and names that are only invisible
// characters or icons.
func (e evidence) capturedLess(later evidence, url string) bool {
	before, known := e.pages[url]
	return known && before.Accessible.Capture < 27 && later.pages[url].Accessible.Capture >= 27
}

func namesOnly(code string) bool {
	return code == extract.IssueCodeUnnamedButton || code == extract.IssueCodeUnlabelledLink || code == extract.IssueCodeUnlabelledFormField || code == "placeholder_only_field"
}

// repaired checks a repair that another part of the page can feign. Controls are
// only counted, and links to a script share one address.
func (e evidence) repaired(k FindingChange, before PageFact) string {
	page := e.pages[k.URL]
	switch k.Code {
	case extract.IssueCodeUnnamedButton, extract.IssueCodeUnlabelledFormField, "placeholder_only_field":
		was, is := before.Accessible.Controls, page.Accessible.Controls
		if was == nil || is == nil {
			break
		}
		all, faults, left, unsure := was.Buttons, was.UnnamedButtons, is.Buttons, is.UnsureButtons-was.UnsureButtons
		if k.Code != extract.IssueCodeUnnamedButton {
			all, faults, left, unsure = was.Fields, was.UnlabelledFields, is.Fields, is.UnsureFields-was.UnsureFields
		}
		if k.Code == "placeholder_only_field" {
			faults = was.PlaceholderOnly
		}
		switch {
		case unsure > 0:
			return "unobserved"
		case left-(all-faults) < faults:
			return "withdrawn"
		}
	case extract.IssueCodeUnlabelledLink:
		if extract.ScriptTarget(k.Target) && slices.Contains(before.Accessible.NamedTargets, k.Target) {
			return "withdrawn"
		}
	}
	return "fixed"
}

// A missing finding can mean an improvement, a removed subject, or missing
// facts. Only the first is a verified fix.
func (e evidence) missingFinding(k FindingChange, fullCohort bool) string {
	if k.Scope == "site" {
		sc := e.run.SiteAIReadiness
		if sc == nil || sc.BaseURL != k.URL {
			return "unobserved"
		}
		if k.Code == extract.IssueCodeLLMSTxtMissing && sc.LLMSTxtStatus >= 200 && sc.LLMSTxtStatus < 400 && sc.LLMSTxtBytes > 0 && sc.LLMSTxtKind == "text" {
			return "fixed"
		}
		for _, p := range sc.Crawlers {
			if crawlerRule(p) == k.Code && p.UserAgent+" "+p.Target == k.Target && p.AccessKnown() && !p.Blocked() {
				return "fixed"
			}
		}
		return "unobserved"
	}
	if e.withdrawn(k.URL) {
		return "withdrawn"
	}
	if e.moved(k.URL) {
		return "moved"
	}
	page, ok := e.pages[k.URL]
	if !ok {
		return "unobserved"
	}
	if page.NoIndex && extract.SearchOnly(k.Code) && ruleNumber(e.ruleVersion()) >= 23 {
		return "excluded_from_search"
	}
	switch k.Code {
	case "page_alias", extract.IssueCodeCanonicalCycle, extract.IssueCodeDuplicateTitle, extract.IssueCodeDuplicateMetaDescription, extract.IssueCodeDuplicateContentNormalized:
		if !fullCohort {
			return "unobserved"
		}
	case extract.IssueCodeCanonicalMissing:
		// The finding about a copy asks for the same tag.
		if page.CanonicalURL == "" && page.CanonicalCount == 0 {
			return "still_failing"
		}
	case extract.IssueCodeCanonicalDiffers, extract.IssueCodeCanonicalHostDiffers:
		// The two addresses alone prove which host is preferred.
		if k.Code == extract.IssueCodeCanonicalHostDiffers && extract.CanonicalOnOwnHost(page.URL, page.CanonicalURL) {
			break
		}
		// The rule stays silent when the other address was not read this time.
		if _, read := e.pages[page.CanonicalURL]; page.CanonicalURL != "" && page.CanonicalURL != page.URL && !read {
			return "unobserved"
		}
	case "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", extract.IssueCodeCanonicalTargetBroken:
		if page.CanonicalURL == "" && page.CanonicalCount > 0 {
			return "unobserved" // Nobody can read the new address.
		}
		if page.CanonicalURL == "" || page.CanonicalURL == page.URL {
			return "fixed" // The page points nowhere else.
		}
	case extract.IssueCodeNoSnippet, extract.IssueCodeNoindexRobotsMeta, extract.IssueCodeXRobotsNoindex:
		if !page.DirectivesObserved {
			return "unobserved"
		}
		if k.Code == extract.IssueCodeNoSnippet && page.NoSnippet || k.Code != extract.IssueCodeNoSnippet && page.NoIndex {
			return "still_failing"
		}
	case extract.IssueCodeUnlabelledLink:
		if !page.Accessible.LinkNamesEvaluated || k.Target == "" || !page.Accessible.LinkTargetsObserved {
			return "unobserved"
		}
		if slices.Contains(page.Accessible.SkippedTargets, k.Target) {
			return "unobserved" // Such as a link that screen readers skip now.
		}
		if !slices.Contains(page.Accessible.NamedTargets, k.Target) {
			return "withdrawn"
		}
	case extract.IssueCodeMissingImageAlt:
		// A template can be a leftover, or a script fills it in later.
		if e.imageAlt[k.URL][k.Target] == altPresent {
			return "fixed"
		}
		return "unobserved"
	case extract.IssueCodeBrokenInternalLink, extract.IssueCodeInternalLinkToRedirect, extract.IssueCodeInternalLinkToNoncanonical, extract.IssueCodeEmptyAnchorText:
		if k.Target == "" {
			return "unobserved"
		}
		link, exists := e.links[k.URL][k.Target]
		if !exists {
			return "withdrawn"
		}
		if !e.linkObserved(k.Code, k.Target, link) {
			return "unobserved"
		}
		if k.Code != extract.IssueCodeEmptyAnchorText {
			if e.moved(k.Target) {
				return "moved"
			}
			_, forwards := e.forward[k.Target]
			if !e.observedSuccess(k.Target) || redirected(e.attempts[k.Target]) || forwards && !e.landed(k.Target) {
				return "unobserved"
			}
		}
		return "fixed"
	}
	if !e.eligible(page, k.Code) {
		return "unobserved"
	}
	return "fixed"
}

// replacement judges what stands in the place of a missing part. A placeholder
// or a dead address does not do the job, and a different rule names it.
func (e evidence) replacement(k FindingChange) string {
	page := e.pages[k.URL]
	switch k.Code {
	case extract.IssueCodeMissingTitle:
		if extract.EmptyTitle(page.Title) || len(extract.TemplateFields(page.Title, "")) > 0 {
			return "still_failing"
		}
	case extract.IssueCodeCanonicalTargetBroken, "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", extract.IssueCodeCanonicalCycle, extract.IssueCodeCanonicalConflict, extract.IssueCodeCanonicalInvalid:
		if page.CanonicalURL == "" && !e.misdirected[page.URL] {
			break // The page names no other address any more.
		}
		fallthrough
	case extract.IssueCodeCanonicalMissing:
		a, asked := e.attempts[page.CanonicalURL]
		other, read := e.pages[page.CanonicalURL]
		switch {
		case e.misdirected[page.URL]:
			return "still_failing"
		case page.CanonicalURL == page.URL:
		case page.CanonicalURL == "" || asked && (e.broken(a) || redirected(a)):
			return "still_failing"
		case !read || other.NoIndex || !e.observedSuccess(page.CanonicalURL):
			return "unobserved"
		}
	case "page_alias":
		// The addresses can all remain, with only one left open to search.
		same := 0
		for u := range e.pages {
			if e.subject(u) == e.subject(k.URL) {
				same++
			}
		}
		if same > 1 && len(e.addresses[e.subject(k.URL)]) < 2 {
			return "excluded_from_search"
		}
	}
	return "fixed"
}

func (d *RunDiff) compareFindings(base, target evidence) {
	before, after := base.comparison(target), target.comparison(base)
	d.FindingCounts, d.open = make(map[string]int), make(map[string]bool)
	add := func(k FindingChange, change string) {
		k.Change = change
		d.FindingCounts[change]++
		d.FindingChanges = append(d.FindingChanges, k)
	}
	known := target.knows(base.pages)
	for k, u := range before.chosen {
		page := k
		judge := func(u string) string {
			k.URL = u
			if namesOnly(k.Code) && target.capturedLess(base, u) {
				return "unobserved" // The target did not look for it.
			}
			if state := target.missingFinding(k, known); state != "fixed" {
				return state
			}
			if state := target.repaired(k, base.pages[u]); state != "fixed" {
				return state
			}
			if namesOnly(k.Code) && base.capturedLess(target, u) {
				return "unobserved" // This version may know a name that was there before.
			}
			return target.replacement(k)
		}
		for _, u := range before.pages[page] {
			k.URL = u
			open := after.rows[k]
			if !open {
				state := judge(u) // A link that was removed leaves nothing open.
				open = state == "still_failing" || state == "unobserved"
			}
			if open {
				d.open[k.Code+" "+u] = true
			}
		}
		if still, ok := before.remains(page, after); ok {
			k.URL = still
			add(k, "still_failing")
		} else {
			change, copies := judge(u), before.pages[page]
			if k.Code == "page_alias" {
				copies = nil
			}
			slices.Sort(copies)
			// Begin with a copy that was repaired, whatever its address.
			for _, other := range copies {
				if (change == "still_failing" || change == "unobserved") && target.pages[other].URL != "" && judge(other) == "fixed" {
					u, change = other, "fixed"
				}
			}
			k.URL = u
			add(k, change)
			// A repair at one address says nothing about a copy that nobody read.
			for _, other := range copies {
				if change != "fixed" || other == u {
					continue
				}
				if state := judge(other); state == "unobserved" || state == "still_failing" {
					add(k, state)
				}
			}
		}
	}
	for k, u := range after.chosen {
		if _, ok := after.remains(k, before); ok {
			continue
		}
		k.URL = u
		if namesOnly(k.Code) && (base.capturedLess(target, u) || target.capturedLess(base, u)) {
			add(k, "first_seen") // The other crawl judged names in another way.
			continue
		}
		switch base.missingFinding(k, base.run.Exhausted() || base.knows(target.pages)) {
		case "fixed":
			add(k, "introduced")
		case "still_failing":
			// The same effective restriction moved between the header and HTML.
			continue
		default:
			add(k, "first_seen")
		}
	}
	sort.Slice(d.FindingChanges, func(i, j int) bool {
		a, b := d.FindingChanges[i], d.FindingChanges[j]
		if a.Change != b.Change {
			return a.Change < b.Change
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.URL != b.URL {
			return a.URL < b.URL
		}
		return a.Target < b.Target
	})
}

// CountsTargets reports whether the comparison includes individual destinations.
func (d RunDiff) CountsTargets() bool {
	for _, f := range d.FindingChanges {
		if f.Target != "" && f.Code != extract.IssueCodeTemplateVariableLeak && f.Code != extract.IssueCodeCanonicalDiffers && f.Code != extract.IssueCodeCanonicalHostDiffers {
			return true
		}
	}
	return false
}

// comparedFindings holds the findings of one run for a comparison with another.
type comparedFindings struct {
	rows   map[FindingChange]bool     // by address
	pages  map[FindingChange][]string // by page, with the addresses that fail
	chosen map[FindingChange]string   // the address shown for each page
}

// Compare a shared example of each finding. A restriction or a broken
// preference seen only at an omitted address cannot be called repaired.
func (e evidence) comparison(other evidence) comparedFindings {
	c := comparedFindings{e.findingKeys(), map[FindingChange][]string{}, map[FindingChange]string{}}
	for k := range c.rows {
		u := k.URL
		if k.Scope == "page" {
			k.URL = e.subject(u)
		}
		c.pages[k] = append(c.pages[k], u)
		prev, ok := c.chosen[k]
		shared := other.pages[u].URL != ""
		priorShared := other.pages[prev].URL != ""
		if !ok || shared && !priorShared || shared == priorShared && u < prev {
			c.chosen[k] = u
		}
	}
	return c
}

// remains names an address at which the finding about page k is still true in
// the other run. Either the same address fails in both runs, or the page has
// not changed and fails at one of its other addresses.
func (c comparedFindings) remains(k FindingChange, other comparedFindings) (string, bool) {
	still := ""
	for _, u := range c.pages[k] {
		row := k
		row.URL = u
		if other.rows[row] && (still == "" || u < still) {
			still = u
		}
	}
	if still != "" {
		return still, true
	}
	u, same := other.chosen[k]
	return u, same
}
