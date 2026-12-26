package crawl

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type upgradeSite struct{}

func (upgradeSite) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "text/html")
	w.WriteString("<html>Page</html>")
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

func TestLinkedHTTPSUpgrade(t *testing.T) {
	const seed = "http://example.test/"
	const secure = "https://example.test/guide"
	cfg := seo.RuntimeConfig{SeedURL: seed, MaxDepth: 2, FollowRedirects: true}
	s := NewScheduler(cfg, nil)
	if err := s.AddSeed(seed, 0); err != nil {
		t.Fatal(err)
	}
	store := newTestStore()
	f := NewFetcher(DefaultFetcherConfig())
	f.client.Transport = upgradeSite{}
	links := mapExtractor{byPath: map[string]seo.PageExtraction{
		"/guide": {Links: []seo.ExtractedLink{{URL: "http://example.test/back"}}},
		"/":      {Links: []seo.ExtractedLink{{URL: secure}, {URL: "https://example.test:8443/private"}, {URL: "https://other.test/page"}}},
	}}
	stats, err := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Extractor: links, Store: store, Progress: ProgressOptions{ClosedFrontier: true}}).Run(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if store.links[0].IsInternal || store.coverage.Dispositions["http://example.test/back"] != "scope" {
		t.Fatal("changed link counts or followed a downgrade")
	}
	t.Logf("%d read, %d saved", stats.Attempted, stats.SavedPages)
	if stats.SavedPages != 2 || stats.Attempted != 2 || store.coverage.Dispositions[secure] != "evaluated" {
		t.Fatal(store.coverage)
	}
}
