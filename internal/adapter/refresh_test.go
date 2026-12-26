package adapter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestStoredRefreshLoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		dest := "/"
		if r.URL.Path == "/" {
			dest = "/next"
		}
		fmt.Fprintf(w, `<meta http-equiv="refresh" content="0;url=%s">`, dest)
	}))
	defer srv.Close()
	db, id := setupIssueRunnerRun(t, "forward")
	defer db.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 5, MaxDepth: 0, SeedURL: srv.URL + "/", Audit: true}
	s := crawl.NewScheduler(cfg, nil)
	if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.FetcherConfig{}), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db), Progress: crawl.ProgressOptions{ClosedFrontier: true}})
	stats, err := o.Run(t.Context(), id)
	if err != nil || stats.Attempted != 2 || stats.SavedPages != 2 {
		t.Fatal(stats, err)
	}
	if access, err := PageAccessURLs(db, id, cfg.SeedURL); err != nil || len(access.Pages) != 0 {
		t.Error("forwarding pages in access counts", access.Pages, err)
	}
	runner := NewIssueRunner(db)
	if _, err = runner.Run(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err = runner.RunWithOptions(t.Context(), id, IssueRunOptions{RuleCodes: []string{"meta_refresh_loop"}, PageURLs: []string{cfg.SeedURL}}); err != nil {
		t.Fatal(err)
	}
	for _, replay := range []bool{false, true} {
		snap, err := LoadRunSnapshot(db, id, replay)
		if err != nil || len(snap.Issues) != 2 || snap.Issues[0].Code != "meta_refresh_loop" || snap.Pages[0].RefreshURL == "" {
			t.Fatal(err, snap.Issues)
		}
	}
}
