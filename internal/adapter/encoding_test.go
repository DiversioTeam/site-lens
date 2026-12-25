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

func TestStoredHTTPEncoding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=windows-1252")
		switch r.RequestURI {
		case "/":
			fmt.Fprint(w, "<title>Caf\xe9</title><a href='/caf\xe9'>Visit</a>")
		case "/caf%C3%A9":
			fmt.Fprint(w, "<title>Visit</title>")
		default:
			t.Errorf("unexpected request %q", r.RequestURI)
		}
	}))
	defer srv.Close()
	db, id := setupIssueRunnerRun(t, "encoding")
	defer db.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 2, MaxDepth: 1, SeedURL: srv.URL}
	s := crawl.NewScheduler(cfg, nil)
	if err := s.AddSeed(srv.URL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.FetcherConfig{}), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	if _, err := o.Run(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	pages, err := db.ListPages(id)
	if err != nil || len(pages) != 2 || pages[0].Title != "Café" || pages[0].Indexing == nil || pages[0].Indexing.Encoding != "windows-1252" || pages[0].Indexing.EncodingSource != "http" {
		t.Fatal(pages, err)
	}
	issues, err := QueryRun(db, QueryFilter{RunID: id, IssueCode: "charset_missing", EvaluateInMemory: true})
	if err != nil || issues.TotalMatched != 0 {
		t.Fatal(issues, err)
	}
}
