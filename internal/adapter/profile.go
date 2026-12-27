package adapter

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const profilePathLimit = 2500

type profileReview struct {
	a            *seo.ProfileAudit
	origin       string
	pages        map[string]report.PageFact
	attempts     map[string]report.AttemptFact
	dispositions map[string]string
	index        map[string]seo.IndexingDecision
	locales      map[string]*seo.LocaleRow
	entities     map[string]*seo.EntityPage
	links        map[string]map[string]bool
	renders      map[string]*seo.RenderObservation
	scans        map[string][]report.ScannedState
	vitals       map[string][]report.FieldAssessment
	exceptions   map[[2]string]*seo.ProfileException
	variants     map[string]seo.ProfileVariant
}

func (c *profileReview) limit(why string) {
	c.a.Incomplete = true
	if !slices.Contains(c.a.Limitations, why) {
		c.a.Limitations = append(c.a.Limitations, why)
	}
}

func profileRun(s report.RunSnapshot) (string, string, error) {
	var cfg seo.RuntimeConfig
	if s.RunID < 1 || s.ConfigJSON != "" && json.Unmarshal([]byte(s.ConfigJSON), &cfg) != nil {
		return "", "", fmt.Errorf("invalid profile run settings")
	}
	seed := cmp.Or(cfg.SeedURL, s.BaseURL)
	key, err := normalize.Normalize(seed)
	if err != nil {
		return "", "", fmt.Errorf("invalid saved profile origin")
	}
	u, err := url.Parse(key)
	if err != nil || u.Hostname() == "" {
		return "", "", fmt.Errorf("missing saved profile origin")
	}
	if u.Scheme == "http" && u.Port() == "" {
		for _, a := range s.Attempts {
			if a.URL == key && a.StatusCode != nil && *a.StatusCode == 200 && strings.HasPrefix(a.FinalURL, "https://"+u.Host+"/") {
				u.Scheme = "https"
				break
			}
		}
	}
	origin, err := config.ReleaseOrigin(u.Scheme + "://" + u.Host)
	if err != nil {
		return "", "", err
	}
	stamp := cmp.Or(s.StartedAt, s.CreatedAt)
	at, err := time.Parse(time.DateTime, stamp)
	if err != nil {
		at, err = time.Parse(time.RFC3339, stamp)
	}
	if err != nil {
		return "", "", fmt.Errorf("invalid profile run date")
	}
	return origin, at.UTC().Format(time.DateOnly), nil
}

// AuditProfile evaluates a single immutable run. A profile can require a
// specific route, but cannot enqueue that route or alter the crawler policy.
func AuditProfile(s report.RunSnapshot, p *seo.SiteProfile) (*seo.ProfileAudit, error) {
	// Validate a copy in case a caller supplied typed data rather than a
	// parsed file. Canonicalizing selectors must not modify caller inputs.
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	p, err = config.ParseProfile(raw)
	if err != nil {
		return nil, err
	}
	origin, day, err := profileRun(s)
	if err != nil {
		return nil, err
	}
	a := &seo.ProfileAudit{Version: 1, RunID: s.RunID, ProfileID: p.ID, Revision: p.Revision, Owner: p.Owner, Effective: p.Effective, Expires: p.Expires, AsOf: day, CanonicalOrigin: p.CanonicalOrigin,
		Status: "pass", Counts: map[string]int{"pass": 0, "unknown": 0, "fail": 0, "excepted": 0}, Rows: []seo.ProfileCheck{}}
	c := &profileReview{a: a, origin: origin, pages: map[string]report.PageFact{}, attempts: map[string]report.AttemptFact{}, dispositions: s.Dispositions,
		index: map[string]seo.IndexingDecision{}, locales: map[string]*seo.LocaleRow{}, entities: map[string]*seo.EntityPage{}, links: map[string]map[string]bool{},
		renders: map[string]*seo.RenderObservation{}, scans: map[string][]report.ScannedState{}, vitals: map[string][]report.FieldAssessment{},
		exceptions: map[[2]string]*seo.ProfileException{}, variants: map[string]seo.ProfileVariant{}}
	if day < p.Effective || day >= p.Expires {
		a.Status = "expired"
		if day < p.Effective {
			a.Status = "not_yet_effective"
		}
		c.limit(a.Status)
		return a, nil
	}
	if !s.Exhausted() {
		c.limit("incomplete_crawl")
	}
	if s.Discovery != nil && s.Discovery.Partial {
		c.limit("partial_discovery")
	}
	if s.NormalizationVersion != normalize.Version {
		c.limit("legacy_url_identity")
	}
	for i := range p.Exceptions {
		x := &p.Exceptions[i]
		if day >= x.Expires {
			a.Expired = append(a.Expired, *x)
			continue
		}
		c.exceptions[[2]string{x.Path, x.Check}] = x
	}
	for _, v := range p.Variants {
		c.variants[v.Path] = v
	}
	paths := c.collect(s, p)
	matched := map[string]bool{}
	for _, path := range paths {
		t := config.ProfileTemplateFor(p, path)
		if t == nil {
			continue
		}
		if a.Paths == profilePathLimit {
			c.limit("path_limit")
			break
		}
		a.Paths++
		matched[t.ID] = true
		if t.Intent != "redirect" {
			c.add(t, path, "intent", c.intent(path, t.Intent))
		}
		for _, check := range t.Checks {
			c.add(t, path, check, c.evaluate(path, t, check))
		}
	}
	for i := range p.Templates {
		t := &p.Templates[i]
		if !matched[t.ID] {
			c.add(t, cmp.Or(t.Path, t.Prefix), "coverage", missingEvidence("at least one matching route", "no captured match"))
		}
	}
	if a.Counts["unknown"] > 0 {
		c.limit("missing_evidence")
	}
	if a.Incomplete {
		a.Status = "unknown"
	}
	if a.Counts["fail"] > 0 {
		a.Status = "fail"
	}
	return a, nil
}

func (c *profileReview) collect(s report.RunSnapshot, p *seo.SiteProfile) []string {
	paths := map[string]bool{}
	add := func(key string) {
		if strings.HasPrefix(key, c.origin+"/") {
			paths[strings.TrimPrefix(key, c.origin)] = true
		}
	}
	for _, t := range p.Templates {
		if t.Path != "" {
			paths[t.Path] = true
		}
	}
	for _, page := range s.Pages {
		if !isDocument(page.ContentType) {
			continue
		}
		c.pages[page.URL] = page
		add(page.URL)
	}
	for _, at := range s.Attempts {
		c.attempts[at.URL] = at
		if at.StatusCode == nil || *at.StatusCode >= 300 || at.ContentType == "" || isDocument(at.ContentType) {
			add(at.URL)
		}
	}
	for key, d := range s.Dispositions {
		switch d {
		case "budget", "request_limit", "sign_in", "depth", "session_limit", "query_family_limit", "template_limit", "calendar_limit", "unobserved", "filter", "paused", "stopped", "blocked", "robots_unavailable", "rate_limited", "extraction_failed", "incomplete_body", "file_too_large":
			add(key)
		}
	}
	for _, d := range s.Indexing {
		c.index[d.URL] = d
	}
	if s.Locale != nil {
		for i := range s.Locale.Rows {
			r := &s.Locale.Rows[i]
			c.locales[r.URL] = r
		}
	}
	if s.Entities != nil {
		for i := range s.Entities.Pages {
			r := &s.Entities.Pages[i]
			c.entities[r.URL] = r
		}
	}
	if s.Rendering != nil {
		for i := range s.Rendering.Pages {
			r := &s.Rendering.Pages[i]
			c.renders[r.URL] = r
		}
	}
	if s.Experience != nil {
		for _, scan := range s.Experience.Scans {
			if scan.State == "initial" {
				c.scans[scan.URL] = append(c.scans[scan.URL], scan)
			}
		}
		for _, f := range s.Experience.Field {
			if f.Scope == "url" && f.FormFactor == "mobile" {
				c.vitals[f.URL] = append(c.vitals[f.URL], f)
			}
		}
	}
	for _, l := range s.Links {
		target := l.ReadURL()
		if target == "" {
			continue
		}
		if c.links[l.SourceURL] == nil {
			c.links[l.SourceURL] = map[string]bool{}
		}
		c.links[l.SourceURL][target] = true
	}
	return slices.Sorted(maps.Keys(paths))
}

type profileResult struct{ state, expected, observed, reason string }

func compareEvidence(expected, observed string, ok bool) profileResult {
	state := "fail"
	if ok {
		state = "pass"
	}
	return profileResult{state: state, expected: expected, observed: observed}
}

func missingEvidence(expected, why string) profileResult {
	return profileResult{state: "unknown", expected: expected, observed: why}
}

func (c *profileReview) add(t *seo.ProfileTemplate, path, check string, r profileResult) {
	row := seo.ProfileCheck{Template: t.ID, Path: path, Check: check, Expected: r.expected, Observed: r.observed, State: r.state, Owner: c.a.Owner, Reason: r.reason}
	if x := c.exceptions[[2]string{path, check}]; x != nil && row.State == "fail" {
		row.State = "excepted"
		row.Exception = x
	}
	c.a.Rows = append(c.a.Rows, row)
	c.a.Counts[row.State]++
}

func (c *profileReview) intent(path, intent string) profileResult {
	key := c.origin + path
	if incompleteProfileEvidence(c.dispositions[key]) {
		return missingEvidence(intent, c.dispositions[key])
	}
	at := c.attempts[key]
	if at.StatusCode != nil && seo.RetryLater(*at.StatusCode, at.ErrorType) {
		return missingEvidence(intent, "rate_limited")
	}
	if at.StatusCode != nil && *at.StatusCode >= 400 {
		return compareEvidence(intent, fmt.Sprintf("HTTP %d", *at.StatusCode), false)
	}
	if at.Redirected || at.FinalURL != "" && at.FinalURL != key {
		return compareEvidence(intent, "redirect to "+at.FinalURL, false)
	}
	page, ok := c.pages[key]
	if !ok || page.StatusCode == 206 || page.StatusCode < 200 || page.StatusCode >= 300 {
		return missingEvidence(intent, cmp.Or(c.dispositions[key], "no complete HTML document"))
	}
	switch d := c.index[key].Index; d {
	case "unrestricted", "restricted":
		return compareEvidence(intent, d, (d == "unrestricted") == (intent == "public"))
	default:
		return missingEvidence(intent, "index controls unavailable")
	}
}

func incompleteProfileEvidence(state string) bool {
	switch state {
	case "blocked", "budget", "request_limit", "sign_in", "stopped", "paused", "robots_unavailable", "rate_limited", "extraction_failed", "file_too_large", "incomplete_body", "unobserved":
		return true
	}
	return false
}

func (c *profileReview) redirect(path, target string) profileResult {
	key := c.origin + path
	a := c.attempts[key]
	expected := "one 301 or 308 to " + target
	if a.StatusCode == nil {
		return missingEvidence(expected, cmp.Or(c.dispositions[key], "no response"))
	}
	if len(a.Hops) == 0 {
		if !a.Redirected && a.FinalURL == key {
			return compareEvidence(expected, fmt.Sprintf("HTTP %d", *a.StatusCode), false)
		}
		return missingEvidence(expected, "redirect history unavailable")
	}
	hops := a.Hops
	for len(hops) > 1 && hops[0].Try != hops[len(hops)-1].Try {
		hops = hops[1:]
	}
	first := hops[0]
	if first.StatusCode == 0 {
		return missingEvidence(expected, "no initial response")
	}
	if first.StatusCode != 301 && first.StatusCode != 308 {
		return compareEvidence(expected, fmt.Sprintf("HTTP %d", first.StatusCode), false)
	}
	to, err := normalize.Normalize(first.ResolvedURL)
	if err != nil || to == "" {
		return missingEvidence(expected, "redirect target unavailable")
	}
	if to != c.origin+target || len(hops) > 2 {
		return compareEvidence(expected, fmt.Sprintf("HTTP %d to %s, %d responses", first.StatusCode, to, len(hops)), false)
	}
	if len(hops) < 2 || hops[1].StatusCode == 0 {
		return missingEvidence(expected, "destination not observed")
	}
	if hops[1].StatusCode != 200 || a.FinalURL != to {
		return compareEvidence(expected, fmt.Sprintf("destination HTTP %d", hops[1].StatusCode), false)
	}
	result := c.intent(target, "public")
	result.expected = expected
	result.observed = fmt.Sprintf("HTTP %d to %s · %s", first.StatusCode, target, result.observed)
	return result
}
