package adapter

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const previewBase = "http://127.0.0.1:48977"
const projectionOrigin = "https://example.org"

func previewFixture() report.RunSnapshot {
	s := report.RunSnapshot{RunID: 3, State: "completed", NormalizationVersion: normalize.Version, CompletionReason: "exhausted", BaseURL: previewBase + "/", ConfigJSON: `{"seed_url":"` + previewBase + `/"}`}
	for _, path := range []string{"/", "/a", "/b", "/c/", "/end", "/only-map", "/x%2Fy?z=2&a=1"} {
		s.Pages = append(s.Pages, report.PageFact{URL: previewBase + path, ContentType: "text/html", StatusCode: 200})
	}
	s.Pages = append(s.Pages, report.PageFact{URL: previewBase + "/manual", ContentType: "application/pdf", StatusCode: 200})
	s.Attempts = []report.AttemptFact{{URL: previewBase + "/alias", FinalURL: previewBase + "/c/", Redirected: true, StatusCode: new(200)}}
	s.Discovery = &seo.Discovery{Version: 1, Manifests: []seo.Manifest{{Kind: "urlset", Count: 6}, {Kind: "rss", Count: 1}},
		Memberships: []seo.Membership{
			{URL: previewBase + "/a"}, {URL: previewBase + "/c/"}, {URL: previewBase + "/only-map"},
			{URL: projectionOrigin + "/c/"}, {URL: projectionOrigin + "/end"}, {URL: projectionOrigin + "/end"},
			{URL: previewBase + "/b", Manifest: 1},
		}}
	for _, edge := range [][2]string{{"/", "/a"}, {"/a", "/b"}, {"/c/", "/end"}} {
		s.Links = append(s.Links, report.LinkFact{SourceURL: previewBase + edge[0], TargetURL: previewBase + edge[1], Placement: "body", IsInternal: true})
	}
	for _, edge := range [][2]string{{"/", "/a"}, {"/", "/b"}, {"/", "/b"}, {"/b", "/c/"}, {"/", "/x%2Fy?z=2&a=1"}, {"/", "/"}} {
		s.Links = append(s.Links, report.LinkFact{SourceURL: previewBase + edge[0], TargetURL: projectionOrigin + edge[1], Placement: "body", AnchorText: "Public link"})
	}
	return s
}

func TestGraphProjectionReachabilityDepthAndWitnesses(t *testing.T) {
	s := previewFixture()
	original, err := AuditGraph(nil, s.RunID, s)
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := json.Marshal([]any{s, original})
	query := QueryFilter{RunID: s.RunID, Graph: true, ProjectOrigin: projectionOrigin}
	p, count, err := projectGraph(s, original, query)
	if err != nil {
		t.Fatal(err)
	}
	if count != 7 || p.Pages != 7 || p.MappedPairs != 4 || p.AddedPairs != 3 || p.Observed.Reachable != 3 || p.Projected.Reachable != 6 || p.NewlyReachable != 3 || p.Shorter != 1 || p.Projected.WithoutPath != 1 || p.Incomplete {
		t.Fatalf("unexpected reachability %+v", p)
	}
	if !reflect.DeepEqual(p.Observed.Depth, map[int]int{0: 1, 1: 1, 2: 1}) || !reflect.DeepEqual(p.Projected.Depth, map[int]int{0: 1, 1: 3, 2: 1, 3: 1}) {
		t.Fatalf("unexpected depth %+v %+v", p.Observed, p.Projected)
	}
	if p.Observed.Sitemap == nil || p.Observed.Sitemap.Listed != 4 || p.Observed.Sitemap.PublicOnly != 1 || p.Observed.Sitemap.Reachable != 1 || p.Projected.Sitemap.Reachable != 3 {
		t.Fatalf("sitemap %+v %+v", p.Observed.Sitemap, p.Projected.Sitemap)
	}
	for _, r := range p.Rows {
		switch r.URL {
		case previewBase + "/a":
			if r.Via == nil || r.Via.Kind != "observed" {
				t.Fatal("existing edge was relabeled")
			}
		case previewBase + "/only-map":
			if r.After != nil || r.Change != "no_path" {
				t.Fatal("membership manufactured a path")
			}
		case previewBase + "/b":
			if r.Change != "shorter" || r.Via == nil || r.Via.OriginalTarget != projectionOrigin+"/b" || r.Via.Destination != r.URL {
				t.Fatal("missing shortened route evidence")
			}
		}
	}
	query.Destination = projectionOrigin + "/end"
	path, n, err := projectGraph(s, original, query)
	if err != nil || n != 1 || len(path.Rows) != 1 || len(path.Steps) != 3 || path.Steps[0].Kind != "mapped" || path.Steps[1].Kind != "mapped" || path.Steps[2].Kind != "observed" || path.Steps[2].OriginalTarget != previewBase+"/end" || path.Rows[0].Before != nil || *path.Rows[0].After != 3 {
		t.Fatalf("path %+v %v", path, err)
	}
	for _, v := range []string{"Hypothetical preview projection", "Reachable sitemap documents", "mapped", projectionOrigin + "/b", "observed", previewBase + "/end"} {
		if !strings.Contains(report.ProjectionMarkdown(path), v) {
			t.Errorf("missing %q", v)
		}
	}
	after, _ := json.Marshal([]any{s, original})
	if string(initial) != string(after) {
		t.Fatal("projection mutated original")
	}
	query.Destination = ""
	slices.Reverse(s.Links)
	reordered, _, err := projectGraph(s, original, query)
	if err != nil || !reflect.DeepEqual(p, reordered) {
		t.Fatalf("unstable projection %+v %v", reordered, err)
	}
	query.URLContains = "/"
	query.Limit = 1
	limited, n, err := projectGraph(s, original, query)
	if err != nil || n != 7 || len(limited.Rows) != 1 || limited.Projected.Reachable != 6 || limited.Shorter != 1 {
		t.Fatal("filters changed totals")
	}
}

func TestGraphProjectionScopeAndMissingEvidence(t *testing.T) {
	s := previewFixture()
	s.Links = nil
	s.Discovery = nil
	s.CompletionReason = "budget"
	for _, target := range []string{
		"https://example.org.other/a", "http://example.org/a", "https://www.example.org/a", "https://example.org:8443/a", "https://example.org@other.example/a",
		projectionOrigin + "/x/y?z=2&a=1", projectionOrigin + "/x%2Fy?a=1&z=2", projectionOrigin + "/alias", projectionOrigin + "/c", projectionOrigin + "/manual", projectionOrigin + "/c",
		projectionOrigin + "/a?token=private",
	} {
		s.Links = append(s.Links, report.LinkFact{SourceURL: previewBase + "/", TargetURL: target, Placement: "body"})
	}
	s.Links = append(s.Links, report.LinkFact{SourceURL: previewBase + "/unsaved", TargetURL: projectionOrigin + "/a"})
	orig, err := AuditGraph(nil, s.RunID, s)
	if err != nil {
		t.Fatal(err)
	}
	q := QueryFilter{Graph: true, ProjectOrigin: projectionOrigin}
	p, _, err := projectGraph(s, orig, q)
	if err != nil || p.Observed.Sitemap != nil || p.Projected.Sitemap != nil || !p.Incomplete || p.UnobservedTargets != 5 || p.ExcludedSensitive != 1 || p.Projected.Reachable != 1 || p.MappedPairs != 0 || !slices.Contains(p.Limitations, "unfinished_or_limited_crawl") {
		t.Fatalf("unexpected projection %+v %v", p, err)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "private") {
		t.Fatal("credential leaked into projection")
	}
	q.Destination = projectionOrigin + "/alias"
	if path, n, err := projectGraph(s, orig, q); err != nil || n != 0 || len(path.Steps) != 0 {
		t.Fatalf("projected unverified redirect %+v", path)
	}
	q.Destination = "https://www.example.org/a"
	if _, _, err := projectGraph(s, orig, q); err == nil {
		t.Fatal("accepted destination on an unrelated origin")
	}
	q.Destination = ""
	for _, bad := range []string{"http://example.org", "https://Example.org", "https://example.org:443", projectionOrigin + "/", projectionOrigin + "/path", "https://user@example.org", projectionOrigin + "?q=1", projectionOrigin + "#"} {
		q.ProjectOrigin = bad
		if _, _, err := projectGraph(s, orig, q); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	q.ProjectOrigin = projectionOrigin
	s.NormalizationVersion = "url-v1"
	if _, _, err := projectGraph(s, orig, q); err == nil {
		t.Fatal("legacy identities merged")
	}
}
