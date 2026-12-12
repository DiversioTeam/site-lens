package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGraphFilterAndOutputEscape(t *testing.T) {
	a := &seo.GraphAudit{Pages: 52, Reachable: 50, Unreachable: 2, Incomplete: true, Limitations: []string{"budget"}, Seed: "https://example.test/", Root: "https://example.test/", Clusters: []seo.GraphCluster{{ID: 1}, {ID: 2}}}
	for i := range 50 {
		a.Rows = append(a.Rows, seo.GraphPage{URL: fmt.Sprintf("https://example.test/article/%02d", i), State: "reachable", Distance: new(1), Inbound: 1})
	}
	for i := range 2 {
		a.Rows = append(a.Rows, seo.GraphPage{URL: fmt.Sprintf("https://example.test/guide/%d", i), State: "no_path_observed", Manifest: true, Inventory: true, Family: "\n|<script>bad</script>", Cluster: i + 1, Examples: []seo.GraphAnchor{{Text: "<img src=x onerror=bad>"}}})
	}
	before, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	g, total := FilterGraph(a, "/GUIDE/", 1)
	if total != 2 || len(g.Rows) != 1 || len(g.Clusters) != 1 || g.Pages != 52 || g.Clusters[0].ID != 1 || g.Rows[0].Cluster != 1 {
		t.Fatalf("incorrect subset %+v", g)
	}
	for _, rendered := range []string{string(GraphHTML(a)), GraphMarkdown(a)} {
		for _, s := range []string{"no_path_observed", "Incomplete sample", "Showing 40 of 52", "guide/0"} {
			if !strings.Contains(rendered, s) {
				t.Errorf("missing %q in %.300s", s, rendered)
			}
		}
		if strings.Contains(rendered, "<script>") || strings.Contains(rendered, "<img src=x") || strings.Contains(rendered, "article/49") {
			t.Fatal("unsafe or unbounded graph rendering")
		}
	}
	after, err := json.Marshal(a)
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("report mutated audit")
	}
}

func TestGraphDestinationStates(t *testing.T) {
	const root = "https://example.test/"
	child := root + "child"
	a := &seo.GraphAudit{Seed: root, Root: root, Rows: []seo.GraphPage{
		{URL: root, Distance: new(0)},
		{URL: child, Distance: new(1), Predecessor: &seo.GraphAnchor{Source: root, Target: child, Text: "go | <script>\n"}},
		{URL: root + "separate"},
	}}
	for query, state := range map[string]string{root: "observed", child + "#section": "observed", root + "separate": "no_path_observed", root + "other?sig=secret": "destination_unobserved"} {
		p, err := GraphPath(a, query)
		if err != nil || p.Status != state || strings.Contains(p.Requested, "secret") || strings.Contains(GraphPathMarkdown(p), "<script>") {
			t.Fatalf("query %q: %+v %v", query, p, err)
		}
	}
	for _, q := range []string{"", "file:///bad", "child", "https://name@host.test/"} {
		if _, err := GraphPath(a, q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
	a.Rows[1].Predecessor.Source = child
	if _, err := GraphPath(a, child); err == nil {
		t.Fatal("invalid predecessor cycle")
	}
}
