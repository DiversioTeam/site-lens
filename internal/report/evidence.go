package report

import (
	"cmp"
	"encoding/hex"
	"net/url"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Evidence indexes are built from observations, never from the absence of a
// finding. In particular, the destination of a link may be outside the sample.
type evidence struct {
	distinct, identity map[string]string
	addresses          map[string][]string
	forward            map[string]string
	noWordReview       map[string]bool
	run                RunSnapshot
	pages              map[string]PageFact
	attempts           map[string]AttemptFact
	links              map[string]map[string]linkTarget
	imageAlt           map[string]map[string]altState
	misdirected        map[string]bool // pages with a finding about where their preferred address leads
}

// Source and target form one identity even when the same URL appears in
// several link placements. Keep the aggregate needed by the anchor check.
type linkTarget struct {
	textLink    bool
	emptyAnchor bool
	written     []string // the addresses in the page, which can be old HTTP ones
}

func indexRun(run RunSnapshot) evidence {
	e := evidence{
		forward: map[string]string{}, run: run,
		pages:    make(map[string]PageFact, len(run.Pages)),
		attempts: make(map[string]AttemptFact, len(run.Attempts)),
		links:    make(map[string]map[string]linkTarget),
		imageAlt: make(map[string]map[string]altState),

		misdirected: make(map[string]bool),
	}
	for _, i := range run.Issues {
		switch i.Code {
		case extract.IssueCodeCanonicalCycle, extract.IssueCodeCanonicalInvalid, extract.IssueCodeCanonicalConflict, extract.IssueCodeCanonicalTargetBroken, "canonical_target_chain", "canonical_target_redirect", "canonical_target_return":
			e.misdirected[i.URL] = true
		}
	}
	if run.Locale != nil {
		e.noWordReview = make(map[string]bool)
		for _, row := range run.Locale.Rows {
			if row.Threshold != nil && row.Threshold.MinWords == 0 || row.Segmentation != "" && row.Segmentation != "whitespace" && row.Confidence != "" {
				e.noWordReview[row.URL] = true
			}
		}
	}
	for _, a := range run.Attempts {
		e.attempts[a.URL] = a
	}
	// A saved redirect destination may have been removed from the queue.
	for _, a := range run.Attempts {
		if _, direct := e.attempts[a.FinalURL]; direct || a.FinalURL == "" || len(a.Hops) == 0 || !e.observedSuccess(a.URL) {
			continue
		}
		last := a.Hops[len(a.Hops)-1]
		if last.StatusCode < 200 || last.StatusCode >= 300 {
			continue
		}
		a.URL = a.FinalURL
		a.Redirected = false
		a.RedirectChain = nil
		a.Hops = []seo.ResponseHop{last}
		e.attempts[a.URL] = a
	}
	for _, p := range run.Pages {
		if e.incompleteBody(p.URL) {
			continue
		}
		if p.RobotsMeta != "" {
			directives := extract.ParseRobotsDirectives(p.RobotsMeta)
			p.NoIndex = p.NoIndex || directives.NoIndex != ""
			p.NoSnippet = p.NoSnippet || directives.NoSnippet != ""
		}
		if p.URL != "" && isHTMLContentType(p.ContentType) && p.StatusCode >= 200 && p.StatusCode < 300 && run.Dispositions[p.URL] != "extraction_failed" {
			if p.CanonicalURL != "" && run.NormalizationVersion == normalize.Version {
				if u, err := normalize.Normalize(p.CanonicalURL); err == nil {
					p.CanonicalURL = u
				}
			}
			if p.RefreshURL != "" {
				target, _ := normalize.Normalize(p.RefreshURL)
				e.forward[p.URL] = target
				continue
			}
			e.pages[p.URL] = p
			for _, img := range p.Images {
				if img.URL == "" || img.HasAlt == nil {
					continue
				}
				if e.imageAlt[p.URL] == nil {
					e.imageAlt[p.URL] = make(map[string]altState)
				}
				target := normalize.RedactURL(img.URL)
				state := altPresent
				switch {
				case !*img.HasAlt:
					state = altMissing
				case extract.AltPlaceholder(img.Alt):
					state = altTemplate
				}
				// The same picture can appear twice. The worst description counts.
				e.imageAlt[p.URL][target] = max(e.imageAlt[p.URL][target], state)
			}
		}
	}
	for _, l := range run.Links {
		read := e.linkAddress(l)
		if read == "" {
			continue
		}
		if e.links[l.SourceURL] == nil {
			e.links[l.SourceURL] = make(map[string]linkTarget)
		}
		edge := e.links[l.SourceURL][read]
		if !slices.Contains(edge.written, l.TargetURL) {
			edge.written = append(edge.written, l.TargetURL)
		}
		if !strings.EqualFold(l.Placement, "image") {
			edge.textLink = true
			edge.emptyAnchor = edge.emptyAnchor || strings.TrimSpace(l.AnchorText) == ""
		}
		e.links[l.SourceURL][read] = edge
	}
	e.indexContent()
	return e
}

// linkAddress is the address that the rules of this run judged for a link, or
// "". Before version 27 they left out the old HTTP links of an HTTPS site.
func (e evidence) linkAddress(l LinkFact) string {
	if v := e.linkRules(); !l.IsInternal && v > 0 && v < 27 {
		return ""
	}
	return l.ReadURL()
}

func (e evidence) linkRules() int {
	return extract.OldestRules(cmp.Or(e.run.LinkRules, e.ruleVersion()))
}

func (e evidence) ruleVersion() string {
	if e.run.RuleVersion != "" {
		return e.run.RuleVersion
	}
	return inferRuleVersion(e.run.Issues)
}

// scriptOnly reports that most pages arrived without the content to score.
func (e evidence) scriptOnly() bool {
	empty, all := map[string]bool{}, map[string]bool{}
	for url, p := range e.pages {
		all[e.subject(url)] = true
		if p.ScriptOnly {
			empty[e.subject(url)] = true
		}
	}
	return len(empty)*2 > len(all)
}

func (e evidence) unavailableReason() string {
	switch {
	case e.scriptOnly():
		return scriptOnlyReason
	case len(e.pages) == 0:
		if len(e.forward) > 0 {
			return "All saved pages forward to other addresses. Check the destinations"
		}
		return "No eligible HTML pages"
	case e.run.State != "" && e.run.State != string(seo.RunCompleted):
		return "Crawl did not complete"
	case e.run.Discovery != nil && e.run.Discovery.Partial:
		return "Discovery sources are incomplete"
	case incompleteRules(e.ruleVersion()):
		return "Incomplete or mixed rule evaluation"

	}
	// Multiple reasons can apply. Emit them in a stable priority order.
	reasons := make(map[string]bool)
	for _, d := range e.run.Dispositions {
		reasons[d] = true
	}
	untested := e.run.Scheduled > e.run.Attempted || reasons["budget"] || reasons["request_limit"] || reasons["unobserved"]
	family := reasons["session_limit"] || reasons["query_family_limit"] || reasons["calendar_limit"] || reasons["template_limit"]
	otherHost, otherLinks, ownLinks := e.otherForm()
	switch {
	case reasons["rate_limited"]:
		return "The site limited requests. Try again later"
	case otherLinks > max(len(e.pages), ownLinks):
		return "Most links lead to " + otherHost + ", which this crawl did not read"
	case family && !untested:
		return "Crawl sampled a limited URL family"
	case e.run.CompletionReason == "budget" || e.run.CompletionReason == "" && e.run.Scheduled > e.run.Attempted || reasons["budget"] || reasons["request_limit"] || reasons["unobserved"]:
		return "Crawl ended with untested URLs"
	case reasons["extraction_failed"]:
		return "Page extraction failed"
	case reasons["incomplete_body"] || reasons["file_too_large"]:
		return "Incomplete response body"

	case reasons["robots_unavailable"]:
		return "Robots policy unavailable"
	}
	// Earlier crawls can record the size error without a disposition.
	for _, a := range e.attempts {
		if seo.AttemptStatus(a.ErrorType) == seo.AttemptFileTooLarge {
			return "Incomplete response body"
		}
	}
	return ""
}

func (e evidence) incompleteBody(url string) bool {
	d := e.run.Dispositions[url]
	return d == "incomplete_body" || d == "file_too_large" || seo.AttemptStatus(e.attempts[url].ErrorType) == seo.AttemptFileTooLarge
}

// A failed redirect can retain the HTTP status of the last successful hop.
// A deliberate no-follow also ends on 3xx, without a redirect error.
func (e evidence) broken(a AttemptFact) bool {
	if e.excluded(a) || e.incompleteBody(a.URL) {
		return false
	}
	return a.StatusCode == nil || *a.StatusCode >= 400 || seo.AttemptStatus(a.ErrorType).IsRedirectFailure() || a.ErrorType == string(seo.AttemptOutOfScope)
}

// altState describes the descriptions of one picture on a page.
type altState int

const (
	altPresent altState = iota + 1
	altTemplate
	altMissing
)

func ruleNumber(version string) int { return extract.RuleNumber(version) }

func incompleteRules(version string) bool {
	return version == "unknown" || strings.HasPrefix(version, "mixed (") || strings.HasPrefix(version, "partial (")
}

func redirected(a AttemptFact) bool {
	return a.Redirected || len(a.RedirectChain) > 0 ||
		(a.FinalURL != "" && a.FinalURL != a.URL) ||
		(a.StatusCode != nil && *a.StatusCode >= 300 && *a.StatusCode < 400 && *a.StatusCode != 304)
}

func (a AttemptFact) status() int {
	if a.StatusCode == nil {
		return 0
	}
	return *a.StatusCode
}

// refused reports whether the site asked for the request to come later.
func (a AttemptFact) refused() bool {
	return seo.RetryLater(a.status(), a.ErrorType)
}

// closed reports an address that needs a sign-in or that turned the crawl away.
// Nobody can tell from outside whether its page works. Before version 27 the
// rules called it broken.
func (e evidence) closed(a AttemptFact) bool {
	v := e.linkRules()
	return seo.AsksForAccess(a.status()) && (v == 0 || v >= 27)
}

// oldAddresses counts the addresses that links and sitemaps of an HTTPS site
// still name with http://. The files of a sitemap count too.
func (e evidence) oldAddresses() (links, entries int) {
	linked, listed := map[string]bool{}, map[string]bool{}
	for _, l := range e.run.Links {
		if !l.IsInternal && e.linkAddress(l) != "" {
			linked[l.TargetURL] = true
		}
	}
	if d := e.run.Discovery; d != nil {
		for _, m := range d.Memberships {
			if m.ReadURL != "" {
				listed[m.URL] = true
			}
		}
		for _, m := range d.Manifests {
			if m.WrittenURL != "" {
				listed[m.WrittenURL] = true
			}
		}
	}
	return len(linked), len(listed)
}

func (e evidence) excluded(a AttemptFact) bool {
	return e.closed(a) || e.unanswered(a)
}

// unanswered reports an address that gave no answer of its own.
func (e evidence) unanswered(a AttemptFact) bool {
	// A deferred host was not asked.
	if a.refused() {
		return true
	}
	if a.ErrorType == string(seo.AttemptOutOfScope) {
		return !seo.Fails(seo.AttemptOutOfScope, a.status(), a.URL, a.Hops)
	}
	switch e.run.Dispositions[a.URL] {
	case "scope", "blocked", "budget", "request_limit", "filter", "depth", "withdrawn", "robots_unavailable", "unobserved", "stopped", "paused", "sign_in", "session_limit", "query_family_limit", "calendar_limit", "template_limit":
		return true
	}
	switch seo.AttemptStatus(a.ErrorType) {
	case seo.AttemptRobotsDenied, seo.AttemptFilteredOut, seo.AttemptRobotsUnavailable, seo.AttemptBudgetExceeded:
		return true
	}
	return false
}

// landed reports whether the visitor ends on a saved page. A page that forwards
// answers with success, but its destination can be missing or lead back.
func (e evidence) landed(url string) bool {
	seen := map[string]bool{}
	for !seen[url] {
		seen[url] = true
		if next, forwards := e.forward[url]; forwards {
			url = next
		} else if a := e.attempts[url]; redirected(a) && a.FinalURL != "" {
			url = a.FinalURL
		}
	}
	_, saved := e.pages[url]
	return saved
}

func (e evidence) observedSuccess(url string) bool {
	a, ok := e.attempts[url]
	if !ok {
		_, saved := e.pages[url]
		return saved
	}
	return !e.excluded(a) && !e.incompleteBody(url) && e.run.Dispositions[url] != "extraction_failed" && a.StatusCode != nil && *a.StatusCode >= 200 && *a.StatusCode < 300 &&
		(a.ErrorType == "" || a.ErrorType == string(seo.AttemptSuccess))
}

func subjectScope(code string) string {
	switch code {
	case extract.IssueCodeSearchCrawlerBlocked, extract.IssueCodeLLMSTxtMissing, extract.IssueCodeAITrainingCrawlerBlocked, extract.IssueCodeAISearchCrawlerBlocked:
		return "site"
	default:
		return "page"
	}
}

// eligible checks that the rule's inputs were present. A smaller denominator
// avoids diluting a finding with unrelated page templates or skipped checks.
func (e evidence) eligible(p PageFact, code string) bool {
	if p.NoIndex && extract.SearchOnly(code) && ruleNumber(e.ruleVersion()) >= 23 {
		return false
	}
	if p.ScriptOnly && extract.NeedsContent(code) {
		return false
	}
	switch code {
	case extract.IssueCodeTitleTooShort, extract.IssueCodeTitleTooLong, extract.IssueCodeDuplicateTitle, extract.IssueCodeStaleYearInTitle:
		return !extract.EmptyTitle(p.Title)
	case extract.IssueCodeMetaDescriptionTooShort, extract.IssueCodeMetaDescriptionTooLong, extract.IssueCodeDuplicateMetaDescription:
		return strings.TrimSpace(p.MetaDescription) != ""
	case extract.IssueCodeMultipleH1:
		return p.H1Count > 0
	case extract.IssueCodeInvalidHreflang:
		return p.AlternateCount > 0
	case "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", extract.IssueCodeCanonicalTargetBroken:
		a := e.attempts[p.CanonicalURL]
		return p.CanonicalURL != "" && p.CanonicalURL != p.URL && !e.closed(a) && (e.observedSuccess(p.CanonicalURL) || a.StatusCode != nil && *a.StatusCode >= 300 && *a.StatusCode < 400 || seo.AttemptStatus(a.ErrorType).IsNetworkError() || a.StatusCode != nil && *a.StatusCode >= 400 && !seo.RetryLater(*a.StatusCode, a.ErrorType) || seo.AttemptStatus(a.ErrorType).IsRedirectFailure())
	case extract.IssueCodeCanonicalCycle:
		_, ok := e.pages[p.CanonicalURL]
		return ok
	case extract.IssueCodeCanonicalInvalid, extract.IssueCodeCanonicalConflict:
		return p.CanonicalCount > 0 || p.CanonicalURL != ""
	case extract.IssueCodeCanonicalDiffers, extract.IssueCodeCanonicalHostDiffers:
		return strings.TrimSpace(p.CanonicalURL) != ""
	case extract.IssueCodeThinContent:
		return p.EmptyBody && !p.NoIndex || !e.noWordReview[p.URL] && !extract.NeedsSegmentation(p.Lang) && (p.WordCount > 0 || p.TextHash != "")
	case extract.IssueCodeDuplicateContentNormalized:
		_, err := hex.DecodeString(p.NormalizedTokenHash)
		return p.WordCount >= extract.DefaultDuplicateContentMinWordCount && len(p.NormalizedTokenHash) == 64 && err == nil
	case extract.IssueCodeJSONLDInvalid:
		return p.JSONLDCount > 0 || p.HasValidJSONLD || p.InvalidJSONLDCount > 0
	case extract.IssueCodeXRobotsNoindex:
		return p.DirectivesObserved
	case extract.IssueCodeAnswerReadinessWeak:
		words := p.WordCount
		if p.ContentWords != nil {
			words = *p.ContentWords
		}
		return words >= extract.DefaultThinContentWordThreshold && !p.NoIndex && !p.NoSnippet
	case extract.IssueCodeMainLandmarkMissing, extract.IssueCodeMultipleMainLandmarks:
		return p.Accessible.HasMainLandmark != nil
	case extract.IssueCodeHeadingLevelSkip:
		return p.Accessible.HeadingOutlineEvaluated
	case extract.IssueCodeUnnamedButton:
		return p.Accessible.Controls != nil && p.Accessible.Controls.Buttons > 0
	case "placeholder_only_field", extract.IssueCodeUnlabelledFormField:
		return p.Accessible.Controls != nil && p.Accessible.Controls.Fields > 0
	case extract.IssueCodeUnlabelledLink:
		return p.Accessible.UnlabelledLinksEvaluated
	case extract.IssueCodeMissingImageAlt:
		return len(e.imageAlt[p.URL]) > 0
	case extract.IssueCodeInternalLinkToRedirect, extract.IssueCodeBrokenInternalLink, extract.IssueCodeInternalLinkToNoncanonical, extract.IssueCodeEmptyAnchorText:
		if code == extract.IssueCodeEmptyAnchorText && p.Accessible.UnlabelledLinksEvaluated {
			return false
		}
		for url, l := range e.links[p.URL] {
			if e.linkObserved(code, url, l) {
				return true
			}
		}
		return false
	}
	return true
}

func (e evidence) linkObserved(code, url string, l linkTarget) bool {
	switch code {
	case extract.IssueCodeEmptyAnchorText:
		return l.textLink
	case extract.IssueCodeInternalLinkToNoncanonical:
		p, ok := e.pages[url]
		if !ok || ruleNumber(e.ruleVersion()) < 26 || p.CanonicalURL == "" || p.CanonicalURL == url {
			return ok
		}
		dest := e.pages[p.CanonicalURL]
		attempt := e.attempts[p.CanonicalURL]
		return dest.StatusCode == 200 && !dest.NoIndex && (dest.CanonicalURL == dest.URL || dest.CanonicalCount == 0 && dest.CanonicalURL == "") &&
			e.observedSuccess(p.CanonicalURL) && attempt.StatusCode != nil && *attempt.StatusCode == 200 && !redirected(attempt)
	}
	a, ok := e.attempts[url]
	if code == extract.IssueCodeInternalLinkToRedirect && redirected(a) {
		return true
	}
	return ok && !e.excluded(a) && !e.incompleteBody(url) && (a.StatusCode != nil || code == extract.IssueCodeBrokenInternalLink && a.ErrorType != "")
}

func (e evidence) denominator(code string) int {
	if code == "meta_refresh_redirect" || code == "meta_refresh_loop" {
		return 0
	}
	if subjectScope(code) == "site" {
		return 1
	}
	seen := map[string]bool{}
	for _, p := range e.pages {
		if code == "page_alias" && extract.ExactContentKey(p.TextHash) == "" {
			continue
		}
		if e.eligible(p, code) {
			seen[e.subject(p.URL)] = true
		}
	}
	return len(seen)
}

// usualHeadings finds main headings that are the only one on some page.
func (e evidence) usualHeadings() map[string]bool {
	usual := map[string]bool{}
	for _, p := range e.pages {
		if own := p.Accessible.Locators[extract.IssueCodeMultipleH1]; p.H1Count == 1 && len(own) == 1 && own[0] != "" {
			usual[own[0]] = true
		}
	}
	return usual
}

// surplusHeadings leaves out headings that are also the only one on other
// pages. The site's own title is right there, so the fault is the other one.
func surplusHeadings(usual map[string]bool, keys, elements []string) ([]string, []string) {
	extra := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return usual[k] })
	if len(extra) == 0 || len(extra) == len(keys) {
		return keys, elements
	}
	shown := slices.DeleteFunc(slices.Clone(elements), func(s string) bool {
		return slices.ContainsFunc(keys, func(k string) bool { return usual[k] && extract.SameElement(s, k) })
	})
	if len(shown) == 0 {
		shown = elements
	}
	return extra, shown
}

// otherForm counts linked addresses on the same host with or without www, next
// to the linked addresses that belong to the crawl. A crawl stays on its own
// hosts, so it reads none of the first kind.
func (e evidence) otherForm() (host string, links, own int) {
	seen := map[string]bool{}
	hosts := map[string]int{}
	for _, l := range e.run.Links {
		if read := e.linkAddress(l); read != "" {
			if !seen[read] {
				seen[read] = true
				own++
			}
			continue
		}
		if seen[l.TargetURL] {
			continue
		}
		if e.attempts[l.TargetURL].URL != "" || !onlyWWWDiffers(l.SourceURL, l.TargetURL) {
			continue
		}
		seen[l.TargetURL] = true
		if u, err := url.Parse(l.TargetURL); err == nil {
			hosts[strings.ToLower(u.Host)]++
		}
	}
	for h, n := range hosts {
		if n > links || n == links && h < host {
			host, links = h, n
		}
	}
	return host, links, own
}

// onlyWWWDiffers reports two forms of one address, with and without www.
func onlyWWWDiffers(a, b string) bool {
	x, e1 := url.Parse(a)
	y, e2 := url.Parse(b)
	if e1 != nil || e2 != nil {
		return false
	}
	from, to := strings.ToLower(x.Host), strings.ToLower(y.Host)
	return from != "" && from != to && strings.TrimPrefix(from, "www.") == strings.TrimPrefix(to, "www.")
}

func (e evidence) elements(issue seo.DetectedIssue) []string {
	a := e.pages[issue.URL].Accessible
	if samples := a.Elements[issue.Code]; len(samples) > 0 {
		return samples
	}
	if len(a.LinkElements) == 0 {
		return nil
	}
	switch issue.Code {
	case extract.IssueCodeBrokenInternalLink, extract.IssueCodeInternalLinkToRedirect, extract.IssueCodeInternalLinkToNoncanonical, extract.IssueCodeEmptyAnchorText:
		var out []string
		seen := map[string]bool{}
		for _, l := range e.run.Links {
			read := e.linkAddress(l)
			if l.SourceURL != issue.URL || read == "" || seen[l.TargetURL] {
				continue
			}
			if tag := a.LinkElements[l.TargetURL]; tag != "" && e.linkFailed(issue.Code, read, e.links[l.SourceURL][read]) {
				seen[l.TargetURL] = true
				out = append(out, tag)
				if len(out) == 3 {
					break
				}
			}
		}
		return out
	}
	return nil
}
