package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestOverlapFilterAndEscaping(t *testing.T) {
	a := &seo.OverlapAudit{Version: 1, Pages: 3, Eligible: 2, Near: 1, Exact: 1, Incomplete: true, Limitations: []string{"partial_sample"}, Skipped: map[string]int{"truncated": 1}, Minimum: .8, ShingleSize: 5}
	p := seo.OverlapPair{Kind: "near", Left: seo.OverlapPage{URL: "https://example.test/<iframe>|\n", Title: "<script>alert(0)</script>"}, Right: seo.OverlapPage{URL: "https://example.test/plans"}, Shared: 8, Union: 10, Jaccard: new(.8), Review: "compare_intents"}
	a.Pairs = []seo.OverlapPair{p, {Kind: "exact", Left: p.Right, Right: seo.OverlapPage{URL: "https://example.test/news"}}}
	v, total := FilterOverlap(a, "PLANS", 1)
	if total != 2 || len(v.Pairs) != 1 || v.Pages != 3 || v.Exact != 1 || len(a.Pairs) != 2 {
		t.Fatalf("filter %+v %d", v, total)
	}
	for _, text := range []string{OverlapMarkdown(v), string(OverlapHTML(v))} {
		if !strings.Contains(text, "8/10") || !strings.Contains(text, "Showing 1 of 2") || strings.Contains(text, "<script>") || strings.Contains(text, "<iframe>") || !strings.Contains(text, "Incomplete sample") {
			t.Fatalf("unexpected rendering %s", text)
		}
	}
	for i := 0; i < 28; i++ {
		a.Pairs = append(a.Pairs, p)
		a.Near++
	}
	if !strings.Contains(string(OverlapHTML(a)), "Showing 25 of 30") {
		t.Fatal("missing summary cap")
	}
}
