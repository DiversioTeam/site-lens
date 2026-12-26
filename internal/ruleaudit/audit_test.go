package ruleaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "ruleaudit", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestQuarterSample(t *testing.T) {
	raw := fixture(t, "quarter")
	a, err := Evaluate(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Evaluate(raw)
	if err != nil || !reflect.DeepEqual(a, again) || Markdown(a) != Markdown(again) {
		t.Fatal("unstable review")
	}
	if a.Catalog.Active != 60 || a.Catalog.BaselineCount != 42 || len(a.Catalog.Retired) != 0 || !slices.Equal(a.Catalog.Added, []string{"canonical_conflict", "canonical_cycle", "canonical_target_broken", "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", "invalid_hreflang", "meta_refresh_loop", "meta_refresh_redirect", "multiple_titles", "nosnippet", "page_alias", "placeholder_only_field", "script_only_content", "search_crawler_blocked", "unlabelled_form_field", "unnamed_button", "x_robots_noindex"}) {
		t.Fatalf("catalog changed %+v", a.Catalog)
	}
	if len(a.Unmeasured) != 57 || len(a.Rules) != 3 || !slices.Contains(a.Warnings, "synthetic_example_only") || !slices.Contains(a.Warnings, "review_provider_changes") || slices.Contains(a.Warnings, "partial_quarter") {
		t.Fatalf("coverage %+v", a)
	}
	if len(a.ProviderChecks) != 1 || a.ProviderChecks[0].Token != "GPTBot" || !strings.HasPrefix(a.ProviderChecks[0].Reference, "https://") {
		t.Fatal("provider identity missing")
	}
	r := a.Rules[2]
	if r.Code != "missing_title" || r.Judged != 200 || r.Flagged != 100 || r.ActualPositives != 103 || *r.Recall != 99.0/103 || *r.MissRate != 4.0/103 || *r.Precision != .99 || *r.AdoptionRate != .625 || *r.MedianMinutes != 3 || *r.P90Minutes != 10 || !slices.Equal(r.Fixes.Minutes, []int{4, 10, 0, 2}) {
		t.Fatalf("wrong denominators %+v", r)
	}
	for _, reason := range []string{"review_remaining_misses", "resolve_unjudged_cases", "check_unresolved_fix_times"} {
		if !slices.Contains(r.Advice, reason) {
			t.Errorf("missing warning %s", reason)
		}
	}
	if r := a.Rules[1]; r.Code != "canonical_conflict" || r.Precision != nil || r.Recall == nil || *r.Recall != 0 || r.MedianMinutes != nil || r.AdoptionRate != nil {
		t.Fatalf("unknowns became measured %+v", r)
	}
	if r := a.Rules[0]; r.AdoptionRate != nil || r.P90Minutes != nil || !slices.Contains(r.Advice, "review_false_positives") || !slices.Contains(r.Advice, "confirm_owner_intent_and_provider_policy") {
		t.Fatalf("policy evidence %+v", r)
	}
	for _, s := range []string{"99/100", "99/103", "4/103", "62.50% (5/8)", "median 3.0 min", "Synthetic fixture", "GPTBot", "retired 0"} {
		if !strings.Contains(Markdown(a), s) {
			t.Errorf("missing %q", s)
		}
	}
}

func TestEmptyQuarterAndZeroDenominator(t *testing.T) {
	a, err := Evaluate(fixture(t, "unmeasured"))
	if err != nil || len(a.Rules) != 0 || len(a.Unmeasured) != a.Catalog.Active || !slices.Contains(a.Warnings, "partial_quarter") || !slices.Contains(a.Warnings, "incomplete_provider_review") {
		t.Fatalf("missing measurement handling %+v %v", a, err)
	}
	zero := new(int64(0))
	r, err := evaluateSample(Sample{Code: "missing_title", Evidence: "labels", TP: zero, FP: zero, TN: new(int64(30)), FN: zero, Unjudged: zero})
	if err != nil || r.Recall != nil || r.Precision != nil || r.MissRate != nil {
		t.Fatalf("fabricated rate %+v %v", r, err)
	}
}

func TestReviewRejectsInconsistentInputs(t *testing.T) {
	raw := string(fixture(t, "quarter"))
	for _, pair := range [][2]string{
		{`"version": 1`, `"version": 1, "Version": 2`}, {`"version": 1`, `"version": 1, "extra": 1`},
		{"2026-Q4", "2026-Q3"}, {"2026-12-31", "2026-11-31"}, {"synthetic", "live"}, {"extraction-issues-v26", "extraction-issues-v11"},
		{"missing_title", "unknown_code"}, {"missing_title", "canonical_conflict"}, {`"tp": 99,`, ""}, {`"tp": 99`, `"tp": 1,"tp": 2`},
		{`"tn": 96`, `"tn": null`}, {`"fp": 1`, `"fp": -1`}, {`"fn": 4`, `"fn": 1000000001`},
		{`"misses_reviewed": 2`, `"misses_reviewed": 5`}, {`"templates": 3`, `"templates": 222`},
		{`"eligible": 6`, `"eligible": 2`}, {`"applied": 5`, `"applied": 9`}, {"[4, 10, 0, 2]", "[-2]"},
		{"2026-12-11.1", "bad-registry"}, {"2026-12-11\"", "2026-09-30\""}, {"training\"", "search\""}, {"GPTBot", "Bot"},
		{"fixture-provider-review", "https://example.org/raw"}, {"uncertain", "invented"},
	} {
		bad := strings.Replace(raw, pair[0], pair[1], 1)
		if bad == raw {
			t.Fatalf("fixture changed %q", pair[0])
		}
		if _, err := Evaluate([]byte(bad)); err == nil {
			t.Errorf("accepted replacement %+v", pair)
		}
	}
	for _, bad := range []string{raw + "{}", "null", strings.Repeat(" ", 1<<20+1), strings.Replace(raw, "[4, 10, 0, 2]", "["+strings.Repeat("0,", 10000)+"0]", 1)} {
		if _, err := Evaluate([]byte(bad)); err == nil {
			t.Error("accepted oversized or trailing input")
		}
	}
}

func TestReviewDoesNotAutoPromote(t *testing.T) {
	var p plan
	if err := json.Unmarshal(fixture(t, "quarter"), &p); err != nil {
		t.Fatal(err)
	}
	p.EvidenceType = "reviewed"
	p.AsOf, p.Quarter = "2027-03-31", "2027-Q1"
	p.Providers = nil
	p.Rules = p.Rules[:1]
	r := &p.Rules[0]
	r.TP, r.FP, r.FN, r.Unjudged, r.MissesReviewed = new(int64(98)), new(int64(2)), new(int64(0)), new(int64(0)), new(int64(0))
	r.Fixes = &Times{Eligible: new(int64(3)), Minutes: []int{1, 0, 5}}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Evaluate(raw)
	if err != nil || !slices.Equal(a.Rules[0].Advice, []string{"independent_review_required"}) || !slices.Contains(a.Warnings, "registry_review_due") || *a.Rules[0].MedianMinutes != 1 {
		t.Fatalf("unexpected action %+v %v", a, err)
	}
	p.Providers = []ProviderCheck{{Product: "chatgpt", Purpose: "search", Token: "OAI-SearchBot", State: "changed", CheckedOn: "2027-01-17", Note: "` <script> |", Evidence: "sample"}}
	raw, err = json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	a, err = Evaluate(raw)
	if err != nil || strings.Contains(Markdown(a), "<script>") || !strings.Contains(Markdown(a), "&#124;") {
		t.Fatalf("unsafe note %v", err)
	}
}

func TestRetirementRegistry(t *testing.T) {
	defs := extract.IssueRuleDefinitions()
	removed := defs[0].Code
	active := slices.Clone(defs[1:])
	valid := Retirement{Code: removed, RetiredIn: extract.DefaultIssueRuleVersion, Replacement: active[0].Code, Reason: "Fixture rationale", Migration: "Keep historical records and rerun both fixtures."}
	if _, err := ruleCatalog(active, []Retirement{valid}); err != nil {
		t.Fatal(err)
	}
	none := valid
	none.Replacement = ""
	if _, err := ruleCatalog(active, []Retirement{none}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Retirement){
		func(r *Retirement) { r.Code = "invented" }, func(r *Retirement) { r.Replacement = removed },
		func(r *Retirement) { r.Replacement = "unknown" }, func(r *Retirement) { r.RetiredIn = "extraction-issues-v99" },
		func(r *Retirement) { r.RetiredIn = "extraction-issues-v11" }, func(r *Retirement) { r.Migration = "" }, func(r *Retirement) { r.Reason = "" }} {
		bad := valid
		change(&bad)
		if _, err := ruleCatalog(active, []Retirement{bad}); err == nil {
			t.Errorf("invalid alias or retirement %+v", bad)
		}
	}
	if _, err := ruleCatalog(active, nil); err == nil {
		t.Error("undocumented retirement")
	}
	if _, err := ruleCatalog(defs, []Retirement{valid}); err == nil {
		t.Error("retired active rule")
	}
	if _, err := ruleCatalog(active, []Retirement{valid, valid}); err == nil {
		t.Error("duplicate retirement")
	}
	if _, err := ruleCatalog(append(defs, seo.IssueRuleDefinition{Code: "unregistered"}), nil); err == nil {
		t.Error("unregistered addition")
	}
}
