package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIndexingReportAndQueryUseSameRunEvidence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /closed\n")
		case "/manual.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Add("Link", `</guide>; rel="canonical"`)
			w.Header().Add("X-Robots-Tag", "NoIndex")
			fmt.Fprint(w, "PDF example")
		case "/moved":
			w.Header().Add("Link", `</wrong>; rel="canonical"`)
			http.Redirect(w, r, "/guide", 302)
		case "/guide":
			w.Header().Add("Link", `</guide>; rel="canonical"`)
			w.Header().Add("X-Robots-Tag", "Googlebot: unavailable_after: 2026-12-11")
			w.Header().Add("X-Robots-Tag", "Bingbot: max-snippet:12")
			fmt.Fprint(w, `<!doctype html><html><head><title>Sample guide</title>
			<link rel="canonical" href="javascript:test?token=private">
			<link rel="canonical" href="/guide"></head>
			<body>Public <span data-nosnippet>private passage</span></body></html>`)
		case "/conflict":
			w.Header().Add("Link", `</second>; rel="canonical"`)
			fmt.Fprint(w, `<!doctype html><html><head><link rel="canonical" href="/first"></head></html>`)
		case "/header":
			w.Header().Add("Link", `</header>; rel="canonical"`)
			fmt.Fprint(w, `<!doctype html><html><head><title>Header only</title></head></html>`)
		default:
			t.Errorf("unexpected fetch %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, runID := setupIssueRunnerRun(t, "indexing")
	defer db.Close()
	if _, err := db.Conn().Exec("UPDATE runs SET created_at = '2026-12-11 00:00:00' WHERE id = ?", runID); err != nil {
		t.Fatal(err)
	}
	seeds := []string{"/moved", "/conflict", "/header", "/manual.pdf", "/closed"}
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
	ctx := context.Background()
	if _, err := orch.Run(ctx, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIssueRunner(db).Run(ctx, runID); err != nil {
		t.Fatal(err)
	}
	for _, reeval := range []bool{false, true} {
		q, err := QueryRun(db, QueryFilter{RunID: runID, Indexing: true, EvaluateInMemory: reeval})
		if err != nil || q.TotalMatched != 6 || len(q.Indexing) != 6 {
			t.Fatalf("indexing result %+v (%v)", q, err)
		}
		data, err := LoadReportData(db, runID, ReportLoadOptions{EvaluateInMemory: reeval})
		if err != nil || !reflect.DeepEqual(data.Indexing, q.Indexing) {
			t.Fatalf("report and query disagree: %v, %+v", err, data.Indexing)
		}
		rows := map[string]seo.IndexingDecision{}
		for _, d := range q.Indexing {
			if d.AsOf != "2026-12-11T00:00:00Z" {
				t.Fatalf("wrong run time: %s", d.AsOf)
			}
			rows[strings.TrimPrefix(d.URL, server.URL)] = d
		}
		guide := rows["/guide"]
		if guide.Index != "unrestricted" || guide.Preview != "partial" || len(guide.Canonicals) != 3 ||
			guide.Canonicals[0].Error != "invalid_target" || guide.Canonicals[2].Source != "http" ||
			guide.Canonicals[2].URL != server.URL+"/guide" || len(guide.Exclusions) != 1 ||
			guide.Products[0].Index != "restricted" || guide.Products[2].Preview != "limited" {
			t.Fatalf("unexpected guide evidence: %+v", guide)
		}
		pdf := rows["/manual.pdf"]
		if pdf.Index != "restricted" || len(pdf.Canonicals) != 1 || pdf.Canonicals[0].URL != server.URL+"/guide" {
			t.Fatal(pdf)
		}
		if x := rows["/closed"]; x.Crawl != "blocked" || x.Index != "unknown" || x.Preview != "unknown" {
			t.Fatal(x)
		}
		if x := rows["/moved"]; x.Crawl != "moved" || x.Index != "unknown" || len(x.Canonicals) != 0 {
			t.Fatal(x)
		}
		for code, want := range map[string]string{extract.IssueCodeCanonicalInvalid: "/guide", extract.IssueCodeCanonicalConflict: "/conflict", extract.IssueCodeCanonicalMissing: ""} {
			findings, err := QueryRun(db, QueryFilter{RunID: runID, IssueCode: code, EvaluateInMemory: reeval})
			if err != nil || (want == "" && len(findings.Issues) != 0) || (want != "" && (len(findings.Issues) != 1 || findings.Issues[0].URL != server.URL+want)) {
				t.Fatalf("%s = %+v (%v)", code, findings, err)
			}
		}
		raw, err := json.Marshal(q)
		if err != nil || strings.Contains(string(raw), "token=private") || strings.Contains(string(raw), "private passage") {
			t.Fatalf("exposed private evidence: %s", raw)
		}
		if !strings.Contains(report.IndexingMarkdown(data.Indexing), "googlebot restricted") || !strings.Contains(string(report.IndexingHTML(data.Indexing)), "data-nosnippet") {
			t.Fatal("missing report details")
		}
	}
	filtered, err := QueryRun(db, QueryFilter{RunID: runID, Indexing: true, URLContains: "/guide", Limit: 1})
	if err != nil || filtered.TotalMatched != 1 || filtered.Indexing[0].URL != server.URL+"/guide" {
		t.Fatalf("filter=%+v, err=%v", filtered, err)
	}
}

func TestIndexingMissingHistoryRemainsUnknown(t *testing.T) {
	rows, err := IndexingDecisions([]storage.SavedPage{{
		NormalizedURL: "https://example.org/", ContentType: "text/html", StatusCode: 200,
		CanonicalURL: "https://example.org/", RobotsMeta: "nosnippet",
	}}, nil, "2026-12-11 00:00:00")
	if err != nil || len(rows) != 1 || rows[0].Index != "unknown" || rows[0].Preview != "restricted" || rows[0].Canonicals[0].Source != "legacy" {
		t.Fatalf("legacy evidence: %+v, %v", rows, err)
	}
}

func TestIndexingStorageRejectsUnknownFieldsAndReadsLegacySnapshots(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()
	if _, err := db.Conn().Exec(`UPDATE saved_pages SET indexing_json = '{"unknown":42}' WHERE run_id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ListPages(runID); err == nil || !strings.Contains(err.Error(), "indexing_json") {
		t.Fatalf("unrecognized indexing payload accepted: %v", err)
	}
	if _, err := db.Conn().Exec("ALTER TABLE saved_pages DROP COLUMN indexing_json"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListPages(runID)
	if err != nil || len(rows) != 2 || rows[0].Indexing != nil {
		t.Fatalf("legacy evidence unexpectedly present: %+v, %v", rows, err)
	}
}
