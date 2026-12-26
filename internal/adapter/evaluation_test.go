package adapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Use a real crawl, including the post-crawl site check, so a missing adapter
// handoff cannot be hidden by testing the pure rule engine in isolation.
func TestRunEvaluationParity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		site, page bool
	}{
		{"site only", true, false},
		{"page only", false, true},
		{"both", true, true},
		{"clean", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch r.URL.Path {
				case "/robots.txt":
					fmt.Fprint(w, "User-agent: *\nAllow: /\nUser-agent: ChatGPT-User\nDisallow: /\n")
					if tc.site {
						fmt.Fprint(w, "User-agent: GPTBot\nDisallow: /\n")
					}
				case "/llms.txt":
					if tc.site {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, "# Example\n")
				case "/":
					title := "A complete landing page"
					if tc.page {
						title = ""
					}
					fmt.Fprintf(w, `<!doctype html><html lang="en"><head>
						<meta charset="utf-8"><title>%s</title>
						<meta name="viewport" content="width=device-width">
						<meta name="description" content="Useful content for a synthetic landing page.">
						<meta property="og:title" content="Landing page">
						<meta property="og:description" content="Description of the landing page">
						<meta property="og:image" content="/hero.png">
						<meta name="twitter:card" content="summary">
						<link rel="canonical" href="http://%s">
						<script type="application/ld+json">{"@context":"https://schema.org","@type":"WebPage"}</script>
						</head><body><main><h1>Introduction</h1><p>%s</p></main></body></html>`,
						title, r.Host, strings.Repeat("word ", 310))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			ctx := context.Background()
			dbPath := filepath.Join(t.TempDir(), "crawl.db")
			db, err := storage.Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			project, err := db.CreateProject("demo", "Demo", "")
			if err != nil {
				t.Fatal(err)
			}
			site, err := db.CreateSite(project.ID, server.URL, server.Listener.Addr().String(), "")
			if err != nil {
				t.Fatal(err)
			}
			run, err := db.CreateRun(site.ID, "{}")
			if err != nil {
				t.Fatal(err)
			}
			cfg := seo.RuntimeConfig{MaxURLs: 1, RespectRobots: true, FollowRedirects: true}
			scheduler := crawl.NewScheduler(cfg, nil)
			if err := scheduler.AddSeed(server.URL, 0); err != nil {
				t.Fatal(err)
			}
			orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{
				Config: cfg, Scheduler: scheduler, Fetcher: crawl.NewFetcher(crawl.DefaultFetcherConfig()),
				Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db),
			})
			stats, err := orch.Run(ctx, run.ID)
			if err != nil || stats.SavedPages != 1 {
				t.Fatalf("crawl = %+v, %v", stats, err)
			}
			check, err := scheduler.CheckSiteAIReadiness(ctx, server.URL)
			if err != nil {
				t.Fatal(err)
			}
			check.SiteID, check.RunID = site.ID, &run.ID
			if _, err := db.SaveSiteAIReadiness(check); err != nil {
				t.Fatal(err)
			}

			before := requests.Load()
			if before != 3 {
				t.Fatalf("expected one request each for robots, HTML and llms.txt, got %d", before)
			}
			runner := NewIssueRunner(db)
			summary, err := runner.Run(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int{}
			if tc.site {
				want[extract.IssueCodeAITrainingCrawlerBlocked] = 1
				want[extract.IssueCodeLLMSTxtMissing] = 1
			}
			if tc.page {
				want[extract.IssueCodeMissingTitle] = 1
			}
			if !reflect.DeepEqual(summary.CodeCounts, want) || summary.IssuesInserted != len(want) {
				t.Fatalf("crawl summary = %+v, want %v", summary, want)
			}
			if tc.site && tc.page {
				// A homepage retest must
				// preserve both site rows, and vice versa.
				res, err := runner.RunWithOptions(ctx, run.ID, IssueRunOptions{PageURLs: []string{server.URL + "/"}})
				if err != nil || res.IssuesFound != 1 || res.CodeCounts[extract.IssueCodeMissingTitle] != 1 {
					t.Fatalf("page refresh = %+v, %v", res, err)
				}
				res, err = runner.RunWithOptions(ctx, run.ID, IssueRunOptions{RuleCodes: []string{extract.IssueCodeLLMSTxtMissing}})
				if err != nil || res.IssuesFound != 1 || res.CodeCounts[extract.IssueCodeLLMSTxtMissing] != 1 {
					t.Fatalf("site refresh = %+v, %v", res, err)
				}
				if _, err = runner.RunWithOptions(ctx, run.ID, IssueRunOptions{RuleCodes: []string{extract.IssueCodeLLMSTxtMissing}, PageURLs: []string{server.URL + "/"}}); err == nil {
					t.Fatal("site rule incorrectly accepted a page selector")
				}
			}
			ro, err := storage.OpenReadOnly(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			stored, err := QueryRun(ro, QueryFilter{RunID: run.ID})
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := QueryRun(ro, QueryFilter{RunID: run.ID, EvaluateInMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			if stored.TotalMatched != len(want) || !slices.Equal(findingKeys(stored.Issues), findingKeys(replayed.Issues)) {
				t.Fatalf("stored = %+v, replayed = %+v", stored, replayed)
			}
			report, err := LoadReportData(ro, run.ID, ReportLoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			replay, err := LoadReportData(ro, run.ID, ReportLoadOptions{EvaluateInMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(report.Health, replay.Health) || report.Provenance.RuleVersion != extract.DefaultIssueRuleVersion || replay.Provenance.RuleVersion != report.Provenance.RuleVersion {
				t.Fatalf("stored health = %+v, replay health = %+v", report.Health, replay.Health)
			}
			if after := requests.Load(); after != before {
				t.Fatalf("evaluation made %d requests", after-before)
			}
		})
	}
}

func findingKeys(issues []seo.DetectedIssue) []string {
	keys := make([]string, 0, len(issues))
	for _, issue := range issues {
		pageID := int64(0)
		if issue.PageID != nil {
			pageID = *issue.PageID
		}
		keys = append(keys, fmt.Sprintf("%d/%d %s %s %s %s", issue.RunID, pageID, issue.URL, issue.Code, issue.RuleVersion, issue.Details))
	}
	slices.Sort(keys)
	return keys
}

func TestNoSiteEvidenceFallbackAcrossRuns(t *testing.T) {
	db, runID := setupIssueRunnerRun(t, "isolated")
	defer db.Close()
	run, err := db.GetRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateRun(run.SiteID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	check := seo.SiteAIReadiness{SiteID: run.SiteID, BaseURL: "https://example.com", LLMSTxtStatus: 404}
	site, err := db.GetSite(run.SiteID)
	if err != nil {
		t.Fatal(err)
	}
	anotherSite, err := db.CreateSite(site.ProjectID, "https://example.org", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSiteAIReadiness(seo.SiteAIReadiness{SiteID: anotherSite.ID, RunID: &runID, BaseURL: anotherSite.BaseURL}); err == nil {
		t.Fatal("site check accepted a run from another site")
	}
	for _, id := range []*int64{&other.ID, nil} {
		check.RunID = id
		if _, err = db.SaveSiteAIReadiness(check); err != nil {
			t.Fatal(err)
		}
	}
	for _, reeval := range []bool{false, true} {
		snap, err := LoadRunSnapshot(db, runID, reeval)
		if err != nil || snap.SiteAIReadiness != nil || len(snap.Issues) > 0 {
			t.Fatalf("missing check borrowed another observation: %+v (%v)", snap, err)
		}
	}
	runner := NewIssueRunner(db)
	if _, err := runner.RunWithOptions(context.Background(), runID, IssueRunOptions{RuleCodes: []string{extract.IssueCodeLLMSTxtMissing}}); err == nil {
		t.Fatal("explicit site retest needs run-bound evidence")
	}
	if _, err := runner.Run(context.Background(), other.ID+1); err == nil {
		t.Fatal("a missing run was treated as clean")
	}
	// An empty HTML sample still supports findings from actual site evidence.
	snap, err := LoadRunSnapshot(db, other.ID, false)
	if err != nil || len(snap.Issues) != 1 || snap.Issues[0].Code != extract.IssueCodeLLMSTxtMissing {
		t.Fatalf("site-only fallback = %+v, %v", snap, err)
	}
}

func TestCleanScopedAndLegacyEvaluationProvenance(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()
	ctx := context.Background()
	// The page is missing a title, but does have an HTML language.
	runner := NewIssueRunner(db)
	if _, err := runner.RunWithOptions(ctx, runID, IssueRunOptions{RuleCodes: []string{extract.IssueCodeHTMLLangMissing}}); err != nil {
		t.Fatal(err)
	}
	partial, err := LoadRunSnapshot(db, runID, false)
	if err != nil || len(partial.Issues) != 0 || partial.RuleVersion != "partial ("+extract.DefaultIssueRuleVersion+")" {
		t.Fatalf("unexpected scoped pass: %+v, %v", partial, err)
	}
	// A historical baseline that found nothing still carries its version.
	const old = "extraction-issues-v10"
	if _, err := db.ReplaceIssuesForRunVersionFamily(runID, extractionIssueRuleVersionPrefix, old, nil); err != nil {
		t.Fatal(err)
	}
	stored, err := LoadRunSnapshot(db, runID, false)
	if err != nil || len(stored.Issues) != 0 || stored.RuleVersion != old {
		t.Fatalf("clean report = %+v, %v", stored, err)
	}
	replay, err := LoadRunSnapshot(db, runID, true)
	if err != nil || len(replay.Issues) == 0 || replay.RuleVersion != extract.DefaultIssueRuleVersion {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	if _, err := db.Conn().Exec("DROP TABLE issue_evaluations"); err != nil {
		t.Fatal(err)
	}
	legacy, err := LoadRunSnapshot(db, runID, false)
	if err != nil || !slices.Equal(findingKeys(replay.Issues), findingKeys(legacy.Issues)) {
		t.Fatalf("legacy fallback = %+v, %v", legacy, err)
	}
}

func TestNarrowQueries(t *testing.T) {
	db, id := setupIssueRunnerDB(t)
	defer db.Close()
	for _, a := range []struct {
		path string
		code int
	}{{"z", 404}, {"a", 404}, {"a", 200}, {"b", 404}, {"c", 429}} {
		raw := "https://a.test/" + a.path
		if err := db.InsertAttempts([]storage.URLAttempt{{RunID: id, RawURL: raw, NormalizedURL: raw, AttemptNumber: 1, StatusCode: &a.code}}); err != nil {
			t.Fatal(err)
		}
	}
	raw := "https://a.test/deferred"
	if err := db.InsertAttempts([]storage.URLAttempt{{RunID: id, RawURL: raw, NormalizedURL: raw, AttemptNumber: 1, ErrorType: "rate_limited"}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"z", "b"} {
		_, err := db.Conn().Exec("INSERT INTO issues(run_id,url,category,issue_code,issue_title) VALUES(?,?,'SEO','missing_title','Title')", id, "https://a.test/"+path)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Neither query should read unrelated page payloads.
	if _, err := db.Conn().Exec("UPDATE saved_pages SET images_json='bad' WHERE run_id=?", id); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"404", "broken"} {
		got, err := QueryRun(db, QueryFilter{RunID: id, StatusFilter: status, Limit: 1})
		if err != nil || got.TotalMatched != 2 || len(got.Attempts) != 1 || got.Attempts[0].URL != "https://a.test/b" {
			t.Error(got, err)
		}
	}
	got, err := QueryRun(db, QueryFilter{RunID: id, Limit: 1, Severity: "warning", Category: "seo", IssueCode: "missing_title", URLContains: "A.TEST"})
	if err != nil || got.TotalMatched != 2 || len(got.Issues) != 1 || got.Issues[0].URL != "https://a.test/z" {
		t.Error(got, err)
	}
}

func TestNarrowRedirectQueries(t *testing.T) {
	db, id := setupIssueRunnerRun(t, "redirects")
	defer db.Close()
	const key = "https://a.test/b"
	hops := []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: key, StatusCode: 301, Termination: "redirect"}, {Sequence: 2, Parent: 1, Try: 1, RequestURL: key + "/", StatusCode: 200, Termination: "success"}}
	if err := db.InsertAttempts([]storage.URLAttempt{{RunID: id, NormalizedURL: key, RawURL: key, AttemptNumber: 1, StatusCode: new(200), Hops: hops, FinalURL: key + "/"}}); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"3xx", "301", "2xx", "200"} {
		got, err := QueryRun(db, QueryFilter{RunID: id, StatusFilter: status})
		want := 1
		if status == "2xx" || status == "200" {
			want = 2
		}
		if err != nil || got.TotalMatched != want || len(got.Attempts[0].Hops) != 2 || want == 2 && (got.Attempts[1].URL != key+"/" || got.Attempts[1].Redirected || len(got.Attempts[1].Hops) != 1) {
			t.Error(status, got, err)
		}
	}
}

func TestStoredControlFindings(t *testing.T) {
	db, id := setupIssueRunnerRun(t, "controls")
	defer db.Close()
	const key = "https://a.test/"
	p, err := extract.NewHTMLExtractor().Extract(t.Context(), key, []byte(`<html lang="en"><title>Form</title><main><h1>Form</h1><button></button><input><img srcset="/a 1x, /b 2x"></main>`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewCrawlStore(db).SavePage(t.Context(), crawl.PageRecord{RunID: id, RawURL: key, NormalizedURL: key, ContentType: "text/html", StatusCode: 200, Images: p.Images, Accessibility: p.Accessibility, IsInternal: true})
	if err != nil {
		t.Fatal(err)
	}
	runner := NewIssueRunner(db)
	if _, err := runner.Run(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"unnamed_button", "unlabelled_form_field", "missing_image_alt"} {
		for _, replay := range []bool{false, true} {
			r, err := QueryRun(db, QueryFilter{RunID: id, IssueCode: code, EvaluateInMemory: replay})
			if err != nil || r.TotalMatched != 1 {
				t.Error(code, r, err)
			}
		}
		if _, err := runner.RunWithOptions(t.Context(), id, IssueRunOptions{RuleCodes: []string{code}}); err != nil {
			t.Error(err)
		}
	}
}

// "Wait" says nothing about the page. It is neither broken nor a network error,
// and whether it can be indexed is not known.
func TestDeferredAddresses(t *testing.T) {
	db, id := setupIssueRunnerDB(t)
	defer db.Close()
	busy := 429
	for path, a := range map[string]storage.URLAttempt{"forwarded": {ErrorType: "rate_limited"}, "asked": {StatusCode: &busy, ErrorType: "client_error"}} {
		a.RunID, a.AttemptNumber = id, 1
		a.RawURL = "https://a.test/" + path
		a.NormalizedURL = a.RawURL
		if err := db.InsertAttempts([]storage.URLAttempt{a}); err != nil {
			t.Fatal(err)
		}
	}
	for status, want := range map[string]int{"broken": 0, "network": 0, "0": 0, "blocked": 1, "rate_limited": 1, "4xx": 1} {
		got, err := QueryRun(db, QueryFilter{RunID: id, StatusFilter: status, URLContains: "a.test"})
		if err != nil || got.TotalMatched != want {
			t.Errorf("%s: %d, want %d, %v", status, got.TotalMatched, want, err)
		}
	}
	attempts, err := db.ListAttempts(id)
	if err != nil {
		t.Fatal(err)
	}
	decisions, _, err := indexDocuments(nil, attempts, "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, d := range decisions {
		if strings.HasPrefix(d.URL, "https://a.test/") {
			seen++
			if d.Crawl != "unknown" {
				t.Errorf("%s: %s", d.URL, d.Crawl)
			}
		}
	}
	if seen != 2 {
		t.Errorf("%d decisions", seen)
	}
}
