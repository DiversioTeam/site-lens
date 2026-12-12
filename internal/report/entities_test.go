package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestEntityReportFiltersAndEscapes(t *testing.T) {
	var a seo.EntityAudit
	for range 32 {
		p := seo.EntityPage{
			URL: "https://example.org/guide/<script>", Blocks: []seo.EntityBlock{{Number: 1, Status: "typed"}},
			Findings: []seo.EntityFinding{{Code: "visible_conflict", Source: "script[1]", Value: "<script>alert(1)</script>", Visible: &seo.EntityWitness{Passage: 2, Text: "<img onerror=bad>"}}},
		}
		a.Pages = append(a.Pages, p)
		a.Coverage.Add(p)
	}
	for _, raw := range []string{EntitiesMarkdown(&a), string(EntitiesHTML(&a))} {
		if strings.Contains(raw, "<script>") || strings.Contains(raw, "<img onerror") || !strings.Contains(raw, "visible_conflict") {
			t.Fatalf("unsafe entity output: %s", raw)
		}
	}
	q, n := FilterEntities(&a, "GUIDE", 2)
	if n != 32 || q.Coverage.Pages != 32 || len(q.Pages) != 2 || strings.Count(EntitiesMarkdown(&a), "visible_conflict") != 20 || strings.Count(string(EntitiesHTML(&a)), "visible_conflict") != 30 {
		t.Fatalf("unexpected limits: %d, %+v", n, q.Coverage)
	}
}

func TestEntityReportPrioritizesReviewAcrossDocuments(t *testing.T) {
	var audit seo.EntityAudit
	add := func(url string, findings ...seo.EntityFinding) {
		page := seo.EntityPage{URL: url, Findings: findings}
		audit.Pages = append(audit.Pages, page)
		audit.Coverage.Add(page)
	}
	unverified := seo.EntityFinding{Layer: "visible", Code: "unverified_field", State: "unknown", Field: "name"}
	for n := range 31 {
		add(fmt.Sprintf("https://example.test/page/%d", n), unverified)
	}
	conflict := func(price string) seo.EntityFinding {
		return seo.EntityFinding{Layer: "visible", Code: "visible_conflict", Field: "price", Value: "8", State: "review", Visible: &seo.EntityWitness{Passage: 4, Text: price}}
	}
	const plans = "https://example.test/plans"
	add(plans, unverified, unverified, unverified, unverified, unverified, unverified, unverified,
		seo.EntityFinding{Layer: "owner", Code: "missing_fields", State: "incomplete"},
		conflict("Basic CAD 18"), conflict("Premium CAD 28"))
	add("https://example.test/pricing", conflict("Other CAD 38"), seo.EntityFinding{Layer: "provider", Code: "currency_format", State: "review"})
	before, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	md, html := EntitiesMarkdown(&audit), string(EntitiesHTML(&audit))
	for _, output := range []string{md, html} {
		prev := -1
		for _, label := range []string{"Basic CAD 18", "Premium CAD 28", "Other CAD 38", "missing_fields", "currency_format", "unverified_field"} {
			pos := strings.Index(output, label)
			if pos <= prev {
				t.Fatalf("missing or misplaced %q at %d after %d", label, pos, prev)
			}
			prev = pos
		}
	}
	// The two priority pages displace two early pages. Only five of the
	// first priority page's ten findings fit in HTML, plus both on the second.
	if !strings.Contains(html, "Additional findings in JSON · 8") || !strings.Contains(html, "Additional documents with entity evidence in JSON · 3") ||
		!strings.Contains(md, "Additional findings in JSON · 23") {
		t.Fatal("lost omitted-page or finding count")
	}
	if md != EntitiesMarkdown(&audit) || html != string(EntitiesHTML(&audit)) {
		t.Fatal("unstable display ordering")
	}
	after, err := json.Marshal(audit)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rendering modified source evidence")
	}
	limited, n := FilterEntities(&audit, "", 1)
	if n != 33 || limited.Pages[0].URL != audit.Pages[0].URL || !strings.Contains(EntitiesMarkdown(limited), "Matching pages beyond the query limit · 32") {
		t.Fatal("query order or total count changed")
	}
}
