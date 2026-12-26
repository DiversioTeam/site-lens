package adapter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestStoredHTMLFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			w.Header()["Content-Type"] = nil
			fmt.Fprint(w, "<!doctype html><title>Home</title><a href='/deep'>a</a><a href='/image'>b</a>")
		case "/deep":
			fmt.Fprint(w, strings.Repeat("<div>", 600))
		case "/image":
			fmt.Fprint(w, "\x89PNG\r\n\x1a\n\x00\x00<title>image</title>")
		}
	}))
	defer srv.Close()
	db, id := setupIssueRunnerRun(t, "badhtml")
	defer db.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 3, MaxDepth: 1, SeedURL: srv.URL}
	s := crawl.NewScheduler(cfg, nil)
	if err := s.AddSeed(srv.URL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.FetcherConfig{}), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	stats, err := o.Run(t.Context(), id)
	if err != nil || stats.SavedPages != 1 || stats.FailedAttempts != 2 {
		t.Fatal(stats, err)
	}
	rows, err := db.ListAttempts(id)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for _, a := range rows {
		if a.StatusCode == nil || *a.StatusCode != 200 || a.ErrorType != "" && (a.ErrorType != "extraction_failed" || a.ErrorMessage == "") || a.RawURL != srv.URL && a.ErrorType == "" {
			t.Fatal(a)
		}
	}
}

func TestObservedCanonicalAndLanguageIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<link rel="canonical" href="/b"><link rel="alternate" hreflang="bad!!!" href="/b"><script type="application/ld+json">null</script><a href="/b">B</a><a href="/c">C</a><a href="/bad">Bad</a><a href="/d">D</a>`)
		case "/b":
			fmt.Fprint(w, `<link rel="canonical" href="/"><script type="application/ld+json">{"@type":"Unknown"}</script>`)
		case "/c":
			fmt.Fprint(w, `<link rel="canonical" href="/bad">`)
		case "/d":
			fmt.Fprint(w, `<link rel="canonical" href="/unobserved"><link rel="alternate" hreflang="en" href="/d">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	db, id := setupIssueRunnerRun(t, "canonical")
	defer db.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 5, MaxDepth: 1, SeedURL: srv.URL + "/"}
	s := crawl.NewScheduler(cfg, nil)
	if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.FetcherConfig{}), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	if _, err := o.Run(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIssueRunner(db).Run(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIssueRunner(db).RunWithOptions(t.Context(), id, IssueRunOptions{RuleCodes: []string{"canonical_cycle"}}); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]int{"canonical_cycle": 2, "canonical_target_broken": 1, "invalid_hreflang": 1, "jsonld_invalid": 1, "structured_data_missing": 3, "thin_content": 4} {
		for _, memory := range []bool{false, true} {
			got, err := QueryRun(db, QueryFilter{RunID: id, IssueCode: code, EvaluateInMemory: memory})
			if err != nil || got.TotalMatched != want {
				t.Errorf("%s memory=%t matched %d want %d: %v", code, memory, got.TotalMatched, want, err)
			}
		}
	}
}

func TestBrokenRedirectEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><a href="/empty">Empty</a><a href="/loop">Loop</a><a href="/gone">Gone</a><a href="http://127.0.0.1:1/">Other</a>`)
		case "/empty":
			w.WriteHeader(302)
		case "/loop":
			http.Redirect(w, r, "/loop", 302)
		case "/gone":
			http.Redirect(w, r, "/missing", 301)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	db, id := setupIssueRunnerRun(t, "redirects")
	defer db.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 5, MaxDepth: 1, SeedURL: srv.URL + "/", FollowRedirects: true}
	s := crawl.NewScheduler(cfg, nil)
	if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.FetcherConfig{}), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	stats, err := o.Run(t.Context(), id)
	if err != nil || stats.FailedAttempts != 3 {
		t.Errorf("%+v %v", stats, err)
	}
	pages, err := db.ListPages(id)
	if err != nil || len(pages) != 1 || pages[0].InternalLinksCount != 3 || pages[0].ExternalLinksCount != 1 {
		t.Error("wrong port counts", err)
	}
	issues, err := NewIssueRunner(db).Run(t.Context(), id)
	if err != nil || issues.CodeCounts["broken_internal_link"] != 1 || issues.CodeCounts["internal_link_to_redirect"] != 0 {
		t.Error(issues.CodeCounts, err)
	}
}
