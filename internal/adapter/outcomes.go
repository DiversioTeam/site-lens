package adapter

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	maxOutcomeRows       = 100000
	maxOutcomeInputBytes = 64 << 20
)

type routeKey struct{ period, url string }
type outcomeJoin struct {
	audit     *report.OutcomeAudit
	origin    string
	zone      *time.Location
	routes    map[routeKey][]int
	bytesLeft int
	rowsLeft  int
}

func outcomeOrigin(seed, fallback string) (string, error) {
	if seed == "" {
		seed = fallback
	}
	u, err := url.Parse(seed)
	if err != nil || u.User != nil {
		return "", fmt.Errorf("invalid run origin")
	}
	return config.ReleaseOrigin(u.Scheme + "://" + u.Host)
}

// AuditOutcomes joins only the versions explicitly selected by the owner.
// A crawl records access and delivery to Site Lens. Provider and bot
// observations always retain their own timestamps and measurements.
func AuditOutcomes(db *storage.DB, snap report.RunSnapshot, raw []byte) (*report.OutcomeAudit, error) {
	p, err := analytics.ParseOutcomePlan(raw)
	if err != nil {
		return nil, err
	}
	if db == nil || p.RunID != snap.RunID || p.URLMappingVersion != snap.NormalizationVersion {
		return nil, fmt.Errorf("outcomes require the requested run and its matching URL mapping version")
	}
	var cfg seo.RuntimeConfig
	if snap.ConfigJSON != "" && json.Unmarshal([]byte(snap.ConfigJSON), &cfg) != nil {
		return nil, fmt.Errorf("invalid saved run settings")
	}
	if cfg.SourceRevision != "" && p.Revision != cfg.SourceRevision {
		return nil, fmt.Errorf("release revision differs from the selected crawl")
	}
	origin, err := outcomeOrigin(cfg.SeedURL, snap.BaseURL)
	if err != nil {
		return nil, err
	}
	a := &report.OutcomeAudit{Version: 1, PlanHash: fmt.Sprintf("%x", sha256.Sum256(raw)), RunID: p.RunID, BeforeRunID: p.BeforeRunID, Revision: p.Revision, ReleaseDate: p.ReleaseDate, AsOf: p.AsOf, Before: p.Before, After: p.After, Mapping: p.URLMappingVersion, Timezone: p.Timezone, Comparable: true, Warnings: []string{}, Sets: []report.OutcomeSet{}, Rows: []report.OutcomeRow{}}
	zone, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return nil, err
	}
	j := outcomeJoin{audit: a, origin: origin, zone: zone, routes: make(map[routeKey][]int),
		bytesLeft: maxOutcomeInputBytes, rowsLeft: maxOutcomeRows - len(p.Aggregates)}
	if cfg.SourceRevision == "" {
		j.warn("revision_unconfirmed")
	}
	if snap.State != "completed" || snap.CompletionReason != "exhausted" {
		j.warn("limited_after_crawl")
	}
	if p.AsOf == "" {
		j.warn("as_of_unspecified")
	}
	if p.Before.End >= p.After.Start {
		j.block("overlapping_or_reversed_windows")
	}
	if p.Before.End >= p.ReleaseDate || p.After.Start < p.ReleaseDate {
		j.block("release_outside_gap")
	}
	days := func(period seo.OutcomePeriod) int {
		start, _ := time.Parse(time.DateOnly, period.Start)
		end, _ := time.Parse(time.DateOnly, period.End)
		return int((end.Unix()-start.Unix())/86400) + 1
	}
	if days(p.Before) != days(p.After) {
		j.block("unequal_windows")
	}
	if days(p.Before)%7 != 0 {
		j.warn("weekday_mix_may_differ")
	}
	if p.After.Start == p.ReleaseDate {
		j.warn("release_day_included")
	}
	if j.runDate(snap.CreatedAt) < p.ReleaseDate {
		j.warn("after_crawl_predates_release")
	}
	var old report.RunSnapshot
	if p.BeforeRunID > 0 {
		r, err := db.GetRun(p.BeforeRunID)
		if err != nil {
			return nil, err
		}
		if r == nil || r.SiteID != snap.SiteID || r.CreatedAt > snap.CreatedAt || r.CreatedAt == snap.CreatedAt && r.ID >= snap.RunID {
			return nil, fmt.Errorf("before_run_id must be an earlier run at the same site")
		}
		old, err = LoadRunSnapshot(db, p.BeforeRunID, false)
		if err != nil {
			return nil, err
		}
		if old.NormalizationVersion != p.URLMappingVersion {
			return nil, fmt.Errorf("before run has a different URL mapping version")
		}
		var earlier seo.RuntimeConfig
		if old.ConfigJSON != "" && json.Unmarshal([]byte(old.ConfigJSON), &earlier) != nil {
			return nil, fmt.Errorf("invalid before run settings")
		}
		if prior, err := outcomeOrigin(earlier.SeedURL, old.BaseURL); err != nil || prior != origin {
			return nil, fmt.Errorf("before run must use the same origin")
		}
		if old.State != "completed" || old.CompletionReason != "exhausted" {
			j.warn("limited_before_crawl")
		}
		if j.runDate(old.CreatedAt) >= p.ReleaseDate {
			j.warn("before_crawl_on_or_after_release")
		}
	} else {
		j.warn("before_policy_unobserved")
	}
	before, after := outcomeEvidence(old), outcomeEvidence(snap)
	for _, pair := range p.Pairs {
		for _, arm := range []struct {
			name string
			urls seo.OutcomeRoute
		}{{"treatment", pair.Treatment}, {"control", pair.Control}} {
			b, err := j.bind(arm.urls.Before)
			if err != nil {
				return nil, fmt.Errorf("pair %s before: %w", pair.ID, err)
			}
			t, err := j.bind(arm.urls.After)
			if err != nil {
				return nil, fmt.Errorf("pair %s after: %w", pair.ID, err)
			}
			k := len(a.Routes)
			a.Routes = append(a.Routes, report.OutcomeRoute{Pair: pair.ID, Arm: arm.name, Before: before(b), After: after(t), Moved: b != t})
			for _, key := range []routeKey{{"before", b}, {"after", t}} {
				j.routes[key] = append(j.routes[key], k)
			}
		}
	}
	for key, idx := range j.routes {
		if _, ok := j.uniqueRoute(key); ok {
			continue
		}
		j.warn("ambiguous_route_mapping")
		for _, i := range idx {
			if key.period == "before" {
				a.Routes[i].Before.Ambiguous = true
			} else {
				a.Routes[i].After.Ambiguous = true
			}
		}
	}
	for _, s := range p.Series {
		if err := j.stored(db, snap.SiteID, snap.BaseDomain, s); err != nil {
			return nil, fmt.Errorf("series %s: %w", s.ID, err)
		}
	}
	if len(a.Rows)+len(p.Aggregates) > maxOutcomeRows {
		return nil, fmt.Errorf("outcome review exceeds %d observation rows", maxOutcomeRows)
	}
	for i := range p.Aggregates {
		if err := j.aggregate(&p.Aggregates[i]); err != nil {
			return nil, fmt.Errorf("aggregate %d: %w", i+1, err)
		}
	}
	if len(a.Rows) == 0 {
		j.warn("no_outcome_observations")
	}
	j.checkDuplicates()
	report.SummarizeOutcomes(a)
	if !slices.ContainsFunc(a.Estimates, func(e report.OutcomeEstimate) bool { return e.Matched > 0 }) {
		j.warn("no_comparable_outcome_pairs")
	}
	slices.Sort(a.Warnings)
	return a, nil
}

func (j *outcomeJoin) warn(reason string) {
	if !slices.Contains(j.audit.Warnings, reason) {
		j.audit.Warnings = append(j.audit.Warnings, reason)
	}
}
func (j *outcomeJoin) block(reason string) { j.warn(reason); j.audit.Comparable = false }

// A moved URL may change spelling, but it cannot simultaneously become
// another treatment or control. A swap would count one route in both arms.
func (j *outcomeJoin) uniqueRoute(key routeKey) (int, bool) {
	idx := j.routes[key]
	if len(idx) != 1 {
		return 0, false
	}
	if key.period == "before" {
		key.period = "after"
	} else {
		key.period = "before"
	}
	other := j.routes[key]
	return idx[0], len(other) == 0 || len(other) == 1 && other[0] == idx[0]
}

func (j *outcomeJoin) inspectionPair(before, after string) bool {
	if strings.Contains(before, "#") || strings.Contains(after, "#") {
		return false
	}
	left, err := normalize.Normalize(before)
	if err != nil {
		return false
	}
	right, err := normalize.Normalize(after)
	if err != nil {
		return false
	}
	x, xok := j.uniqueRoute(routeKey{"before", left})
	y, yok := j.uniqueRoute(routeKey{"after", right})
	return xok && yok && x == y
}
func (j *outcomeJoin) bind(page string) (string, error) {
	if strings.HasPrefix(page, "/") {
		page = j.origin + page
	}
	key, err := normalize.Normalize(page)
	if err != nil || !strings.HasPrefix(key, j.origin+"/") {
		return "", fmt.Errorf("expected a URL under the run origin")
	}
	return key, nil
}
func (j *outcomeJoin) runDate(at string) string {
	t, err := time.Parse(time.DateTime, at)
	if err != nil {
		t, err = time.Parse(time.RFC3339, at)
	}
	if err != nil {
		return ""
	}
	return t.In(j.zone).Format(time.DateOnly)
}

func outcomeEvidence(s report.RunSnapshot) func(string) report.RouteEvidence {
	statuses := map[string]report.AttemptFact{}
	directives := map[string]string{}
	permission := map[string]map[string]string{}
	for _, v := range s.Attempts {
		statuses[v.URL] = v
	}
	for _, v := range s.Indexing {
		directives[v.URL] = v.Index
	}
	if s.ProviderPolicy != nil {
		for _, v := range s.ProviderPolicy.Decisions {
			if permission[v.URL] == nil {
				permission[v.URL] = map[string]string{}
			}
			permission[v.URL][v.Product+"/"+v.Purpose] = v.State
		}
	}
	return func(key string) report.RouteEvidence {
		r := report.RouteEvidence{URL: key, RunID: s.RunID, ObservedAt: s.CreatedAt, Disposition: s.Dispositions[key], Index: directives[key], Permission: permission[key]}
		if r.Disposition == "" {
			r.Disposition = "unobserved"
		}
		if r.Index == "" {
			r.Index = "unknown"
		}
		if attempt, ok := statuses[key]; ok {
			r.HTTP, r.Final = attempt.StatusCode, attempt.FinalURL
		}
		if s.ProviderPolicy != nil {
			r.PolicyVersion = s.ProviderPolicy.RegistryVersion
		}
		return r
	}
}

func (j *outcomeJoin) window(period string) seo.OutcomePeriod {
	if period == "before" {
		return j.audit.Before
	}
	return j.audit.After
}

func (j *outcomeJoin) timeWarnings(at, until, completeness string, snapshot bool) []string {
	var problems []string
	when := j.runDate(at)
	// Compare reporting-zone dates. A total covers the inclusive final day
	// only once the next local date begins, even across a DST transition.
	// An indexed-copy snapshot is a point observation on its own date.
	if when == "" || when < until || !snapshot && when == until {
		problems = append(problems, "retrieval_before_period_end")
	}
	if j.audit.AsOf != "" && when > j.audit.AsOf {
		problems = append(problems, "retrieved_after_as_of")
	}
	if completeness != "complete" {
		problems = append(problems, "coverage_"+completeness)
	}
	return problems
}

func (j *outcomeJoin) add(row report.OutcomeRow) {
	key := routeKey{row.Period, row.Page}
	idx, unique := j.uniqueRoute(key)
	switch {
	case row.Page == "":
		row.State = "context_only"
		row.Reasons = append(row.Reasons, "no_page_grain")
	case len(j.routes[key]) == 0:
		row.State = "unmatched"
		row.Reasons = append(row.Reasons, "outside_declared_cohort")
	case !unique:
		row.State = "ambiguous"
		row.Reasons = append(row.Reasons, "multiple_route_matches")
	default:
		match := j.audit.Routes[idx]
		row.Pair, row.Arm = match.Pair, match.Arm
		row.State = "mapped"
		if len(row.Reasons) > 0 {
			row.State = "ineligible"
		}
	}
	j.audit.Rows = append(j.audit.Rows, row)
}

func unknownSource(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "unknown", "direct", "(direct)", "(none)", "(not set)", "unassigned", "not_set":
		return true
	}
	return false
}

func (j *outcomeJoin) aggregate(r *seo.OutcomeAggregate) error {
	key, err := j.bind(r.Page)
	if err != nil {
		return err
	}
	row := report.OutcomeRow{Period: r.Period, Series: "local/" + r.Kind, Stage: r.Kind, Scope: r.Scope, Source: r.Source, Grain: "page", Local: r, Page: key, Slice: r.Method}
	row.Reasons = j.timeWarnings(r.RetrievedAt, j.window(r.Period).End, r.Completeness, false)
	if unknownSource(r.Source) || unknownSource(r.Scope) {
		row.Reasons = append(row.Reasons, "unknown_source_or_scope")
	}
	if r.Kind == "delivery" && r.Verification != "verified" {
		row.Reasons = append(row.Reasons, "bot_unverified")
	}
	if r.Kind == "branding" {
		row.Slice = r.Brand + "/" + r.Method
		if r.Brand == "unknown" {
			row.Reasons = append(row.Reasons, "unclassified_brand")
		}
	}
	j.add(row)
	return nil
}

// Detect duplicate cells *after* URL normalization, including pairs of
// relative and absolute spellings. Never silently overwrite or add rows.
func (j *outcomeJoin) checkDuplicates() {
	seen := map[[7]string]int{}
	for i := range j.audit.Rows {
		r := &j.audit.Rows[i]
		if r.Page == "" {
			continue
		}
		k := [7]string{r.Period, r.Series, r.Page, r.Stage, r.Source, r.Scope, r.Slice}
		if prev, ok := seen[k]; ok {
			for _, n := range []int{prev, i} {
				other := &j.audit.Rows[n]
				if other.State != "ambiguous" {
					other.State = "ambiguous"
					other.Reasons = append(other.Reasons, "duplicate_normalized_cell")
				}
			}
		} else {
			seen[k] = i
		}
	}
}

func (j *outcomeJoin) stored(db *storage.DB, siteID int64, domain string, ref seo.OutcomeSeries) error {
	load := func(id int64) (seo.StoredObservations, error) {
		rec := seo.StoredObservations{ID: id, SiteID: siteID}
		data, err := db.OutcomeInput(siteID, id, min(j.bytesLeft, analytics.MaxExportBytes), min(j.rowsLeft, analytics.MaxObservationRows))
		if err != nil {
			return rec, err
		}
		// ParseObservations applies a default to new imports. A historical
		// receipt must carry its own explicit mapping version.
		var meta struct {
			Mapping string `json:"url_mapping_version"`
		}
		if json.Unmarshal(data, &meta) != nil || meta.Mapping != j.audit.Mapping {
			return rec, fmt.Errorf("incompatible URL mapping version")
		}
		rec.ObservationSet, err = analytics.ParseObservations(domain, data, nil)
		if err != nil {
			return rec, err
		}
		j.bytesLeft -= len(data)
		j.rowsLeft -= len(rec.Rows)
		if j.rowsLeft < 0 {
			return rec, fmt.Errorf("outcome review exceeds %d observation rows", maxOutcomeRows)
		}
		return rec, nil
	}
	b, err := load(ref.BeforeID)
	if err != nil {
		return err
	}
	a, err := load(ref.AfterID)
	if err != nil {
		return err
	}
	left, right := b.ObservationSeries, a.ObservationSeries
	// Inspection snapshots are URL-specific. Preserve both input URLs even
	// when the owner's mapping links an old URL to a new one.
	left.InspectionURL, right.InspectionURL = "", ""
	if !reflect.DeepEqual(left, right) || left.Timezone != j.audit.Timezone {
		return fmt.Errorf("incompatible period series, scope, property, timezone, filters or grain")
	}
	mismatchedInspection := a.Source == "inspection" && !j.inspectionPair(b.InspectionURL, a.InspectionURL)
	if mismatchedInspection {
		j.warn("inspection_route_mismatch")
	}
	for _, side := range []struct {
		name string
		rec  seo.StoredObservations
	}{{"before", b}, {"after", a}} {
		r := side.rec
		w := j.window(side.name)
		notes := j.timeWarnings(r.RetrievedAt, r.PeriodEnd, r.Completeness, r.Source == "inspection")
		if r.Source == "inspection" {
			if mismatchedInspection {
				notes = append(notes, "inspection_route_mismatch")
			}
			if r.PeriodStart < w.Start || r.PeriodEnd > w.End {
				notes = append(notes, "inspection_outside_window")
			}
		} else if r.PeriodStart != w.Start || r.PeriodEnd != w.End {
			notes = append(notes, "period_mismatch")
		}
		j.audit.Sets = append(j.audit.Sets, report.OutcomeSet{ID: r.ID, Label: ref.ID, Period: side.name, Revision: r.Revision, RetrievedAt: r.RetrievedAt, Completeness: r.Completeness, Window: r.ObservationWindow, Records: len(r.Rows), Warnings: notes})
		for i := range r.Rows {
			p := &r.Rows[i]
			row := report.OutcomeRow{Period: side.name, Series: ref.ID, Stage: map[string]string{"gsc": "search", "inspection": "indexed_copy", "bing": "citations", "web": "visits"}[r.Source], Source: r.Source, Scope: r.Scope, Slice: p.SessionSource, Grain: r.Grain, Provider: p, StoredID: r.ID, Reasons: slices.Clone(notes)}
			if strings.Contains(p.Page, "#") {
				// Normalization would drop the fragment and assign a section
				// measurement to the whole document. Keep the original row.
				row.Page = p.Page
				row.Reasons = append(row.Reasons, "fragment_page")
			} else if p.Page != "" {
				page, err := normalize.Normalize(p.Page)
				if err != nil {
					return fmt.Errorf("invalid stored URL")
				}
				row.Page = page
			}
			if r.Grain == "page_source" && unknownSource(p.SessionSource) {
				row.Reasons = append(row.Reasons, "unknown_referrer")
			}
			if p.Inspection != nil {
				date := j.runDate(p.Inspection.LastCrawlTime)
				switch {
				case date == "":
					row.Reasons = append(row.Reasons, "index_crawl_time_unknown")
				case date > r.PeriodEnd:
					row.Reasons = append(row.Reasons, "index_time_after_snapshot")
				case side.name == "after" && date < j.audit.ReleaseDate:
					row.Reasons = append(row.Reasons, "indexed_copy_predates_release")
				}
			}
			j.add(row)
		}
	}
	return nil
}
