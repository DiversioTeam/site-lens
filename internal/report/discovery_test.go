package report

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestMigrationChecksDestinationEvidence(t *testing.T) {
	for _, tc := range []struct{ url, lang, index, want, why string }{
		{"/new", "fr", "unrestricted", "consistent", "expected_move"},
		{"/other", "fr", "unrestricted", "conflict", "migration_target_mismatch"},
		{"/new", "en", "unrestricted", "conflict", "locale_mismatch"},
		{"/new", "fr", "restricted", "conflict", "migration_target_noindex"},
		{"/new", "", "unrestricted", "unknown", "language_unknown"},
		{"/new", "fr", "unknown", "unknown", "destination_directives_unknown"},
	} {
		t.Run(tc.why, func(t *testing.T) {
			run := sampledRun(1, tc.url)
			run.Pages[0].Lang = tc.lang
			run.Attempts = append(run.Attempts, AttemptFact{URL: "/old", StatusCode: new(200), Redirected: true, FinalURL: tc.url})
			run.Indexing = []seo.IndexingDecision{{URL: "/old", Crawl: "moved", Index: "unknown"}, {URL: tc.url, Crawl: "fetched", Index: tc.index}}
			run.Discovery = &seo.Discovery{Version: 1, Inventory: []seo.RouteIntent{{URL: "/old", Visibility: "public", Locale: "fr", MigrationTarget: "/new"}}}
			got := AuditDiscovery(run).Rows[0]
			if got.Disposition != tc.want || !slices.Contains(got.Reasons, tc.why) {
				t.Fatalf("unexpected disposition: %+v", got)
			}
		})
	}
}

func TestDiscoveryDistinguishesUnknownAndConflict(t *testing.T) {
	r := sampledRun(1, "/public")
	r.Discovery = &seo.Discovery{Version: 1, Partial: true, Manifests: []seo.Manifest{{URL: "/sitemap.xml", HTTPStatus: 503, PartialReason: "http_error"}}, Inventory: []seo.RouteIntent{{URL: "/public", Visibility: "public"}}}
	r.Indexing = []seo.IndexingDecision{{URL: "/public", Crawl: "fetched", Index: "unrestricted"}}
	data := Build(r, BuildOptions{})
	if data.Health.Overall != nil || data.Discovery.Counts["unknown"] != 1 || !slices.Contains(data.Discovery.Rows[0].Reasons, "sitemap_incomplete") {
		t.Fatalf("incomplete manifest produced a verdict %+v", data.Discovery)
	}
	r.Discovery.Partial = false
	r.Discovery.Manifests = []seo.Manifest{{Kind: "rss"}}
	if AuditDiscovery(r).Counts["consistent"] != 1 {
		t.Fatal("a feed alone cannot prove sitemap omission")
	}
	r.Indexing[0].Products = []seo.ProductDecision{{Product: "googlebot", Index: "restricted"}}
	got := AuditDiscovery(r).Rows[0]
	if got.Index != "unrestricted" || got.Disposition != "conflict" || !slices.Equal(got.RestrictedProducts, []string{"googlebot"}) || !slices.Contains(got.Reasons, "product_noindex") {
		t.Fatalf("lost product scope %+v", got)
	}
}

func TestCanonicalAuditTargetStatesAndOrder(t *testing.T) {
	r := sampledRun(1, "/source")
	r.Attempts = append(r.Attempts, AttemptFact{URL: "/gone", StatusCode: new(404)})
	r.Indexing = []seo.IndexingDecision{
		{URL: "/source", Crawl: "fetched", Index: "unrestricted", Canonicals: []seo.CanonicalDeclaration{{URL: "/gone"}}},
		{URL: "/external", Crawl: "fetched", Index: "unrestricted", Canonicals: []seo.CanonicalDeclaration{{URL: "https://elsewhere.test/"}}},
		{URL: "/duplicate", Crawl: "fetched", Index: "unrestricted", Canonicals: []seo.CanonicalDeclaration{{URL: "/a"}, {URL: "/b"}}},
	}
	a := AuditDiscovery(r)
	if a.Counts["conflict"] != 2 || a.Counts["unknown"] != 1 || a.Rows[1].TargetState != "broken" || a.Rows[2].TargetState != "unknown" || !slices.Contains(a.Rows[0].Reasons, "conflicting_canonicals") {
		t.Fatalf("incorrect target classification %+v", a)
	}
	if !reflect.DeepEqual(a, AuditDiscovery(r)) {
		t.Fatal("unstable audit ordering")
	}
	edges := map[string]string{}
	for i := 0; i < 10000; i++ {
		edges[fmt.Sprint(i)] = fmt.Sprint(i + 1)
	}
	edges["10000"] = "9999"
	if c := canonicalCycles(edges); len(c) != 2 || !c["10000"] || !c["9999"] {
		t.Fatal("a path leading to a cycle must not itself count as the cycle")
	}
}

func TestCanonicalRetestNeedsEvidence(t *testing.T) {
	const page = "https://example.test/"
	target := page + "other"
	e := indexRun(RunSnapshot{Pages: []PageFact{{URL: page, ContentType: "text/html", StatusCode: 200, CanonicalURL: target}}})
	k := FindingChange{URL: page, Code: "canonical_target_broken"}
	if got := e.missingFinding(k, false); got != "unobserved" {
		t.Fatal(got)
	}
	e.attempts[target] = AttemptFact{URL: target, StatusCode: new(200)}
	if got := e.missingFinding(k, true); got != "fixed" {
		t.Fatal(got)
	}
	k.Code = "canonical_cycle"
	e.pages[target] = PageFact{URL: target}
	if got := e.missingFinding(k, false); got != "unobserved" {
		t.Fatal(got)
	}
}

func TestPageAndImageSitemap(t *testing.T) {
	var image seo.Membership
	if err := json.Unmarshal([]byte(`{"manifest_index":1,"has_images":true}`), &image); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		entries  []seo.Membership
		conflict bool
	}{
		{[]seo.Membership{{}, image}, false},
		{[]seo.Membership{{}, {Manifest: 1}}, true},
		{[]seo.Membership{image, image}, true},
	} {
		row := RouteCheck{Memberships: tc.entries}
		listed, _ := row.inspectMemberships([]seo.Manifest{{Kind: "urlset"}, {Kind: "urlset"}})
		if !listed || slices.Contains(row.Reasons, "duplicate_sitemap_entry") != tc.conflict {
			t.Error(row)
		}
	}
}
