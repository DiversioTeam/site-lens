package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIntentReportEscapingAndMissing(t *testing.T) {
	goal := seo.IntentGoal{URL: "https://example.test/<script>", Audience: "admin | page", Intent: "read"}
	result := seo.IntentReview{
		Request: seo.IntentRequest{ID: "test", Query: "<script>alert(1)</script>", Owner: "<img onerror=run>", Retest: "Repeat the query", Left: goal, Right: goal},
		Status:  "related_demand_unknown", Recommendation: "investigate", Demand: seo.IntentDemand{Left: seo.IntentMetrics{State: "observed", Clicks: new(int64(0))}, Right: seo.IntentMetrics{State: "page_missing"}},
		Counterexamples: []string{"different_audiences"},
	}
	a := &seo.IntentAudit{Version: 1, RunID: 1, Incomplete: true, Reviews: []seo.IntentReview{result}}
	for _, out := range []string{IntentMarkdown(a), string(IntentHTML(a))} {
		if strings.Contains(out, "<script>") || strings.Contains(out, "<img onerror") || !strings.Contains(out, "page_missing") || !strings.Contains(out, "Repeat the query") || !strings.Contains(out, "different audiences") || !strings.Contains(out, "unknown") {
			t.Fatal(out)
		}
	}
	if !strings.Contains(string(IntentHTML(a)), "<td>0</td>") || !strings.Contains(IntentMarkdown(a), "| 0 |") {
		t.Fatal("measured zero lost")
	}
}
