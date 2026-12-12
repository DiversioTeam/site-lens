package report

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func outcomeTrialFixture(n int) *OutcomeAudit {
	a := &OutcomeAudit{Version: 1, RunID: 42, Comparable: true, Revision: "sample", AsOf: "2026-11-12"}
	for i := range n {
		id := fmt.Sprintf("p-%03d", i)
		for _, arm := range []string{"treatment", "control"} {
			a.Routes = append(a.Routes, OutcomeRoute{Pair: id, Arm: arm})
			for _, period := range []string{"before", "after"} {
				count := int64(10)
				if period == "after" {
					count += 2
					if arm == "treatment" {
						count += int64(i)
					}
				}
				a.Rows = append(a.Rows, OutcomeRow{Period: period, Pair: id, Arm: arm, State: "mapped", Series: "s", Scope: "overall", Source: "gsc", Stage: "search", Grain: "page",
					Provider: &seo.Observation{ObservationMetrics: seo.ObservationMetrics{Impressions: new(int64(100)), Clicks: &count}}})
			}
		}
	}
	return a
}
func outcomeEstimate(t *testing.T, a *OutcomeAudit, name string) OutcomeEstimate {
	t.Helper()
	for _, e := range a.Estimates {
		if e.Metric == name {
			return e
		}
	}
	t.Fatalf("missing %s", name)
	return OutcomeEstimate{}
}

func TestOutcomeEstimatesPairedIntersectionAndIntervals(t *testing.T) {
	a := outcomeTrialFixture(6)
	// The sixth control is suppressed. A missing control cannot turn into a
	// zero or change the population of the five remaining complete pairs.
	a.Rows[23].State = "ineligible"
	SummarizeOutcomes(a)
	e := outcomeEstimate(t, a, "click_through_rate")
	margin := 2.776 * math.Sqrt(.5)
	if e.Total != 6 || e.Matched != 5 || *e.TreatmentBefore != 10 || *e.TreatmentAfter != 14 || *e.ControlBefore != 10 || *e.ControlAfter != 12 || *e.Delta != 2 || e.Interval == nil ||
		math.Abs(e.Interval[0]-(2-margin)) > 1e-9 || math.Abs(e.Interval[1]-(2+margin)) > 1e-9 || !slices.Contains(e.Warnings, "partial_pair_coverage") {
		t.Fatalf("bad paired estimate %+v", e)
	}
	zero := outcomeEstimate(t, a, "impressions")
	if zero.Delta == nil || *zero.Delta != 0 || zero.Interval != nil || !slices.Contains(zero.Warnings, "no_observed_variation") {
		t.Fatal(zero)
	}
	stable, _ := json.Marshal(a.Estimates)
	slices.Reverse(a.Rows)
	SummarizeOutcomes(a)
	after, _ := json.Marshal(a.Estimates)
	if string(stable) != string(after) {
		t.Fatal("ordering changed the analysis")
	}
	a.Comparable = false
	SummarizeOutcomes(a)
	if e := outcomeEstimate(t, a, "click_through_rate"); e.Delta != nil || e.Matched != 0 || e.Interval != nil {
		t.Fatal("overlapping windows yielded an effect")
	}
}

func TestOutcomeMissingCountsPrecisionAndScopes(t *testing.T) {
	a := outcomeTrialFixture(1)
	a.Rows[0].Provider.Impressions = new(int64(0))
	a.Rows[0].Provider.Clicks = new(int64(0))
	SummarizeOutcomes(a)
	if e := outcomeEstimate(t, a, "clicks"); e.Delta == nil || e.Interval != nil || *e.Delta != 10 {
		t.Fatalf("measured zero missing %+v", e)
	}
	if e := outcomeEstimate(t, a, "click_through_rate"); e.Delta != nil {
		t.Fatal("invented fraction")
	}
	a.Rows[0].Provider.Impressions = new(int64(1<<53 + 1))
	SummarizeOutcomes(a)
	if e := outcomeEstimate(t, a, "click_through_rate"); e.Delta != nil {
		t.Fatal("rate used an unrepresentable denominator")
	}
	a.Rows[0].Provider.Impressions = new(int64(100))
	a.Rows[2].Scope = "generativeAi"
	SummarizeOutcomes(a)
	if len(a.Estimates) != 6 || slices.ContainsFunc(a.Estimates, func(e OutcomeEstimate) bool { return e.Delta != nil }) {
		t.Fatal("mixed subset with property scope")
	}
	a.Rows[2].Scope = "overall"
	a.Rows = append(a.Rows, a.Rows[1])
	SummarizeOutcomes(a)
	if e := outcomeEstimate(t, a, "clicks"); e.Delta != nil || !slices.Contains(e.Warnings, "duplicate_cell") {
		t.Fatal("duplicate cell accepted")
	}
}

func TestOutcomeGroupLimitsAndPrivateViews(t *testing.T) {
	a := outcomeTrialFixture(1)
	for i := range 1500 {
		row := a.Rows[0]
		row.Slice = fmt.Sprint(i)
		a.Rows = append(a.Rows, row)
	}
	SummarizeOutcomes(a)
	if len(a.Estimates) > 0 || !slices.Contains(a.Warnings, "too_many_measurement_groups") {
		t.Fatal("unbounded measurement slices")
	}
	b := outcomeTrialFixture(1)
	b.Rows[0].Page = "https://example.org/<img src=x onerror=bad>"
	b.Rows[0].Slice = "<script>unsafe</script>"
	SummarizeOutcomes(b)
	for _, body := range []string{OutcomesMarkdown(b), string(OutcomesHTML(b))} {
		if strings.Contains(body, "<img") || strings.Contains(body, "<script>") || !strings.Contains(body, "2026-11-12") || !strings.Contains(body, "windows comparable true") {
			t.Fatal("unsafe or incomplete review", body)
		}
	}
}
