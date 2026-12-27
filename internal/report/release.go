package report

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	ReleasePass       = "pass"
	ReleaseRegression = "regression"
	ReleaseIncomplete = "incomplete"
	ReleaseError      = "execution_error"
)

// EffectiveSettings deliberately excludes raw URLs, headers and filter values.
type EffectiveSettings struct {
	LocaleProfile     string  `json:"locale_profile,omitempty"`
	Revision          string  `json:"source_revision,omitempty"`
	MaxURLs           int     `json:"max_urls"`
	MaxDepth          int     `json:"max_depth"`
	Concurrency       int     `json:"concurrency"`
	Delay             float64 `json:"delay"`
	FollowRedirects   bool    `json:"follow_redirects"`
	RespectRobots     bool    `json:"respect_robots"`
	CrawlExternal     bool    `json:"crawl_external"`
	Requests          int     `json:"max_requests"`
	RequestsPerOrigin int     `json:"max_requests_per_origin"`
	MaxBytes          int64   `json:"max_bytes"`
	DurationSeconds   int     `json:"max_duration_seconds"`
	FilterDigest      string  `json:"filter_digest,omitempty"`
	IncludeRules      int     `json:"include_rules"`
	ExcludeRules      int     `json:"exclude_rules"`
}

func effectiveSettings(c seo.RuntimeConfig) EffectiveSettings {
	return EffectiveSettings{
		LocaleProfile: c.LocaleProfile,
		Revision:      c.SourceRevision, MaxURLs: c.MaxURLs, MaxDepth: c.MaxDepth, Concurrency: c.Concurrency, Delay: c.Delay,
		FollowRedirects: c.FollowRedirects, RespectRobots: c.RespectRobots, CrawlExternal: c.CrawlExternal,
		Requests: c.MaxRequests, RequestsPerOrigin: c.MaxRequestsPerOrigin, MaxBytes: c.MaxBytes, DurationSeconds: c.MaxDurationSeconds,
		FilterDigest: c.FilterDigest, IncludeRules: c.IncludeRules, ExcludeRules: c.ExcludeRules,
	}
}

type ReleaseRun struct {
	RunID                int64             `json:"run_id"`
	Origin               string            `json:"origin"`
	State                string            `json:"state"`
	RuleVersion          string            `json:"rule_version"`
	NormalizationVersion string            `json:"normalization_version"`
	Settings             EffectiveSettings `json:"settings"`
}

type ReleaseResult struct {
	Version           int                    `json:"version"`
	Verdict           string                 `json:"verdict"`
	ContractHash      string                 `json:"contract_sha256"`
	AsOf              string                 `json:"as_of"`
	Environment       string                 `json:"environment"`
	Base              ReleaseRun             `json:"base"`
	Target            ReleaseRun             `json:"target"`
	RequiredPercent   int                    `json:"minimum_coverage_percent"`
	Total             int                    `json:"total_routes"`
	Observed          int                    `json:"observed_routes"`
	UnknownCritical   int                    `json:"unknown_critical"`
	Failing           int                    `json:"failing_routes"`
	Waived            int                    `json:"waived_findings"`
	IncompleteReasons []string               `json:"incomplete_reasons,omitempty"`
	Expired           []config.ReleaseWaiver `json:"expired_waivers,omitempty"`
	Groups            []ReleaseGroup         `json:"groups"`
	Routes            []ReleaseDecision      `json:"routes"`
}

type ReleaseGroup struct {
	Code     string   `json:"code"`
	Owner    string   `json:"owner"`
	Family   string   `json:"family"`
	Affected int      `json:"affected_routes"`
	Eligible int      `json:"eligible_routes"`
	Examples []string `json:"examples"`
	Action   string   `json:"action"`
}

type ReleaseDecision struct {
	ResolvedSubjects map[string][]string `json:"-"`
	config.ReleaseRoute
	Base     ReleaseObservation `json:"base"`
	Target   ReleaseObservation `json:"target"`
	Verdict  string             `json:"verdict"`
	Findings []ReleaseFinding   `json:"findings,omitempty"`
	Unknown  []string           `json:"unknown,omitempty"`
	Eligible []string           `json:"eligible_controls,omitempty"`
	Retest   []string           `json:"retest_argv,omitempty"`
}

type ReleaseObservation struct {
	URL                string   `json:"url"`
	FinalURL           string   `json:"final_url,omitempty"`
	Status             int      `json:"status,omitempty"`
	Disposition        string   `json:"disposition"`
	Index              string   `json:"index"`
	Preview            string   `json:"preview"`
	Canonical          string   `json:"canonical,omitempty"`
	RestrictedProducts []string `json:"restricted_products,omitempty"`
	RestrictedPreviews []string `json:"restricted_previews,omitempty"`
}

// ReleaseControlID is the route-level unit that can be assigned and waived.
// Changes to owners, timestamps, occurrence text or run IDs must not rename it.
func ReleaseControlID(origin, path, code string) string {
	h := sha256.Sum256([]byte("release-v1\x00" + origin + "\x00" + path + "\x00" + code))
	return fmt.Sprintf("control-%x", h[:12])
}

type ReleaseFinding struct {
	Subject  string                `json:"subject,omitempty"`
	ID       string                `json:"control_id"`
	Code     string                `json:"code"`
	Evidence string                `json:"evidence"`
	Waiver   *config.ReleaseWaiver `json:"waiver,omitempty"`
}

type releaseEvidence struct {
	evidence
	runInfo   ReleaseRun
	config    seo.RuntimeConfig
	indexing  map[string]seo.IndexingDecision
	findings  map[string]map[string][]string
	providers map[string][]seo.ProviderDecision
}

func releaseInputs(run RunSnapshot, origin string) (releaseEvidence, error) {
	e := releaseEvidence{evidence: indexRun(run), indexing: map[string]seo.IndexingDecision{}, findings: map[string]map[string][]string{}, providers: map[string][]seo.ProviderDecision{}}
	if err := json.Unmarshal([]byte(run.ConfigJSON), &e.config); err != nil {
		return e, fmt.Errorf("run %d: invalid saved settings", run.RunID)
	}
	seed, err := url.Parse(cmp.Or(e.config.SeedURL, run.BaseURL))
	if err != nil || seed.User != nil {
		return e, fmt.Errorf("run %d: invalid seed", run.RunID)
	}
	actual, err := config.ReleaseOrigin(seed.Scheme + "://" + seed.Host)
	if err != nil || actual != origin {
		return e, fmt.Errorf("run %d does not match its declared origin", run.RunID)
	}
	e.runInfo = ReleaseRun{RunID: run.RunID, Origin: origin, State: run.State, RuleVersion: e.ruleVersion(), NormalizationVersion: run.NormalizationVersion, Settings: effectiveSettings(e.config)}
	for _, d := range run.Indexing {
		e.indexing[d.URL] = d
	}
	for k := range e.findingKeys() {
		if k.Scope != "page" {
			continue
		}
		if e.findings[k.URL] == nil {
			e.findings[k.URL] = map[string][]string{}
		}
		values := e.findings[k.URL]
		values[k.Code] = append(values[k.Code], relativeTo(origin, k.Target))
	}
	if run.ProviderPolicy != nil {
		for _, d := range run.ProviderPolicy.Decisions {
			if d.Intent == "wanted" || d.Intent == "excluded" {
				key := releaseKey(d.URL)
				e.providers[key] = append(e.providers[key], d)
			}
		}
	}
	return e, nil
}

func relativeTo(origin, raw string) string {
	if strings.HasPrefix(raw, origin+"/") {
		return raw[len(origin):]
	}
	return raw
}

// Compare contract and provider URLs using the crawler's identity. Keep the
// original request spelling for display, control IDs and retest arguments.
func releaseKey(raw string) string {
	key, err := normalize.Normalize(raw)
	if err != nil {
		// An invalid saved URL must not alias another record through an empty key.
		return raw
	}
	return key
}

type releaseRouteEvidence struct {
	*releaseEvidence
	raw, key string
}

func (e *releaseEvidence) route(path string) releaseRouteEvidence {
	raw := e.runInfo.Origin + path
	return releaseRouteEvidence{releaseEvidence: e, raw: raw, key: releaseKey(raw)}
}

func (e releaseRouteEvidence) observe() (ReleaseObservation, bool) {
	key := e.key
	a, ok := e.attempts[key]
	d := e.indexing[key]
	state := cmp.Or(e.run.Dispositions[key], d.Crawl, "unobserved")
	out := ReleaseObservation{URL: e.raw, FinalURL: a.FinalURL, Disposition: state, Index: cmp.Or(d.Index, "unknown"), Preview: cmp.Or(d.Preview, "unknown"), Canonical: e.pages[key].CanonicalURL}
	for _, v := range d.Products {
		if v.Preview == "restricted" {
			out.RestrictedPreviews = append(out.RestrictedPreviews, v.Product)
		}
		if v.Index == "restricted" {
			out.RestrictedProducts = append(out.RestrictedProducts, v.Product)
		}
	}
	if a.StatusCode != nil {
		out.Status = *a.StatusCode
	}
	// The contract names this route, so a 403 is its answer.
	if !ok || e.unanswered(a) || e.incompleteBody(key) || state == "extraction_failed" {
		return out, false
	}
	// An actual error response or an observed redirect is testable. A timeout,
	// DNS failure or an HTML page without response evidence is inconclusive.
	if out.Status >= 400 || redirected(a) {
		return out, true
	}
	_, hasPage := e.pages[key]
	return out, e.observedSuccess(key) && hasPage && d.Crawl == "fetched" && out.Index != "unknown" && out.Preview != "unknown"
}

func (d *ReleaseDecision) add(code, why string) {
	d.Findings = append(d.Findings, ReleaseFinding{Code: code, Evidence: why})
}

func (d *ReleaseDecision) assess(base, target releaseRouteEvidence, baseObserved bool) {
	b, t := d.Base, d.Target
	a := target.attempts[target.key]
	d.Eligible = append(d.Eligible, "http_failure")
	if t.Status >= 400 || seo.AttemptStatus(a.ErrorType).IsRedirectFailure() {
		d.add("http_failure", fmt.Sprintf("HTTP %d %s", t.Status, a.ErrorType))
		return
	}
	if d.Visibility == "redirect" {
		d.checkMigration(a, target.runInfo.Origin)
		return
	}
	// A change requires a testable baseline, even if a partial crawl saved
	// some fields. Direct target requirements remain independently testable.
	if baseObserved {
		d.Eligible = append(d.Eligible, "unexpected_redirect")
	}
	if redirected(a) {
		if !baseObserved {
			return
		}
		if !redirected(base.attempts[base.key]) || relativeTo(base.runInfo.Origin, b.FinalURL) != relativeTo(target.runInfo.Origin, t.FinalURL) || t.FinalURL == target.key {
			d.add("unexpected_redirect", fmt.Sprintf("HTTP redirect to %s", t.FinalURL))
		} else {
			// An old redirect alone cannot prove that the requested page is public.
			d.Unknown = append(d.Unknown, "redirected_route")
		}
		return
	}
	if t.Index == "unknown" || t.Preview == "unknown" {
		return
	}
	d.checkVisibility(baseObserved)
	if baseObserved {
		d.checkCanonical(base, target)
		d.checkNewIssues(base, target)
	}
	d.checkProviders(base.providers[policyKey(base.key)], target.providers[policyKey(target.key)])
	slices.Sort(d.Unknown)
}

func (d *ReleaseDecision) checkMigration(a AttemptFact, origin string) {
	t := d.Target
	d.Eligible = append(d.Eligible, "migration_redirect")
	// Inspect the last try only. An earlier transient 5xx does not
	// create a spurious hop in a later successful migration.
	if len(a.Hops) == 0 || (redirected(a) && a.StatusCode != nil && *a.StatusCode >= 300 && *a.StatusCode < 400) {
		d.Unknown = append(d.Unknown, "migration_unverified")
		return
	}
	last := a.Hops[len(a.Hops)-1].Try
	var hops []seo.ResponseHop
	for _, h := range a.Hops {
		if h.Try == last {
			hops = append(hops, h)
		}
	}
	expected := origin + d.MigrationTarget
	if len(hops) != 2 || (hops[0].StatusCode != 301 && hops[0].StatusCode != 308) || t.Status != 200 || t.FinalURL != releaseKey(expected) {
		d.add("migration_redirect", fmt.Sprintf("Expected one permanent redirect to %s, observed %d responses ending at HTTP %d %s", expected, len(hops), t.Status, t.FinalURL))
	}
}

func (d *ReleaseDecision) checkVisibility(baseObserved bool) {
	b, t := d.Base, d.Target
	if d.Visibility == "public" {
		if !slices.Contains(d.Allowed, "preview_noindex") {
			d.Eligible = append(d.Eligible, "public_noindex")
			if t.Index == "restricted" || len(t.RestrictedProducts) > 0 {
				d.add("public_noindex", fmt.Sprintf("index=%s restricted products=%s", t.Index, strings.Join(t.RestrictedProducts, ",")))
			}
		}
		if baseObserved && b.Preview != "restricted" && b.Preview != "unknown" {
			d.Eligible = append(d.Eligible, "snippet_restricted")
			var disabled []string
			for _, v := range t.RestrictedPreviews {
				if !slices.Contains(b.RestrictedPreviews, v) {
					disabled = append(disabled, v)
				}
			}
			if t.Preview == "restricted" {
				d.add("snippet_restricted", "Search previews were disabled.")
			} else if len(disabled) > 0 {
				d.add("snippet_restricted", "New preview restrictions for "+strings.Join(disabled, ", "))
			}
		}
	} else {
		d.Eligible = append(d.Eligible, "missing_exclusion")
		if t.Index == "unrestricted" {
			d.add("missing_exclusion", "Expected a generic noindex directive.")
		}
	}
}

func (d *ReleaseDecision) checkCanonical(base, target releaseRouteEvidence) {
	production, candidate := base.runInfo.Origin, target.runInfo.Origin
	b, t := d.Base, d.Target
	// Map only the two declared origins. A preview canonical pointing back to
	// production needs an explicit exception and must preserve the same path.
	expected := b.Canonical
	if expected != "" || t.Canonical == target.key {
		d.Eligible = append(d.Eligible, "canonical_changed")
	}
	if b.Canonical != "" && strings.HasPrefix(b.Canonical, production+"/") {
		expected = candidate + relativeTo(production, b.Canonical)
	}
	if b.Canonical == "" && t.Canonical != "" && t.Canonical != target.key {
		d.Eligible = append(d.Eligible, "canonical_changed")
		if !(slices.Contains(d.Allowed, "production_canonical") && t.Canonical == base.key) {
			d.add("canonical_changed", "New non-self canonical "+t.Canonical)
		}
	}
	if b.Canonical != "" && t.Canonical != expected && !(slices.Contains(d.Allowed, "production_canonical") && t.Canonical == b.Canonical) {
		d.add("canonical_changed", fmt.Sprintf("Expected %s, observed %s", expected, cmp.Or(t.Canonical, "no unique declaration")))
	}
}

func (d *ReleaseDecision) checkNewIssues(base, target releaseRouteEvidence) {
	for _, code := range []string{extract.IssueCodeCanonicalInvalid, extract.IssueCodeCanonicalConflict, extract.IssueCodeMissingTitle, extract.IssueCodeTemplateVariableLeak, extract.IssueCodeBrokenInternalLink} {
		before, after := base.findings[base.key][code], target.findings[target.key][code]
		if code != extract.IssueCodeBrokenInternalLink || target.eligible(target.pages[target.key], code) {
			d.Eligible = append(d.Eligible, code)
		}
		before = append(slices.Clone(before), base.delivered(code)...)
		after = append(slices.Clone(after), target.delivered(code)...)
		previous := map[string]bool{}
		for _, v := range before {
			previous[v] = true
			if code == extract.IssueCodeBrokenInternalLink && v != "" {
				key := v
				if strings.HasPrefix(key, "/") {
					key = target.runInfo.Origin + key
				}
				if link, present := target.links[target.key][key]; present && !target.linkObserved(code, key, link) {
					d.Unknown = append(d.Unknown, "link_not_retested:"+v)
				}
			}
		}
		slices.Sort(after)
		for _, v := range slices.Compact(after) {
			if code == extract.IssueCodeBrokenInternalLink && !previous[v] && base.leftOut(v) {
				d.Unknown = append(d.Unknown, "link_not_retested:"+v)
				continue
			}
			if !previous[v] {
				note := "New finding on " + d.Target.URL
				if v != "" {
					note += " → " + v
				}
				d.add(code, note)
				if code == extract.IssueCodeBrokenInternalLink {
					d.Findings[len(d.Findings)-1].Subject = v
				}
			}
		}
	}
}

// leftOut reports an old http:// link that the page had before, in a crawl by an
// older version that did not follow it. The link may have been broken then.
func (e releaseRouteEvidence) leftOut(target string) bool {
	if p, ok := e.pages[e.key]; !ok || p.Accessible.Capture >= 27 {
		return false
	}
	return slices.ContainsFunc(e.run.Links, func(l LinkFact) bool {
		read := normalize.SecureKey(l.SourceURL, l.TargetURL)
		if l.IsInternal || read == "" || releaseKey(l.SourceURL) != e.key || relativeTo(e.runInfo.Origin, read) != target {
			return false
		}
		link, known := e.links[e.key][read]
		return !known || !e.linkObserved(extract.IssueCodeBrokenInternalLink, read, link)
	})
}

// delivered looks at the title itself where the rules leave the finding out. A
// script may still set the title, but a release must not pass while the delivered
// title is empty or a template.
func (e releaseRouteEvidence) delivered(code string) []string {
	p, ok := e.pages[e.key]
	switch {
	case !ok:
	case code == extract.IssueCodeMissingTitle && p.ScriptOnly && extract.EmptyTitle(p.Title):
		return []string{""}
	case code == extract.IssueCodeTemplateVariableLeak:
		return extract.TemplateFields(p.Title, p.MetaDescription)
	}
	return nil
}

// Provider evidence retains only a digest of the query, including for URLs
// with non-sensitive parameters. Use the same identity when joining routes.
func policyKey(raw string) string {
	path, query, ok := strings.Cut(raw, "?")
	if !ok {
		return path
	}
	sum := sha256.Sum256([]byte(query))
	return fmt.Sprintf("%s?redacted-%x", path, sum[:16])
}

func (d *ReleaseDecision) checkProviders(before, after []seo.ProviderDecision) {
	seen := map[string]bool{}
	evaluated := false
	for _, p := range after {
		key := p.Product + "/" + p.Purpose
		seen[key] = true
		if slices.Contains(d.Allowed, "preview_noindex") && p.Reason == "noindex" {
			continue
		}
		switch {
		case strings.HasPrefix(p.Verdict, "unexpected_"):
			d.add("provider_policy_mismatch", key+" "+p.Verdict+" ("+p.Reason+")")
			d.Findings[len(d.Findings)-1].Subject = key + "/" + p.Intent
			evaluated = true
		case p.State == "unknown" || p.Verdict == "unknown" || p.Verdict == "review":
			d.Unknown = append(d.Unknown, "provider_unknown:"+key)
		default:
			evaluated = true
		}
	}
	for _, p := range before {
		key := p.Product + "/" + p.Purpose
		if !seen[key] {
			d.Unknown = append(d.Unknown, "provider_not_retested:"+key)
		}
	}
	if evaluated {
		d.Eligible = append(d.Eligible, "provider_policy_mismatch")
	}
}

// CheckRelease compares explicit routes even when a wider sitemap crawl is
// capped. Missing evidence on a required route is never a passing retest.
func CheckRelease(base, target RunSnapshot, c config.ReleaseContract, now time.Time) (ReleaseResult, error) {
	var result ReleaseResult
	if err := c.Validate(); err != nil {
		return result, err
	}
	if base.RunID <= 0 || target.RunID <= 0 || base.RunID == target.RunID {
		return result, fmt.Errorf("select two distinct runs")
	}
	before, err := releaseInputs(base, c.BaseOrigin)
	if err != nil {
		return result, err
	}
	after, err := releaseInputs(target, c.TargetOrigin)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return result, err
	}
	result = ReleaseResult{
		Version: 1, Verdict: ReleasePass, ContractHash: fmt.Sprintf("%x", sha256.Sum256(raw)),
		AsOf: now.UTC().Format(time.DateOnly), Environment: c.Environment,
		Base: before.runInfo, Target: after.runInfo,
		RequiredPercent: c.MinimumCoverage, Total: len(c.Routes), Groups: []ReleaseGroup{},
	}
	if base.State != string(seo.RunCompleted) || target.State != string(seo.RunCompleted) {
		result.IncompleteReasons = append(result.IncompleteReasons, "unfinished_run")
	}
	if c.SourceRevision != "" && after.config.SourceRevision != c.SourceRevision {
		result.IncompleteReasons = append(result.IncompleteReasons, "revision_mismatch")
	}
	if before.ruleVersion() != after.ruleVersion() || incompleteRules(before.ruleVersion()) || base.NormalizationVersion == "" || base.NormalizationVersion != target.NormalizationVersion {
		result.IncompleteReasons = append(result.IncompleteReasons, "incompatible_versions")
	}
	if before.config.AcceptLanguage != after.config.AcceptLanguage ||
		before.config.RespectRobots != after.config.RespectRobots ||
		before.config.FollowRedirects != after.config.FollowRedirects ||
		before.config.UserAgent != after.config.UserAgent ||
		before.config.CrawlExternal != after.config.CrawlExternal ||
		before.config.FilterDigest != after.config.FilterDigest {
		result.IncompleteReasons = append(result.IncompleteReasons, "incompatible_crawl_settings")
	}
	if base.Discovery != nil && base.Discovery.Partial || target.Discovery != nil && target.Discovery.Partial {
		result.IncompleteReasons = append(result.IncompleteReasons, "incomplete_discovery")
	}
	active := map[[2]string]*config.ReleaseWaiver{}
	for i := range c.Waivers {
		w := &c.Waivers[i]
		if w.Expires <= result.AsOf {
			result.Expired = append(result.Expired, *w)
			continue
		}
		active[[2]string{w.Path, w.Code}] = w
	}
	for _, route := range c.Routes {
		d := ReleaseDecision{ReleaseRoute: route, Verdict: ReleasePass}
		baseRoute, targetRoute := before.route(route.Path), after.route(route.Path)
		b, baseOK := baseRoute.observe()
		t, targetOK := targetRoute.observe()
		d.Base, d.Target = b, t
		if !baseOK {
			d.Unknown = append(d.Unknown, "base_unobserved")
		}
		if !targetOK {
			d.Unknown = append(d.Unknown, "target_unobserved")
		}
		if targetOK {
			d.assess(baseRoute, targetRoute, baseOK)
		}
		if len(d.Unknown) == 0 {
			result.Observed++
		} else {
			d.Verdict = ReleaseIncomplete
			if !route.Optional {
				result.UnknownCritical++
			}
		}
		for i := range d.Findings {
			item := &d.Findings[i]
			item.ID = ReleaseControlID(c.TargetOrigin, route.Path, item.Code)
			if item.Waiver = active[[2]string{route.Path, item.Code}]; item.Waiver != nil {
				result.Waived++
				continue
			}
			d.Verdict = ReleaseRegression
		}
		if d.Verdict == ReleaseRegression {
			result.Failing++
		}
		if d.Verdict != ReleasePass || len(d.Findings) > 0 {
			d.Retest = []string{"site-lens", "crawl", "run", t.URL}
			links := slices.ContainsFunc(d.Findings, func(f ReleaseFinding) bool { return f.Code == extract.IssueCodeBrokenInternalLink }) ||
				slices.ContainsFunc(d.Unknown, func(v string) bool { return strings.HasPrefix(v, "link_not_retested:") })
			if links {
				d.Retest = append(d.Retest, "--max-urls", "100", "--depth", "1")
			} else {
				d.Retest = append(d.Retest, "--max-urls", "1", "--depth", "0")
			}
			if c.SourceRevision != "" {
				d.Retest = append(d.Retest, "--revision", c.SourceRevision)
			}
		}
		result.Routes = append(result.Routes, d)
	}
	if result.UnknownCritical != 0 {
		result.IncompleteReasons = append(result.IncompleteReasons, "critical_unobserved")
	}
	if result.Observed*100 < result.RequiredPercent*result.Total {
		result.IncompleteReasons = append(result.IncompleteReasons, "insufficient_coverage")
	}
	if len(result.IncompleteReasons) > 0 {
		result.Verdict = ReleaseIncomplete
	}
	if result.Failing > 0 {
		result.Verdict = ReleaseRegression
	}
	result.groupFindings()
	return result, nil
}
