package adapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestEffectiveRobotsDirectivesFromCrawl(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
		case "/alias":
			w.Header().Set("X-Robots-Tag", "noindex, nosnippet")
			http.Redirect(w, r, "/clean", 301)
		case "/clean":
			w.Header().Set("X-Robots-Tag", "Googlebot: noindex, nosnippet")
			fmt.Fprint(w, `<meta name="googlebot" content="none"><h1>Clean</h1>`)
		case "/old":
			http.Redirect(w, r, "/guide", 302)
		case "/guide":
			w.Header().Add("X-Robots-Tag", "index")
			w.Header().Add("X-Robots-Tag", "noindex, nosnippet")
			fmt.Fprint(w, `<meta name="robots" content="index"><h1>Guide</h1>`)
		case "/multiple":
			fmt.Fprint(w, `<meta name="robots" content="index">
				<meta name="Robots" content="none">
				<meta name="robots" content="max-snippet: 0"><h1>Multiple</h1>`)
		case "/manual.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Add("X-Robots-Tag", "otherbot: index")
			w.Header().Add("X-Robots-Tag", "none, max-snippet:0")
			fmt.Fprint(w, "PDF example")
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, runID := setupIssueRunnerRun(t, "directives")
	defer db.Close()
	ctx := context.Background()
	seeds := []string{"/alias", "/old", "/multiple", "/manual.pdf", "/private"}
	cfg := seo.RuntimeConfig{SeedURL: server.URL, MaxURLs: len(seeds), RespectRobots: true, FollowRedirects: true}
	scheduler := crawl.NewScheduler(cfg, nil)
	for _, path := range seeds {
		if err := scheduler.AddSeed(server.URL+path, 0); err != nil {
			t.Fatal(err)
		}
	}
	orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{
		Config: cfg, Scheduler: scheduler, Fetcher: crawl.NewFetcher(crawl.DefaultFetcherConfig()),
		Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db),
	})
	if _, err := orch.Run(ctx, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIssueRunner(db).Run(ctx, runID); err != nil {
		t.Fatal(err)
	}

	for _, reeval := range []bool{false, true} {
		report, err := LoadReportData(db, runID, ReportLoadOptions{EvaluateInMemory: reeval})
		if err != nil {
			t.Fatal(err)
		}
		c := report.Coverage
		if c.SavedHTMLPages != 3 || c.HTMLWithHeaderEvidence != 3 || c.NoindexPages != 2 || c.NoSnippetPages != 2 ||
			c.NonHTMLWithHeaderEvidence != 1 || c.NoindexNonHTML != 1 || c.NoSnippetNonHTML != 1 {
			t.Fatalf("re-eval=%v, coverage=%+v", reeval, c)
		}
		for code, want := range map[string][]string{
			extract.IssueCodeXRobotsNoindex:    {"/guide x_robots_tag=noindex"},
			extract.IssueCodeNoindexRobotsMeta: {"/multiple robots_meta=none"},
			extract.IssueCodeNoSnippet:         {"/guide x_robots_tag=nosnippet", "/multiple robots_meta=max-snippet:0"},
		} {
			q, err := QueryRun(db, QueryFilter{RunID: runID, IssueCode: code, EvaluateInMemory: reeval})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, issue := range q.Issues {
				got = append(got, strings.TrimPrefix(issue.URL, server.URL)+" "+issue.Details)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("re-eval=%v, %s = %q, want %q", reeval, code, got, want)
			}
		}
	}

	q, err := QueryRun(db, QueryFilter{RunID: runID, StatusFilter: "all"})
	if err != nil || len(q.Attempts) != len(seeds)+2 {
		t.Fatalf("query = %+v, %v", q, err)
	}
	for _, a := range q.Attempts {
		switch a.URL {
		case server.URL + "/private":
			if a.DirectivesObserved || a.NoIndex || a.NoSnippet {
				t.Errorf("blocked URL has a verdict: %+v", a)
			}
		case server.URL + "/manual.pdf", server.URL + "/old", server.URL + "/guide":
			if !a.DirectivesObserved || !a.NoIndex || !a.NoSnippet {
				t.Errorf("terminal directives missing: %+v", a)
			}
		case server.URL + "/alias", server.URL + "/multiple", server.URL + "/clean":
			if !a.DirectivesObserved || a.NoIndex || a.NoSnippet {
				t.Errorf("a redirect, named rule or HTML tag leaked into the terminal header: %+v", a)
			}
		}
	}
}

func TestTerminalDirectivesRequireSuccessfulHistory(t *testing.T) {
	attempt := storage.URLAttempt{StatusCode: intPtr(200)}
	if _, observed := terminalDirectives(attempt); observed {
		t.Fatal("legacy run invented a header observation")
	}
	attempt.Hops = []seo.ResponseHop{{StatusCode: 503, RobotsTags: []string{"noindex"}}, {StatusCode: 200}}
	if d, observed := terminalDirectives(attempt); !observed || d.NoIndex != "" {
		t.Fatal("earlier retry leaked into final observation")
	}
	attempt.ErrorType = string(seo.AttemptRobotsDenied)
	if _, observed := terminalDirectives(attempt); observed {
		t.Fatal("failed request produced a header observation")
	}
}
