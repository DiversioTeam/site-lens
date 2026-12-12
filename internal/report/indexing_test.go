package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIndexingOutputEscapesUntrustedEvidence(t *testing.T) {
	x := seo.IndexingDecision{
		URL:   "https://example.org/<script>|`\nnext",
		AsOf:  "2026-12-11",
		Crawl: "fetched", Index: "unknown", Preview: "partial",
		Canonicals: []seo.CanonicalDeclaration{{Raw: "</code><script>alert(1)</script>", Error: "invalid_target"}},
		Directives: []seo.DirectiveSource{{Value: "<svg/onload=test>"}},
	}
	html := string(IndexingHTML([]seo.IndexingDecision{x}))
	if strings.Contains(html, "<script>") || strings.Contains(html, "<svg") || !strings.Contains(html, "&lt;script&gt;") {
		t.Fatal(html)
	}
	md := IndexingMarkdown([]seo.IndexingDecision{x})
	if strings.Contains(md, "<script>") || strings.Contains(md, "\nnext") || !strings.Contains(md, "%7C%60") {
		t.Fatal(md)
	}
}

func TestIndexingQueryPreservesSelection(t *testing.T) {
	decisions := make([]seo.IndexingDecision, 22)
	for i := range decisions {
		decisions[i] = seo.IndexingDecision{
			URL:   fmt.Sprintf("https://example.org/page-%02d", i),
			Crawl: "fetched", Index: "unrestricted", Preview: "unrestricted",
		}
	}
	decisions[21].Preview = "restricted"
	summary := IndexingMarkdown(decisions)
	if !strings.Contains(summary, "Showing 15 of 22") || !strings.Contains(summary, "page-21") {
		t.Fatalf("summary did not prioritize restrictions: %s", summary)
	}
	query := IndexingQueryMarkdown(decisions)
	if strings.Count(query, "https://example.org/") != len(decisions) || strings.Index(query, "page-21") < strings.Index(query, "page-00") {
		t.Fatalf("query lost or reordered rows: %s", query)
	}
}
