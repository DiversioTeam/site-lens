package crawl

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type upgradeSite struct{ requests *[]string }

func (u upgradeSite) RoundTrip(r *http.Request) (*http.Response, error) {
	*u.requests = append(*u.requests, r.URL.String())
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
	var requests []string
	f.client.Transport = upgradeSite{&requests}
	links := mapExtractor{byPath: map[string]seo.PageExtraction{
		"/guide": {Links: []seo.ExtractedLink{{URL: "http://example.test/back"}}},
		"/":      {Links: []seo.ExtractedLink{{URL: secure}, {URL: "https://example.test:8443/private"}, {URL: "https://other.test/page"}}},
	}}
	stats, err := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Extractor: links, Store: store, Progress: ProgressOptions{ClosedFrontier: true}}).Run(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if store.links[0].IsInternal || store.links[len(store.links)-1].TargetURL != "http://example.test/back" || !slices.Equal(requests, []string{seed, secure, "https://example.test/back"}) {
		t.Fatal("changed link counts or followed a downgrade", requests)
	}
	t.Logf("%d read, %d saved", stats.Attempted, stats.SavedPages)
	if stats.SavedPages != 3 || stats.Attempted != 3 || store.coverage.Dispositions[secure] != "evaluated" {
		t.Fatal(store.coverage)
	}
}

// With crawl_external the crawl requests an old HTTP link as written.
func TestOldLinksWithExternalCrawl(t *testing.T) {
	const seed = "https://example.test/"
	cfg := seo.RuntimeConfig{SeedURL: seed, MaxDepth: 2, FollowRedirects: true, CrawlExternal: true}
	s := NewScheduler(cfg, nil)
	if err := s.AddSeed(seed, 0); err != nil {
		t.Fatal(err)
	}
	f := NewFetcher(DefaultFetcherConfig())
	var requests []string
	f.client.Transport = upgradeSite{&requests}
	links := mapExtractor{byPath: map[string]seo.PageExtraction{"/": {Links: []seo.ExtractedLink{{URL: "http://example.test/old"}}}}}
	if _, err := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Extractor: links, Store: newTestStore(), Progress: ProgressOptions{ClosedFrontier: true}}).Run(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(requests, []string{seed, "http://example.test/old"}) {
		t.Fatal(requests)
	}
}
