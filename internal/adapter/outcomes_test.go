package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type outcomeFixture struct {
	db                 *storage.DB
	snap               report.RunSnapshot
	plan               seo.OutcomePlan
	foreignID, laterID int64
}

func outcomeInput(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "review", "outcome-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func makeOutcomeFixture(t *testing.T) outcomeFixture {
	t.Helper()
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	project, err := db.CreateProject("trial", "Trial", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.org/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := db.CreateSite(project.ID, "https://other.example/", "other.example", "")
	if err != nil {
		t.Fatal(err)
	}
	create := func(site *storage.Site, revision, when string) int64 {
		cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: site.BaseURL, SourceRevision: revision, NormalizationVersion: normalize.Version})
		if err != nil {
			t.Fatal(err)
		}
		r, err := db.CreateRun(site.ID, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Conn().Exec("UPDATE runs SET created_at=?,state='completed' WHERE id=?", when+" 12:00:00", r.ID); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveCoverage(r.ID, seo.CrawlCoverage{NormalizationVersion: normalize.Version, CompletionReason: "exhausted"}); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	before := create(site, "guide-v1", "2026-10-12")
	after := create(site, "guide-v2", "2026-11-16")
	other := create(foreign, "guide-v1", "2026-10-12")
	later := create(site, "guide-v3", "2026-11-25")
	snap, err := LoadRunSnapshot(db, after, false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := analytics.ParseOutcomePlan(outcomeInput(t, "local"))
	if err != nil {
		t.Fatal(err)
	}
	p.RunID, p.BeforeRunID = after, before
	return outcomeFixture{db, snap, p, other, later}
}

func auditPlan(t *testing.T, f outcomeFixture, p seo.OutcomePlan) (*report.OutcomeAudit, error) {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return AuditOutcomes(f.db, f.snap, raw)
}

func addOutcomeSeries(t *testing.T, f *outcomeFixture, label string, mutate func(*seo.ObservationSet, bool)) {
	t.Helper()
	ids := [2]int64{}
	for i, period := range []string{"before", "after"} {
		set, err := analytics.ParseObservations("example.org", outcomeInput(t, "search-"+period), nil)
		if err != nil {
			t.Fatal(err)
		}
		if mutate != nil {
			mutate(&set, i == 1)
		}
		receipt, err := f.db.SaveObservations(f.snap.SiteID, set)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = receipt.ID
	}
	f.plan.Series = append(f.plan.Series, seo.OutcomeSeries{ID: label, BeforeID: ids[0], AfterID: ids[1]})
}

func TestOutcomeJoinMovedMatchedAndUnobserved(t *testing.T) {
	f := makeOutcomeFixture(t)
	addOutcomeSeries(t, &f, "web-search", nil)
	a, err := auditPlan(t, f, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Comparable || len(a.Routes) != 2 || !a.Routes[0].Moved || a.Routes[0].Before.URL != "https://example.org/calculator/" || a.Routes[0].After.URL != "https://example.org/pricing/" || a.Routes[0].Before.RunID != f.plan.BeforeRunID || a.Routes[1].Moved {
		t.Fatalf("wrong cohort %+v", a.Routes)
	}
	if len(a.Rows) != 14 || a.Counts["unmatched"] != 1 || len(a.Sets) != 2 || a.Sets[0].ID != f.plan.Series[0].BeforeID {
		t.Fatalf("missing input evidence %v %+v", a.Counts, a.Sets)
	}
	for _, want := range []string{"unknown_source_or_scope", "bot_unverified", "coverage_suppressed", "outside_declared_cohort"} {
		if !slices.ContainsFunc(a.Rows, func(r report.OutcomeRow) bool { return slices.Contains(r.Reasons, want) && r.State != "mapped" }) {
			t.Errorf("missing review reason %s", want)
		}
	}
	for name, value := range map[string]float64{"qualified_share": 15, "click_through_rate": 4} {
		if !slices.ContainsFunc(a.Estimates, func(e report.OutcomeEstimate) bool {
			return e.Metric == name && e.Matched == 1 && e.Delta != nil && *e.Delta == value && e.Interval == nil
		}) {
			t.Errorf("missing matched estimate %s %+v", name, a.Estimates)
		}
	}
	again, err := auditPlan(t, f, f.plan)
	if err != nil || !reflect.DeepEqual(a, again) {
		t.Fatal("unstable replay")
	}
	f.plan.Aggregates, f.plan.Series = nil, nil
	f.plan.BeforeRunID = 0
	empty, err := auditPlan(t, f, f.plan)
	if err != nil || len(empty.Rows)+len(empty.Estimates) != 0 || !slices.Contains(empty.Warnings, "no_outcome_observations") || !slices.Contains(empty.Warnings, "before_policy_unobserved") {
		t.Fatalf("invented observations %+v %v", empty, err)
	}
}

func TestOutcomeJoinRejectsMismatchedRunOrFilters(t *testing.T) {
	f := makeOutcomeFixture(t)
	for _, id := range []int64{f.foreignID, f.laterID, 54} {
		p := f.plan
		p.BeforeRunID = id
		if _, err := auditPlan(t, f, p); err == nil || !strings.Contains(err.Error(), "earlier run") {
			t.Fatalf("invalid before run accepted %d: %v", id, err)
		}
	}
	p := f.plan
	p.Revision = "other-release"
	if _, err := auditPlan(t, f, p); err == nil {
		t.Fatal("revision mismatch accepted")
	}
	p = f.plan
	p.Pairs = slices.Clone(p.Pairs)
	p.Pairs[0].Control.After = "https://outside.example/guide/"
	if _, err := auditPlan(t, f, p); err == nil {
		t.Fatal("cross-origin URL accepted")
	}
	addOutcomeSeries(t, &f, "device", func(s *seo.ObservationSet, after bool) {
		if after {
			s.Filters = map[string]string{"device": "MOBILE"}
		}
	})
	if _, err := auditPlan(t, f, f.plan); err == nil || !strings.Contains(err.Error(), "filters") {
		t.Fatalf("incompatible device filters pooled: %v", err)
	}
}

func TestOutcomeJoinInspectionLagSuppressionAndUnknownSource(t *testing.T) {
	f := makeOutcomeFixture(t)
	f.plan.Aggregates = nil
	treatment := func(after bool) string {
		if after {
			return "https://example.org/pricing/"
		}
		return "https://example.org/calculator/"
	}
	addOutcomeSeries(t, &f, "inspection", func(s *seo.ObservationSet, after bool) {
		s.Source, s.Scope, s.Type, s.Aggregation = "inspection", "indexed", "index", ""
		s.PeriodStart = s.PeriodEnd
		s.InspectionURL = treatment(after)
		s.Rows = []seo.Observation{{ObservationKey: seo.ObservationKey{Page: s.InspectionURL}, Inspection: &seo.IndexObservation{Verdict: "PASS", LastCrawlTime: "2026-10-15T20:00:00Z"}}}
	})
	addOutcomeSeries(t, &f, "visits", func(s *seo.ObservationSet, after bool) {
		s.Source, s.Scope, s.Type, s.Aggregation, s.Grain = "web", "visits", "aggregate", "", "page_source"
		s.Rows = []seo.Observation{{ObservationKey: seo.ObservationKey{Page: treatment(after), SessionSource: "(direct)"}, ObservationMetrics: seo.ObservationMetrics{Sessions: new(int64(8))}}}
	})
	addOutcomeSeries(t, &f, "search", func(s *seo.ObservationSet, after bool) {
		if after {
			s.Completeness = "suppressed"
			for i := range s.Rows {
				if s.Rows[i].Page == treatment(after) {
					s.Rows[i].Clicks = nil
					s.Rows[i].CTR = nil
				}
			}
		}
	})
	a, err := auditPlan(t, f, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Rows) != 9 || len(a.Sets) != 6 {
		t.Fatalf("missing rows %d", len(a.Rows))
	}
	for _, want := range []string{"indexed_copy_predates_release", "unknown_referrer", "coverage_suppressed"} {
		if !slices.ContainsFunc(a.Rows, func(r report.OutcomeRow) bool {
			return r.Period == "after" && r.State == "ineligible" && slices.Contains(r.Reasons, want)
		}) {
			t.Errorf("lost %s", want)
		}
	}
	if !slices.ContainsFunc(a.Rows, func(r report.OutcomeRow) bool {
		return r.Period == "after" && r.Series == "search" && r.Arm == "treatment" && r.Provider.Clicks == nil
	}) {
		t.Fatal("suppression became zero")
	}
	for _, e := range a.Estimates {
		if e.Delta != nil || e.Stage == "indexed_copy" {
			t.Fatalf("fabricated change %+v", e)
		}
	}
}

func TestOutcomeJoinAmbiguityAndIncompatibleWindows(t *testing.T) {
	f := makeOutcomeFixture(t)
	dup := f.plan.Aggregates[0]
	dup.Page = "https://EXAMPLE.org:443/calculator/"
	f.plan.Aggregates = append(f.plan.Aggregates, dup)
	a, err := auditPlan(t, f, f.plan)
	if err != nil || a.Counts["ambiguous"] != 2 || !slices.Contains(a.Rows[0].Reasons, "duplicate_normalized_cell") {
		t.Fatalf("duplicate cells %+v %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Delta != nil {
			t.Fatal("duplicate cell affected estimate")
		}
	}
	f.plan.Aggregates = f.plan.Aggregates[:4]
	alias := f.plan.Pairs[0]
	alias.ID = "second"
	f.plan.Pairs = append(f.plan.Pairs, alias)
	a, err = auditPlan(t, f, f.plan)
	if err != nil || !slices.Contains(a.Warnings, "ambiguous_route_mapping") || a.Counts["ambiguous"] != 4 || !a.Routes[0].After.Ambiguous {
		t.Fatalf("ambiguous maps %+v %v", a, err)
	}
	f.plan.Pairs = f.plan.Pairs[:1]
	addOutcomeSeries(t, &f, "short", func(s *seo.ObservationSet, after bool) {
		if after {
			s.PeriodStart = "2026-11-10"
		}
	})
	a, err = auditPlan(t, f, f.plan)
	if err != nil || !slices.Contains(a.Sets[1].Warnings, "period_mismatch") {
		t.Fatalf("mismatched window %+v %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Series == "short" && e.Delta != nil {
			t.Fatal("short provider period was used")
		}
	}
	f.plan.Before.End = f.plan.After.Start
	a, err = auditPlan(t, f, f.plan)
	if err != nil || a.Comparable || !slices.Contains(a.Warnings, "overlapping_or_reversed_windows") || !slices.Contains(a.Warnings, "unequal_windows") {
		t.Fatalf("overlap %+v, %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Delta != nil {
			t.Fatal("overlap produced a change")
		}
	}
}

func TestOutcomeJoinRejectsCrossPeriodContamination(t *testing.T) {
	f := makeOutcomeFixture(t)
	f.plan.Aggregates = f.plan.Aggregates[:4]
	// Each URL appears only once per period. Their assignments have swapped.
	swapped := f.plan
	swapped.Pairs = slices.Clone(f.plan.Pairs)
	swapped.Aggregates = slices.Clone(f.plan.Aggregates)
	swapped.Pairs[0].Treatment.After = "https://EXAMPLE.org:443/product/"
	swapped.Pairs[0].Control.After = "/calculator/"
	swapped.Aggregates[1].Page = "/product/"
	swapped.Aggregates[3].Page = "/calculator/"
	a, err := auditPlan(t, f, swapped)
	if err != nil || a.Counts["ambiguous"] != 4 || !slices.Contains(a.Warnings, "ambiguous_route_mapping") {
		t.Fatalf("swapped assignments %+v %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Matched != 0 || e.Delta != nil {
			t.Fatal("swap created an apparent effect")
		}
	}
	// A page previously assigned to another pair cannot reappear in this
	// pair as a new landing URL, even when it stays in the same arm.
	cross := f.plan
	cross.Pairs = append(cross.Pairs, seo.OutcomePair{
		ID:        "other",
		Treatment: seo.OutcomeRoute{Before: "/pricing/", After: "/new/"},
		Control:   seo.OutcomeRoute{Before: "/unchanged/", After: "/unchanged/"},
	})
	a, err = auditPlan(t, f, cross)
	if err != nil || a.Counts["ambiguous"] != 1 || !a.Routes[0].After.Ambiguous || !a.Routes[2].Before.Ambiguous || a.Routes[1].After.Ambiguous {
		t.Fatalf("cross-pair assignment %+v %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Delta != nil {
			t.Fatal("contamination entered the estimate")
		}
	}
}

func TestOutcomeJoinRequiresSamePriorOrigin(t *testing.T) {
	f := makeOutcomeFixture(t)
	cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: "http://example.org/", SourceRevision: "guide-v1", NormalizationVersion: normalize.Version})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Conn().Exec("UPDATE runs SET config_json=? WHERE id=?", cfg, f.plan.BeforeRunID); err != nil {
		t.Fatal(err)
	}
	if _, err := auditPlan(t, f, f.plan); err == nil || !strings.Contains(err.Error(), "same origin") {
		t.Fatalf("mismatched scheme: %v", err)
	}
}

func TestOutcomeJoinKeepsFragmentsOutOfPageEffects(t *testing.T) {
	f := makeOutcomeFixture(t)
	f.plan.Aggregates = nil
	addOutcomeSeries(t, &f, "web", func(s *seo.ObservationSet, after bool) {
		if after {
			for i := range s.Rows {
				if strings.HasSuffix(s.Rows[i].Page, "/pricing/") {
					s.Rows[i].Page += "#enterprise"
				}
			}
		}
	})
	a, err := auditPlan(t, f, f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(a.Rows, func(r report.OutcomeRow) bool {
		return r.State == "unmatched" && r.Pair == "" && strings.HasSuffix(r.Provider.Page, "#enterprise") && slices.Contains(r.Reasons, "fragment_page")
	}) {
		t.Fatalf("fragment dropped %+v", a.Rows)
	}
	for _, e := range a.Estimates {
		if e.Delta != nil {
			t.Fatal("fragment counted as page total")
		}
	}
}

func TestOutcomeJoinInspectionCompatibility(t *testing.T) {
	for _, afterPage := range []string{"/pricing/", "/product/", "/other/"} {
		t.Run(afterPage, func(t *testing.T) {
			f := makeOutcomeFixture(t)
			f.plan.Aggregates = nil
			addOutcomeSeries(t, &f, "inspection", func(s *seo.ObservationSet, after bool) {
				s.Source, s.Scope, s.Type, s.Aggregation = "inspection", "indexed", "index", ""
				s.PeriodStart = s.PeriodEnd
				s.InspectionURL = "https://example.org/calculator/"
				if after {
					s.InspectionURL = "https://example.org" + afterPage
				}
				s.RetrievedAt = s.PeriodEnd + "T16:00:00Z"
				s.Rows = []seo.Observation{{ObservationKey: seo.ObservationKey{Page: s.InspectionURL}, Inspection: &seo.IndexObservation{Verdict: "PASS", LastCrawlTime: s.PeriodStart + "T12:00:00Z"}}}
			})
			a, err := auditPlan(t, f, f.plan)
			if err != nil {
				t.Fatal(err)
			}
			valid := afterPage == "/pricing/"
			if len(a.Rows) != 2 || slices.Contains(a.Warnings, "inspection_route_mismatch") == valid {
				t.Fatalf("bad pairing %+v", a)
			}
			for _, row := range a.Rows {
				if (row.State == "mapped") != valid || slices.Contains(row.Reasons, "inspection_route_mismatch") == valid || slices.Contains(row.Reasons, "retrieval_before_period_end") {
					t.Fatalf("inspection state %+v", row)
				}
			}
		})
	}
}

func TestOutcomeJoinInclusiveLocalMidnight(t *testing.T) {
	zone, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	j := outcomeJoin{zone: zone, audit: &report.OutcomeAudit{}}
	for _, tc := range []struct{ date, early, midnight string }{
		{"2026-03-08", "2026-03-09T06:59:59Z", "2026-03-09T07:00:00Z"},
		{"2026-11-01", "2026-11-02T07:59:59Z", "2026-11-02T08:00:00Z"},
	} {
		if !slices.Contains(j.timeWarnings(tc.early, tc.date, "complete", false), "retrieval_before_period_end") ||
			len(j.timeWarnings(tc.midnight, tc.date, "complete", false)) != 0 ||
			len(j.timeWarnings(tc.early, tc.date, "complete", true)) != 0 {
			t.Fatalf("DST boundary changed for %s", tc.date)
		}
	}
	f := makeOutcomeFixture(t)
	f.plan.Aggregates = f.plan.Aggregates[:4]
	f.plan.Aggregates[1].RetrievedAt = "2026-11-27T07:59:59Z"
	addOutcomeSeries(t, &f, "web", func(s *seo.ObservationSet, after bool) {
		if after {
			s.RetrievedAt = "2026-11-26T12:00:00-08:00"
		}
	})
	a, err := auditPlan(t, f, f.plan)
	if err != nil || !slices.Contains(a.Sets[1].Warnings, "retrieval_before_period_end") {
		t.Fatalf("early provider totals %+v %v", a, err)
	}
	for _, e := range a.Estimates {
		if e.Delta != nil {
			t.Fatal("partial last day used by estimator")
		}
	}
}

func TestOutcomeJoinBoundsCumulativeProviderInput(t *testing.T) {
	f := makeOutcomeFixture(t)
	addOutcomeSeries(t, &f, "all", nil)
	addOutcomeSeries(t, &f, "canada", func(s *seo.ObservationSet, after bool) { s.Filters = map[string]string{"country": "can"} })
	var bytes, rows int
	if err := f.db.Conn().QueryRow(`SELECT sum(length(CAST(payload_json AS BLOB))),sum(json_array_length(payload_json,'$.rows')) FROM observation_sets`).Scan(&bytes, &rows); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(f.plan.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	for _, limit := range []struct {
		bytes, rows int
		pass        bool
	}{{bytes, rows, true}, {bytes - 1, rows, false}, {bytes, rows - 1, false}} {
		j := outcomeJoin{zone: zone, audit: &report.OutcomeAudit{Timezone: f.plan.Timezone, Mapping: normalize.Version, Before: f.plan.Before, After: f.plan.After}, bytesLeft: limit.bytes, rowsLeft: limit.rows}
		if err := j.stored(f.db, f.snap.SiteID, "example.org", f.plan.Series[0]); err != nil {
			t.Fatal(err)
		}
		err := j.stored(f.db, f.snap.SiteID, "example.org", f.plan.Series[1])
		if limit.pass {
			if err != nil || j.bytesLeft != 0 || j.rowsLeft != 0 || len(j.audit.Rows) != rows {
				t.Fatalf("exact bound: %+v %v", j, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "budget") || len(j.audit.Rows) != rows/2 {
			t.Fatalf("partial or unbounded series %+v %v", j, err)
		}
	}
	if raw, err := f.db.OutcomeInput(f.snap.SiteID, f.plan.Series[0].BeforeID, 8, rows); err == nil || len(raw) != 0 {
		t.Fatal("oversized raw payload reached caller")
	}
}
