package report

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestExperienceSeparatesFieldLabAndManual(t *testing.T) {
	const page = "https://example.test/guide"
	m := func(l, t, c float64) seo.LabMetrics { return seo.LabMetrics{LCP: &l, TBT: &t, CLS: &c} }
	e := seo.ExperienceEvidence{
		Field: []seo.FieldObservation{
			{URL: page, FormFactor: "mobile", Scope: "url", LCP: new(2600.0), INP: new(201.0), CLS: new(0.0)},
			{URL: page, FormFactor: "desktop", Scope: "url"},
			{URL: "https://example.test", FormFactor: "desktop", Scope: "origin", FallbackFor: page, LCP: new(2500.0), INP: new(200.0), CLS: new(.1)},
		},
		Lab: []seo.LabObservation{
			{URL: page, Template: "offer", Budgets: m(2500, 200, .1), Runs: []seo.LabMetrics{m(9999, 50, 0), m(900, 80, 0), m(1000, 0, .1)}},
			{URL: page, Template: "offer", Budgets: m(2500, 200, .1), Runs: []seo.LabMetrics{m(500, 10, 0), m(900, 20, .15), m(1000, 50, .45), m(100, 90, .25)}, Diagnostics: []string{"layout_shift", "images", "scripts", "blocking_resources"}},
		},
		Manual: []seo.ManualCheck{{URL: page, State: "modal-open", Check: "focus", Result: "fail"}},
	}
	s := SummarizeExperience([]seo.ExperienceEvidence{e})
	if s.Field[0].Result != "above_target" || s.Field[1].Result != "unknown" || s.Field[2].Result != "good" || s.Manual[0].Result != "fail" || len(s.Checklist) != 5 {
		t.Fatalf("different evidence streams collapsed: %+v", s)
	}
	if *s.Lab[0].Median.LCP != 1000 || *s.Lab[0].Median.TBT != 50 || s.Lab[0].Result != "within_budget" || s.Lab[1].Result != "above_budget" || *s.Lab[1].Median.CLS != .2 {
		t.Fatalf("lab medians %+v", s.Lab)
	}
	for _, text := range []string{ExperienceMarkdown(s), string(ExperienceHTML(s))} {
		for _, word := range []string{"fallback for", "above_target", "unknown", "within_budget", "layout_shift", "screen_reader", "fail", "WCAG 2.2"} {
			if !strings.Contains(text, word) {
				t.Errorf("report missing %s", word)
			}
		}
	}
	if SummarizeExperience(nil) != nil || ExperienceMarkdown(nil) != "" || ExperienceHTML(nil) != "" {
		t.Error("missing evidence must stay missing")
	}
}

func TestAxeRepeatedComponentsKeepStateAndReview(t *testing.T) {
	f := seo.AxeFinding{Rule: "label", Component: "123456789012345678901234", Result: "violation", Criteria: []string{"4.1.2"}, Nodes: 1}
	review := f
	review.Result = "needs_review"
	s := SummarizeExperience([]seo.ExperienceEvidence{{Axe: []seo.AxeScan{
		{URL: "https://example.test/a", Version: "4.14.1", State: "initial", Findings: []seo.AxeFinding{f, review}},
		{URL: "https://example.test/b", Version: "4.14.1", State: "modal-open", Findings: []seo.AxeFinding{f}},
	}}})
	if len(s.Components) != 2 || s.Components[0].Nodes != 2 || !reflect.DeepEqual(s.Components[0].ScanIndexes, []int{0, 1}) || s.Components[1].Result != "needs_review" || s.Scans[0].NeedsReview != 1 {
		t.Fatalf("component dedup %+v", s)
	}
	s.Scans[0].URL = "<script>alert(0)</script>"
	if strings.Contains(string(ExperienceHTML(s)), "<script>") {
		t.Fatal("unescaped accessibility evidence")
	}
	view := Build(RunSnapshot{Experience: s}, BuildOptions{})
	j, err := json.Marshal(view)
	if err != nil || !strings.Contains(string(j), "axe_components") {
		t.Fatal("report lost component findings")
	}
}
