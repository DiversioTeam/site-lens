package report

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	maxIssueExamplesPerGroup = 10
	maxReferringPagesSample  = 5
	maxPriorityFixes         = 12
	maxDiffURLExamples       = 50
)

// Build produces a complete, deterministic ReportData from one RunSnapshot plus
// optional baseline run, historical trend runs, and analytics snapshots.
func Build(current RunSnapshot, opts BuildOptions) ReportData {
	generatedAt := strings.TrimSpace(opts.GeneratedAt)
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	progress := seo.SummarizeCrawl(current.Scheduled, current.Attempted, current.SavedPagesCount, current.CompletionReason, current.Dispositions)
	current.CompletionReason = progress.Reason
	currentEvidence := indexRun(current)
	ruleVersion := strings.TrimSpace(opts.RuleVersion)
	if ruleVersion == "" {
		ruleVersion = currentEvidence.ruleVersion()
	}
	currentEvidence.run.RuleVersion = ruleVersion
	schemaVersion := strings.TrimSpace(opts.SchemaVersion)
	if schemaVersion == "" {
		schemaVersion = "8"
	}

	coverage, brokenURLs, closed := buildCoverage(currentEvidence)
	sevCounts, catCounts, codeCounts, groups := buildIssueGroups(currentEvidence)
	scoreGroups := currentEvidence.scoreGroups(groups)
	health := computeHealthScores(coverage.forScore(), scoreGroups, currentEvidence.unavailableReason())
	aiGEO := buildAIGEOSummary(currentEvidence, codeCounts)
	a11y := buildAccessibilitySummary(currentEvidence, codeCounts)
	var runtime seo.RuntimeConfig
	parsed := json.Unmarshal([]byte(current.ConfigJSON), &runtime) == nil
	seed := cmp.Or(runtime.SeedURL, current.BaseURL)
	if u, err := normalize.Normalize(seed); err == nil {
		seed = u
	}
	moves := maps.Clone(currentEvidence.forward)
	for _, a := range current.Attempts {
		if a.FinalURL != "" && a.FinalURL != a.URL {
			moves[a.URL], _ = normalize.Normalize(a.FinalURL)
		}
	}
	typed := seed
	if dest := normalize.Destination(seed, moves); currentEvidence.pages[dest].URL != "" || currentEvidence.attempts[dest].URL != "" {
		seed = dest
	}
	if runtime.Audit {
		coverage.OutsideSeedPath = new(int)
		for address := range currentEvidence.pages {
			if normalize.OutsideSeedPath(typed, address) && normalize.OutsideSeedPath(seed, address) {
				(*coverage.OutsideSeedPath)++
			}
		}
	}
	coverage.StartExcluded = currentEvidence.pages[seed].NoIndex || currentEvidence.pages[currentEvidence.attempts[seed].FinalURL].NoIndex
	keyPages := map[string]bool{typed: true, seed: true}
	if dest := currentEvidence.attempts[seed].FinalURL; dest != "" {
		keyPages[dest] = true
	}
	if current.Discovery != nil {
		for _, route := range current.Discovery.Inventory {
			if route.Priority > 0 {
				keyPages[route.URL] = true
			}
		}
	}
	priorityFixes := buildPriorityFixes(brokenURLs, groups, coverage.ObservedURLs, keyPages)
	keyBroken := slices.ContainsFunc(priorityFixes, func(f PriorityFix) bool { return f.Code == "broken_key_urls" })

	later := 0
	var not seo.NotFailed
	for _, a := range current.Attempts {
		if seo.AsksForAccess(a.status()) && !currentEvidence.closed(a) {
			continue // The rules of an old run count it as failed.
		}
		if a.ErrorType != "" || a.refused() {
			not.Add(seo.AttemptStatus(a.ErrorType), a.status(), a.URL, a.Hops)
		}
	}
	for _, a := range currentEvidence.attempts {
		if a.refused() {
			later++
		}
	}
	oldLinks, oldEntries := currentEvidence.oldAddresses()
	sample := health
	if health.Overall == nil && len(currentEvidence.pages) > 0 && current.State == "completed" && !incompleteRules(ruleVersion) {
		reason := ""
		if currentEvidence.scriptOnly() {
			reason = scriptOnlyReason
		}
		sample = computeHealthScores(coverage.forScore(), scoreGroups, reason)
	}
	if keyBroken {
		// Name the broken key page in the words of its row.
		for _, causes := range []map[string][]string{health.Causes, sample.Causes} {
			for _, list := range causes {
				for i, text := range list {
					if text == explanations["broken_urls"].Problem {
						list[i] = explanations["broken_key_urls"].Problem
					}
				}
			}
		}
	}
	otherForm, otherFormLinks, ownLinks := currentEvidence.otherForm()
	if otherFormLinks <= max(len(currentEvidence.pages), ownLinks) {
		otherForm, otherFormLinks = "", 0 // A few old links need no advice.
	}
	data := ReportData{
		SampleHealth:   sample,
		Rendering:      current.Rendering,
		Experience:     current.Experience,
		Locale:         current.Locale,
		Entities:       current.Entities,
		Discovery:      auditDiscovery(currentEvidence),
		ProviderPolicy: current.ProviderPolicy,
		Indexing:       current.Indexing,
		Provenance: ReportProvenance{
			GeneratorVersion:     GeneratorVersion,
			NormalizationVersion: current.NormalizationVersion,
			ScoreModel:           ScoreModel,
			RuleVersion:          ruleVersion,
			SchemaVersion:        schemaVersion,
			GeneratedAt:          generatedAt,
		},
		Project: ProjectSummary{
			Slug: current.ProjectSlug,
			Name: current.ProjectName,
		},
		Site: SiteSummary{
			ID:         current.SiteID,
			BaseURL:    current.BaseURL,
			BaseDomain: current.BaseDomain,
		},
		Run: RunSummary{
			StartURL:         normalize.RedactURL(runtime.SeedURL),
			OtherForm:        otherForm,
			OtherFormLinks:   otherFormLinks,
			Notices:          progress.Notices,
			ID:               current.RunID,
			State:            current.State,
			CompletionReason: current.CompletionReason,
			CreatedAt:        current.CreatedAt,
			StartedAt:        current.StartedAt,
			CompletedAt:      current.CompletedAt,
			Discovered:       current.Discovered,
			Scheduled:        current.Scheduled,
			Read:             seo.ReadCount(current.Attempted, current.FailedAttempts),
			Attempted:        current.Attempted,
			Waiting:          progress.Waiting,
			LeftOut:          progress.LeftOut,
			SavedPages:       progress.Saved,
			FailedAttempts:   current.FailedAttempts,
			NotAllowed:       not.Denied,
			Refused:          not.Later,
			ReadLater:        later,
			Failed:           not.Failed(current.FailedAttempts),
			Limited:          not.Limited,
			Elsewhere:        not.Elsewhere,
			Closed:           not.Closed,

			OldLinks:          oldLinks,
			OldSitemapEntries: oldEntries,

			DepthReached: current.DepthReached,
		},
		Health:         health,
		Coverage:       coverage,
		BrokenURLs:     brokenURLs,
		ClosedURLs:     closed,
		SeverityCounts: sevCounts,
		CategoryCounts: catCounts,
		IssueGroups:    groups,
		PriorityFixes:  priorityFixes,
		AIGEO:          aiGEO,
		Accessibility:  a11y,
	}

	if parsed && runtime.SeedURL != "" {
		safe := effectiveSettings(runtime)
		data.Run.Settings = &safe
	}
	if opts.BaselineRun != nil {
		diff := compare(indexRun(*opts.BaselineRun), currentEvidence)
		data.Diff = &diff
	}
	if len(opts.HistoryRuns) > 0 {
		data.Trend = BuildTrend(opts.HistoryRuns)
	} else {
		data.Trend = BuildTrend([]RunSnapshot{currentEvidence.run})
	}
	if len(opts.Analytics) > 0 {
		data.Analytics = analytics.SummarizeLongitudinal(opts.Analytics)
	}
	limitUnread(&data, currentEvidence)
	return data
}

// BuildTrend computes a chronological series of longitudinal health points
// across multiple runs of the same site.
func BuildTrend(runs []RunSnapshot) []TrendPoint {
	ordered := make([]RunSnapshot, len(runs))
	copy(ordered, runs)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].CreatedAt != ordered[j].CreatedAt {
			return ordered[i].CreatedAt < ordered[j].CreatedAt
		}
		return ordered[i].RunID < ordered[j].RunID
	})

	var trend TrendBuilder
	for _, run := range ordered {
		trend.Add(run)
	}
	return trend.Points
}

// TrendBuilder keeps the previous settings for comparison and releases
// each run's page and link data after computing its point.
type TrendBuilder struct {
	Points   []TrendPoint
	previous RunSnapshot
	older    bool // the previous run saved less of each page
}

// Add accepts a run in chronological order.
func (t *TrendBuilder) Add(run RunSnapshot) {
	e := indexRun(run)
	var breakReason string
	if len(t.Points) > 0 {
		breakReason, _ = compatibility(evidence{run: t.previous}, e)
	}
	older := slices.ContainsFunc(run.Pages, func(p PageFact) bool { return p.Accessible.Capture < 27 })
	if len(t.Points) > 0 && breakReason == "" && older != t.older {
		breakReason = olderCrawl
	}
	t.older = older
	t.previous = RunSnapshot{SiteID: run.SiteID, BaseDomain: run.BaseDomain, RuleVersion: e.ruleVersion(), NormalizationVersion: run.NormalizationVersion, ConfigJSON: run.ConfigJSON}
	cov, _, _ := buildCoverage(e)
	_, _, codeCounts, groups := buildIssueGroups(e)
	health := computeHealthScores(cov.forScore(), e.scoreGroups(groups), e.unavailableReason())
	aiGEO := buildAIGEOSummary(e, codeCounts)

	dateLabel := run.CreatedAt
	if len(dateLabel) >= 10 {
		dateLabel = dateLabel[:10]
	}
	t.Points = append(t.Points, TrendPoint{
		BreakReason:          breakReason,
		RunID:                run.RunID,
		RuleVersion:          e.ruleVersion(),
		NormalizationVersion: run.NormalizationVersion,
		Date:                 dateLabel,
		State:                run.State,
		SavedPages:           cov.PageCount(),
		BrokenURLs:           cov.BrokenURLCount,
		TotalIssues:          issueCount(codeCounts),
		Health:               health,
		JSONLDPercent:        aiGEO.StructuredDataCoverage,
	})
}

func (e evidence) incompletePreviews() int {
	previews := map[string]bool{}
	for _, i := range e.run.Issues {
		if previewRule(i.Code) {
			previews[e.subject(i.URL)] = true
		}
	}
	return len(previews)
}

// buildCoverage also returns the broken addresses and those that need a sign-in
// or refused the crawl.
func buildCoverage(e evidence) (_ CoverageSummary, broken, closed []BrokenURLEntry) {
	buckets := map[string]int{
		"2xx":           0,
		"3xx":           0,
		"4xx":           0,
		"5xx":           0,
		"network_error": 0,
		"robots_denied": 0,
	}

	counts := make(map[string]int)
	for _, disposition := range e.run.Dispositions {
		counts[disposition]++
	}

	referrers := make(map[string][]string)
	seenRef := make(map[string]map[string]bool)
	for _, l := range e.run.Links {
		if l.TargetURL = e.linkAddress(l); l.TargetURL == "" {
			continue
		}
		if seenRef[l.TargetURL] == nil {
			seenRef[l.TargetURL] = make(map[string]bool)
		}
		if key := e.subject(l.SourceURL); !seenRef[l.TargetURL][key] {
			seenRef[l.TargetURL][key] = true
			referrers[l.TargetURL] = append(referrers[l.TargetURL], l.SourceURL)
		}
	}

	redirectCount := 0
	conditional, revalidated, fallbacks := 0, 0, 0
	observed := 0
	nonHTML := make(map[string]bool)
	nonHTMLNoindex := make(map[string]bool)
	nonHTMLNoSnippet := make(map[string]bool)
	for _, a := range e.attempts {
		for _, h := range a.Hops {
			if h.Conditional {
				conditional++
			}
			if h.RevalidatedFrom != 0 {
				revalidated++
			}
			if h.Termination == "validation_retry" {
				fallbacks++
			}
		}
		if redirected(a) {
			redirectCount++
		}
		if e.closed(a) {
			closed = append(closed, makeBrokenEntry(a, referrers[a.URL]))
			buckets["4xx"]++
			continue
		}
		if e.excluded(a) {
			if a.ErrorType == string(seo.AttemptRobotsDenied) {
				buckets["robots_denied"]++
			} else {
				buckets["deferred"]++
			}
			continue
		}
		observed++
		if e.broken(a) {
			broken = append(broken, makeBrokenEntry(a, referrers[a.URL]))
		}
		switch {
		case a.StatusCode == nil:
			buckets["network_error"]++
		case *a.StatusCode >= 200 && *a.StatusCode < 300:
			buckets["2xx"]++
			if a.DirectivesObserved && a.ContentType != "" && !isHTMLContentType(a.ContentType) {
				u := a.FinalURL
				if u == "" {
					u = a.URL
				}
				nonHTML[u] = true
				if a.NoIndex {
					nonHTMLNoindex[u] = true
				}
				if a.NoSnippet {
					nonHTMLNoSnippet[u] = true
				}
			}
		case *a.StatusCode >= 300 && *a.StatusCode < 400:
			buckets["3xx"]++
		case *a.StatusCode >= 400 && *a.StatusCode < 500:
			buckets["4xx"]++
		case *a.StatusCode >= 500:
			buckets["5xx"]++
		}
	}

	sortByReferrers(broken)
	sortByReferrers(closed)

	htmlCount := 0
	noindexCount := 0
	noSnippetCount, headerCount := 0, 0
	nonCanonicalCount := 0
	uncounted := 0
	var wordCounts []int
	totalRespMs := 0
	respSamples := 0

	for _, p := range e.pages {
		htmlCount++
		if e.distinct[e.subject(p.URL)] == p.URL {
			if extract.NeedsSegmentation(p.Lang) || e.noWordReview[p.URL] && p.WordCount == 0 {
				uncounted++
			} else if p.WordCount > 0 {
				wordCounts = append(wordCounts, p.WordCount)
			}
		}
		if p.NoIndex {
			noindexCount++
		}
		if p.NoSnippet {
			noSnippetCount++
		}
		if p.DirectivesObserved {
			headerCount++
		}
		if p.CanonicalURL != "" && p.CanonicalURL != p.URL {
			nonCanonicalCount++
		}
		if p.ResponseTimeMs > 0 {
			totalRespMs += p.ResponseTimeMs
			respSamples++
		}
	}

	medianWords := new(int)
	if uncounted*2 > len(e.distinct) {
		medianWords = nil
	} else if len(wordCounts) > 0 {
		sort.Ints(wordCounts)
		middle := len(wordCounts) / 2
		*medianWords = wordCounts[middle]
		if len(wordCounts)%2 == 0 {
			*medianWords = (wordCounts[middle-1] + wordCounts[middle] + 1) / 2
		}
	} else if htmlCount == 0 && len(e.forward) > 0 {
		medianWords = nil
	}
	avgRespMs := 0
	if respSamples > 0 {
		avgRespMs = totalRespMs / respSamples
	}

	return CoverageSummary{DistinctPages: new(len(e.distinct)), ForwardingPages: len(e.forward), mostlyClosed: (len(e.distinct)-len(e.addresses))*2 > len(e.distinct), openPages: len(e.addresses), noSearch: ruleNumber(e.ruleVersion()) >= 24 && htmlCount > 0 && noindexCount == htmlCount,
		ConditionalRequests: conditional, RevalidatedPages: revalidated, ValidationRetries: fallbacks,
		NoSnippetPages:            noSnippetCount,
		HTMLWithHeaderEvidence:    headerCount,
		NonHTMLWithHeaderEvidence: len(nonHTML),
		NoindexNonHTML:            len(nonHTMLNoindex),
		NoSnippetNonHTML:          len(nonHTMLNoSnippet),
		Dispositions:              e.run.Dispositions,
		DispositionCounts:         counts,
		ObservedURLs:              observed,
		SavedHTMLPages:            htmlCount + len(e.forward),
		StatusBuckets:             buckets,
		BrokenURLCount:            len(broken),
		RedirectURLCount:          redirectCount,
		NoindexPages:              noindexCount,
		NonCanonicalPages:         nonCanonicalCount,
		IncompletePreviews:        e.incompletePreviews(),
		MedianWordCount:           medianWords, UncountedPages: uncounted,
		AvgResponseTimeMs: avgRespMs,
	}, broken, closed
}

// sortByReferrers puts the addresses that most pages link to first.
func sortByReferrers(list []BrokenURLEntry) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].ReferringCount != list[j].ReferringCount {
			return list[i].ReferringCount > list[j].ReferringCount
		}
		return list[i].URL < list[j].URL
	})
}

func makeBrokenEntry(a AttemptFact, refs []string) BrokenURLEntry {
	sortedRefs := append([]string(nil), refs...)
	sort.Strings(sortedRefs)
	sample := sortedRefs
	if len(sample) > maxReferringPagesSample {
		sample = sample[:maxReferringPagesSample]
	}
	return BrokenURLEntry{
		URL:            a.URL,
		StatusCode:     a.StatusCode,
		ErrorType:      a.ErrorType,
		ErrorMessage:   a.ErrorMessage,
		ReferringCount: len(sortedRefs),
		ReferringPages: sample,
	}
}

func buildIssueGroups(e evidence) (
	map[seo.IssueSeverity]int,
	map[seo.IssueCategory]int,
	map[string]int,
	[]IssueGroupSummary,
) {
	counts := extract.CountIssues(e.run.Issues, e.identity)
	grouped := make(map[string]*IssueGroupSummary)
	locators := map[string]map[string][]string{}
	usual := e.usualHeadings()
	strong := map[string]int{} // examples that are more than a hint

	for _, iss := range e.run.Issues {
		key := e.subject(iss.URL)
		g := grouped[iss.Code]
		if g == nil {
			def, ok := extract.IssueRuleDefinition(iss.Code)
			title := iss.Title
			if ok && def.Title != "" {
				title = def.Title
			}
			g = &IssueGroupSummary{
				Code:           iss.Code,
				Title:          title,
				Severity:       iss.Severity,
				Category:       iss.Category,
				Summary:        def.Summary,
				WhyItMatters:   def.WhyItMatters,
				HowToFix:       def.HowToFix,
				EvidenceFields: def.EvidenceFields,
			}
			grouped[iss.Code] = g
		}
		g.Count = counts.Code[iss.Code]
		if severityRank(iss.Severity) > severityRank(g.Severity) {
			g.Severity = iss.Severity
		}
		mixed := iss.Code == extract.IssueCodeHeadingLevelSkip || iss.Code == extract.IssueCodeUnlabelledLink || iss.Code == extract.IssueCodeUnnamedButton || iss.Code == extract.IssueCodeUnlabelledFormField || iss.Code == extract.IssueCodeThinContent || iss.Code == extract.IssueCodeMainLandmarkMissing || iss.Code == extract.IssueCodeNoindexRobotsMeta || iss.Code == extract.IssueCodeXRobotsNoindex
		if mixed {
			g.InfoPages = counts.Info[iss.Code]
		}
		if !strings.Contains(iss.Details, "reason=outside_head") {
			g.otherReason = true
		}
		g.hidden = g.hidden || iss.Severity == seo.IssueInfo && strings.Contains(iss.Details, extract.HiddenByStyle)
		g.otherHost = g.otherHost || iss.Code == extract.IssueCodeCanonicalHostDiffers && !onlyWWWDiffers(iss.URL, e.pages[iss.URL].CanonicalURL)
		g.noSkipLink = g.noSkipLink || !strings.Contains(iss.Details, "skip_link=true")
		g.skipLink = g.skipLink || strings.Contains(iss.Details, "skip_link=true")
		if locators[iss.Code] == nil {
			locators[iss.Code] = map[string][]string{}
		}
		a := e.pages[iss.URL].Accessible
		keys := a.Locators[iss.Code]
		elements := e.elements(iss)
		if iss.Code == extract.IssueCodeMultipleH1 {
			keys, elements = surplusHeadings(usual, keys, elements)
		}
		switch iss.Code {
		case extract.IssueCodeBrokenInternalLink, extract.IssueCodeInternalLinkToRedirect, extract.IssueCodeInternalLinkToNoncanonical, extract.IssueCodeEmptyAnchorText:
			for url, link := range e.links[iss.URL] {
				// An empty locator is an unknown cause.
				if e.linkFailed(iss.Code, url, link) {
					for _, written := range link.written {
						keys = append(keys, a.LinkLocators[written])
					}
				}
			}
		}
		locators[iss.Code][key] = append(locators[iss.Code][key], keys...)
		// Put warning examples first even if hints already filled the list.
		at := len(g.Examples)
		if mixed && iss.Severity != seo.IssueInfo {
			at = strong[iss.Code]
			strong[iss.Code]++
		}
		if at < maxIssueExamplesPerGroup {
			g.Examples = slices.Insert(g.Examples, at, IssueExample{URL: iss.URL, Details: iss.Details, Elements: elements})
			g.Examples = g.Examples[:min(len(g.Examples), maxIssueExamplesPerGroup)]
		}
	}

	out := make([]IssueGroupSummary, 0, len(grouped))
	for _, g := range grouped {
		g.Scope = subjectScope(g.Code)
		g.TemplateElement, g.TemplatePages = extract.RepeatedElement(locators[g.Code])
		g.templateOnly = extract.OnlyElement(locators[g.Code], g.TemplateElement)
		// Stored findings can outlive the optional input fields used today.
		// A positive result itself establishes that its subject was evaluated.
		if g.Code == "meta_refresh_redirect" || g.Code == "meta_refresh_loop" {
			out = append(out, *g)
			continue
		}
		g.EligibleCount = max(g.Count, e.denominator(g.Code))
		e.describeGroup(g)
		g.AffectedPct = round1(float64(g.Count) * 100.0 / float64(g.EligibleCount))
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		wi := severityRank(out[i].Severity)
		wj := severityRank(out[j].Severity)
		if wi != wj {
			return wi > wj
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Code < out[j].Code
	})
	return counts.Severity, counts.Category, counts.Code, out
}

func (e evidence) scoreGroups(groups []IssueGroupSummary) []IssueGroupSummary {
	// Count the union before examples are capped.
	if count := e.incompletePreviews(); count > 0 {
		groups = append(slices.Clip(groups), IssueGroupSummary{Code: "previews", Category: seo.IssueCategorySocial, Severity: seo.IssueInfo, Count: count, EligibleCount: max(count, len(e.addresses))})
	}
	return groups
}

// Never report missing evidence as a clean bill of health.
func computeHealthScores(cov CoverageSummary, groups []IssueGroupSummary, unavailable string) HealthScores {
	if unavailable != "" {
		return HealthScores{UnavailableReason: unavailable}
	}

	weights := map[string]float64{"seo": .35, "technical": .25, "accessibility": .20, "ai_geo": .20}
	scores := map[string]float64{}
	losses := map[string]map[string]float64{"overall": {}}
	for key := range weights {
		scores[key] = 100
		losses[key] = map[string]float64{}
	}
	apply := func(part, code string, penalty float64) {
		scores[part] *= 1 - penalty/100
		losses[part][code] = penalty
	}
	urgent := map[string]bool{"broken_urls": true}
	problems := map[string]string{}
	for code, text := range explanations {
		problems[code] = text.Problem
	}
	for _, g := range groups {
		if previewRule(g.Code) || g.Code == extract.IssueCodeTwitterCardMissing {
			continue
		}
		if g.closed() {
			continue // A few closed pages are normal and get no row.
		}
		row := PlainFinding{explanation: explanations[g.Code]}
		g.describeExamples(&row, nil)
		problems[g.Code] = row.Problem // Use the words of the table.
		urgent[g.Code] = g.Severity != seo.IssueInfo
		if g.Code == extract.IssueCodeAITrainingCrawlerBlocked || g.Code == extract.IssueCodeLLMSTxtMissing || g.Code == extract.IssueCodeNoSnippet ||
			g.Code == extract.IssueCodeAISearchCrawlerBlocked && g.Severity == seo.IssueInfo {
			continue // Publisher choices and optional guides do not reduce health.
		}
		// A fault in a part that few pages have must not count as a fault of the site.
		pages := g.EligibleCount
		if g.Scope != "site" {
			sample := cov.SavedHTMLPages
			if cov.openPages > 0 && (extract.SearchOnly(g.Code) || g.Code == "previews") {
				sample = cov.openPages
			}
			pages = max(pages, sample)
		}
		rate := math.Min(1.0, float64(g.Count)/float64(pages))
		weight := 18.0
		switch g.Severity {
		case seo.IssueError:
			weight = 35.0
		case seo.IssueWarning:
			weight = 18.0
		case seo.IssueInfo:
			weight = 7.0
		}
		penalty := rate * weight
		if g.Severity == seo.IssueWarning && g.InfoPages > 0 {
			share := float64(g.InfoPages) / float64(pages)
			penalty -= 11 * share
			if g.Code == extract.IssueCodeNoindexRobotsMeta || g.Code == extract.IssueCodeXRobotsNoindex {
				penalty -= 7 * share // A note about a closed page costs nothing.
			}
		}

		switch g.Category {
		case seo.IssueCategorySEO, seo.IssueCategoryContent, seo.IssueCategorySocial:
			apply("seo", g.Code, penalty)
		case seo.IssueCategoryTechnical, seo.IssueCategoryMobile, seo.IssueCategoryPerformance:
			apply("technical", g.Code, penalty)
		case seo.IssueCategoryAccessibility:
			apply("accessibility", g.Code, penalty)
		case seo.IssueCategoryAIGEO:
			apply("ai_geo", g.Code, penalty)
		}
	}

	// Factor confirmed broken URLs directly into Technical & SEO health.
	if cov.BrokenURLCount > 0 {
		brokenRate := math.Min(1.0, float64(cov.BrokenURLCount)/float64(cov.ObservedURLs))
		apply("technical", "broken_urls", math.Min(40.0, brokenRate*120.0+float64(minInt(cov.BrokenURLCount, 10))*1.5))
		apply("seo", "broken_urls", math.Min(25.0, brokenRate*80.0))
	}

	seoScore := clampScore(scores["seo"])
	techScore := clampScore(scores["technical"])
	a11yScore := clampScore(scores["accessibility"])
	aiGeoScore := clampScore(scores["ai_geo"])
	overall := clampScore(0.35*float64(seoScore) + 0.25*float64(techScore) + 0.20*float64(a11yScore) + 0.20*float64(aiGeoScore))

	// Share out the points each part lost among its findings. A part with many
	// faults then outranks a small one. Combine both effects of broken addresses.
	shown := map[string]float64{"overall": float64(overall)}
	for key := range weights {
		shown[key] = scores[key]
	}
	causes := map[string][]string{}
	for _, key := range []string{"seo", "technical", "accessibility", "ai_geo", "overall"} {
		if cov.noSearch && key != "technical" && key != "accessibility" {
			continue
		}
		var codes []string
		for code, loss := range losses[key] {
			if key != "overall" && scores[key] < 100 {
				losses["overall"][code] += weights[key] * (100 - scores[key]) * math.Log1p(-loss/100) / math.Log(scores[key]/100)
			}
			// Nothing explains a full score. A rare fault can round up to it.
			if problems[code] != "" && clampScore(shown[key]) < 100 {
				codes = append(codes, code)
			}
		}
		sort.Slice(codes, func(i, j int) bool {
			a, b := codes[i], codes[j]
			if urgent[a] != urgent[b] {
				return urgent[a]
			}
			if losses[key][a] != losses[key][b] {
				return losses[key][a] > losses[key][b]
			}
			// The first request uses the same order.
			if harm(a) != harm(b) {
				return harm(a) > harm(b)
			}
			return a < b
		})
		for _, code := range codes[:min(len(codes), 2)] {
			causes[key] = append(causes[key], problems[code])
		}
	}
	if cov.noSearch {
		return HealthScores{Causes: causes, Technical: &techScore, Accessibility: &a11yScore, UnavailableReason: "Every page asks to stay out of search. There are no pages for the search checks"}
	}
	return HealthScores{
		Causes: causes, Overall: &overall,
		SEO:           &seoScore,
		Technical:     &techScore,
		Accessibility: &a11yScore,
		AIGEO:         &aiGeoScore,
	}
}

func buildAIGEOSummary(e evidence, codeCounts map[string]int) AIGEOSummary {
	// Count addresses. Of two copies, one can lack the markup.
	htmlPages := len(e.pages)
	validJSONLD := 0
	for _, p := range e.pages {
		if p.HasValidJSONLD {
			validJSONLD++
		}
	}
	pct := 0.0
	if htmlPages > 0 {
		pct = round1(float64(validJSONLD) * 100.0 / float64(htmlPages))
	}
	return AIGEOSummary{
		PagesWithValidJSONLD:    validJSONLD,
		StructuredDataCoverage:  pct,
		MissingStructuredData:   codeCounts[extract.IssueCodeStructuredDataMissing],
		InvalidJSONLDPages:      codeCounts[extract.IssueCodeJSONLDInvalid],
		RawMarkupPollutionPages: codeCounts[extract.IssueCodeRawMarkupPollution],
		WeakAnswerReadiness:     codeCounts[extract.IssueCodeAnswerReadinessWeak],
		SiteCheck:               e.run.SiteAIReadiness,
		PausedAccess:            e.run.PausedAccess,
	}
}

func buildAccessibilitySummary(e evidence, codeCounts map[string]int) AccessibilitySummary {
	out := AccessibilitySummary{
		MissingH1:             codeCounts[extract.IssueCodeMissingH1],
		MultipleH1:            codeCounts[extract.IssueCodeMultipleH1],
		MissingHTMLLang:       codeCounts[extract.IssueCodeHTMLLangMissing],
		MissingImageAlt:       codeCounts[extract.IssueCodeMissingImageAlt],
		EmptyAnchorText:       codeCounts[extract.IssueCodeEmptyAnchorText],
		UnlabelledLinks:       codeCounts[extract.IssueCodeUnlabelledLink],
		MissingMainLandmark:   codeCounts[extract.IssueCodeMainLandmarkMissing],
		MultipleMainLandmarks: codeCounts[extract.IssueCodeMultipleMainLandmarks],
		HeadingLevelSkips:     codeCounts[extract.IssueCodeHeadingLevelSkip],
	}
	out.Scope = "The accessibility score covers only the static checks that ran. It cannot prove WCAG conformance. Test the page with a keyboard and a screen reader."
	var buttons, fields int
	for _, u := range e.distinct {
		page := e.pages[u]
		if n := page.Accessible.EmailLinks; n != nil {
			if out.EmailLinks == nil {
				out.EmailLinks = new(int)
			}
			*out.EmailLinks += *n
		}
	}
	// Copies count once, but a control can lack its name at one address only.
	worst := map[string][2]int{}
	for u, page := range e.pages {
		if c := page.Accessible.Controls; c != nil {
			n := worst[e.subject(u)]
			worst[e.subject(u)] = [2]int{max(n[0], c.UnnamedButtons), max(n[1], c.UnlabelledFields)}
		}
	}
	for _, n := range worst {
		buttons += n[0]
		fields += n[1]
	}
	var checks []string
	for _, check := range []struct{ code, label string }{
		{extract.IssueCodeHTMLLangMissing, "page language"},
		{extract.IssueCodeMainLandmarkMissing, "main landmarks"},
		{extract.IssueCodeHeadingLevelSkip, "heading order"},
		{extract.IssueCodeUnlabelledLink, "link names"},
		{extract.IssueCodeEmptyAnchorText, "link text"},
		{extract.IssueCodeMissingImageAlt, "image alt attributes"},
		{extract.IssueCodeUnnamedButton, "button names"},
		{extract.IssueCodeUnlabelledFormField, "field labels"},
	} {
		if e.denominator(check.code) == 0 {
			continue
		}
		checks = append(checks, check.label)
		switch check.code {
		case extract.IssueCodeUnnamedButton:
			out.UnnamedButtons = &buttons
		case extract.IssueCodeUnlabelledFormField:
			out.UnlabelledFields = &fields
		}
	}
	if len(checks) > 0 {
		out.Scope += " Checks covered " + strings.Join(checks, ", ") + "."
	}
	return out
}

func buildPriorityFixes(broken []BrokenURLEntry, groups []IssueGroupSummary, observedURLs int, keyPages map[string]bool) []PriorityFix {
	fixes := make([]PriorityFix, 0, maxPriorityFixes)

	byPriority := map[string][]BrokenURLEntry{}
	for _, entry := range broken {
		priority := "P1"
		if keyPages[entry.URL] {
			priority = "P0"
		}
		byPriority[priority] = append(byPriority[priority], entry)
	}
	for _, priority := range []string{"P0", "P1"} {
		broken := byPriority[priority]
		if len(broken) == 0 {
			continue
		}
		title := "Restore broken pages"
		code, severity := "broken_urls", seo.IssueWarning
		if priority == "P0" {
			title = "Restore broken key pages"
			code, severity = "broken_key_urls", seo.IssueError
		}
		samples := make([]string, 0, 5)
		for i := 0; i < len(broken) && i < 5; i++ {
			samples = append(samples, broken[i].URL)
		}
		pct := 0.0
		if observedURLs > 0 {
			pct = round1(math.Min(100.0, float64(len(broken))*100.0/float64(observedURLs)))
		}
		fixes = append(fixes, PriorityFix{
			Priority:     priority,
			Code:         code,
			Title:        title,
			Category:     seo.IssueCategoryTechnical,
			Severity:     severity,
			Affected:     len(broken),
			AffectedPct:  pct,
			WhyItMatters: "Broken URLs drop user journeys, leak backlink and crawl equity, and prevent search and AI engines from citing affected destinations.",
			HowToFix: []string{
				"Restore valid pages or implement clean 301 redirects to the closest canonical replacement.",
				"Update internal links on referring pages so they point directly to live 200 URLs.",
			},
			SampleURLs: samples,
		})
	}

	for _, g := range groups {
		priority := "P2"
		switch {
		case g.Severity == seo.IssueError:
			priority = "P0"
		case g.Severity == seo.IssueWarning:
			priority = "P1"
		}
		samples := make([]string, 0, 5)
		for _, ex := range g.Examples {
			if !ex.SamePage && len(samples) < 5 {
				samples = append(samples, ex.URL)
			}
		}
		fixes = append(fixes, PriorityFix{
			Priority:     priority,
			Code:         g.Code,
			Title:        g.Title,
			Category:     g.Category,
			Severity:     g.Severity,
			Affected:     g.Count,
			AffectedPct:  g.AffectedPct,
			WhyItMatters: g.WhyItMatters,
			HowToFix:     g.HowToFix,
			SampleURLs:   samples,
		})
	}

	sort.SliceStable(fixes, func(i, j int) bool {
		pi := priorityRank(fixes[i].Priority)
		pj := priorityRank(fixes[j].Priority)
		if pi != pj {
			return pi > pj
		}
		return fixes[i].Affected > fixes[j].Affected
	})
	if len(fixes) > maxPriorityFixes {
		fixes = fixes[:maxPriorityFixes]
	}
	return fixes
}

func inferRuleVersion(issues []seo.DetectedIssue) string {
	seen := make(map[string]struct{}, 2)
	versions := make([]string, 0, 2)
	for _, iss := range issues {
		v := strings.TrimSpace(iss.RuleVersion)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		versions = append(versions, v)
	}
	if len(versions) == 0 {
		return extract.DefaultIssueRuleVersion
	}
	if len(versions) == 1 {
		return versions[0]
	}
	sort.Strings(versions)
	return "mixed (" + strings.Join(versions, ", ") + ")"
}

func isHTMLContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if idx := strings.Index(ct, ";"); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	return ct == "text/html" || ct == "application/xhtml+xml"
}

func severityRank(s seo.IssueSeverity) int {
	switch s {
	case seo.IssueError:
		return 3
	case seo.IssueWarning:
		return 2
	default:
		return 1
	}
}

func priorityRank(p string) int {
	switch p {
	case "P0":
		return 3
	case "P1":
		return 2
	default:
		return 1
	}
}

func clampScore(v float64) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return int(math.Round(v))
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Use one deterministic sample across both views. Keep the snapshot intact
// for comparison, offline queries and the full disposition counts.
func limitUnread(data *ReportData, e evidence) {
	unread := map[string]bool{}
	add := func(key string) {
		if _, ok := e.attempts[key]; ok {
			return
		}
		if _, ok := e.pages[key]; ok {
			return
		}
		unread[key] = true
	}
	for k := range data.Coverage.Dispositions {
		add(k)
	}
	if data.Discovery != nil {
		for _, row := range data.Discovery.Rows {
			add(row.URL)
		}
	}
	const limit = 200
	if len(unread) <= limit {
		return
	}
	data.Coverage.UnreadOmitted = len(unread) - limit
	// Discovery already puts conflicts and owner-supplied routes first.
	left := limit
	if d := data.Discovery; d != nil {
		for _, row := range d.Rows {
			if unread[row.URL] {
				delete(unread, row.URL)
				left--
				if left == 0 {
					break
				}
			}
		}
	}
	if left > 0 {
		keys := make([]string, 0, len(unread))
		for k := range unread {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys[:left] {
			delete(unread, k)
		}
	}
	kept := make(map[string]string)
	for k, v := range data.Coverage.Dispositions {
		if !unread[k] {
			kept[k] = v
		}
	}
	data.Coverage.Dispositions = kept
	if d := data.Discovery; d != nil {
		rows := make([]RouteCheck, 0, limit)
		for _, row := range d.Rows {
			if !unread[row.URL] {
				rows = append(rows, row)
			}
		}
		d.Rows = rows
	}
}
