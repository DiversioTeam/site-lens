package adapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestStoredEntityReviewAndReadOnlyReplay(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			http.NotFound(w, r)
		case "/plans/":
			fmt.Fprint(w, `<!doctype html><html lang="en"><head>
			<title>Standard pricing plan</title>
			<script type="application/ld+json">{malformed</script>
			<script type="application/ld+json">
			{"@context":"https://schema.org","@type":"Offer","@id":"#plan","name":"Basic","price":8,"priceCurrency":"CAD","unitText":"per month"}
			</script></head><body><main><p>Basic costs CAD 18 per month.</p><p hidden>Basic costs CAD 8 per month.</p></main></body></html>`)
		case "/other/":
			fmt.Fprint(w, `<!doctype html><html lang="en"><head><script type="application/ld+json">{}</script></head>
			<body><div itemscope itemtype="https://schema.org/Product"></div><div property="schema:name">Example</div></body></html>`)
		default:
			t.Errorf("unexpected URL %s", r.URL)
		}
	}))
	defer server.Close()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("review", "Entity audit", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, server.URL, server.Listener.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := seo.RuntimeConfig{SeedURL: server.URL + "/plans/", MaxURLs: 2, RespectRobots: true, FollowRedirects: true,
		EntityProfiles: []seo.EntityProfile{{Type: "offer", Prefix: "/plans/", Required: []string{"availability", "price"}}},
	}
	raw, err := storage.MarshalConfig(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, raw)
	if err != nil {
		t.Fatal(err)
	}
	s := crawl.NewScheduler(cfg, nil)
	for _, path := range []string{"/plans/", "/other/"} {
		if err := s.AddSeed(server.URL+path, 0); err != nil {
			t.Fatal(err)
		}
	}
	orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.DefaultFetcherConfig()), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	if _, err := orch.Run(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if _, err := NewIssueRunner(db).Run(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	before, err := db.ListIssues(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := storage.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var prior *seo.EntityAudit
	for _, replay := range []bool{false, true} {
		r, err := LoadReportData(ro, run.ID, ReportLoadOptions{EvaluateInMemory: replay})
		if err != nil || r.Entities == nil {
			t.Fatalf("report %v, err=%v", r.Entities, err)
		}
		c := r.Entities.Coverage
		if c.Pages != 2 || c.Typed != 1 || c.Invalid != 1 || c.Visible != 2 || c.MarkupObserved != 2 || c.Microdata != 1 || c.RDFa != 1 || c.Review != 1 || c.VisibleConflicts != 1 {
			t.Fatalf("coverage %+v", c)
		}
		if prior != nil && !reflect.DeepEqual(prior, r.Entities) {
			t.Fatal("replay changed entity interpretation")
		}
		prior = r.Entities
		q, err := QueryRun(ro, QueryFilter{RunID: run.ID, Entities: true, URLContains: "/plans/", Limit: 1, EvaluateInMemory: replay})
		if err != nil || q.TotalMatched != 1 || q.Entities.Coverage.Pages != 1 {
			t.Fatalf("filtered query %+v, %v", q, err)
		}
		var owner, conflict bool
		for _, f := range q.Entities.Pages[0].Findings {
			if f.Layer == "owner" && strings.Contains(f.Field, "availability") {
				owner = true
			}
			if f.Code == "visible_conflict" && f.Field == "price" && f.Value == "8" && f.Visible != nil && f.Visible.Text == "Basic costs CAD 18 per month." {
				conflict = true
			}
		}
		if !owner || !conflict {
			t.Fatalf("missing comparisons: %+v", q.Entities.Pages[0])
		}
		for _, v := range []string{report.EntitiesMarkdown(r.Entities), string(report.EntitiesHTML(r.Entities))} {
			if !strings.Contains(v, "CAD 18") || !strings.Contains(v, "visible_conflict") {
				t.Fatalf("review omitted comparison: %s", v)
			}
		}
	}
	after, err := db.ListIssues(run.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("entity review changed stored findings")
	}
	if _, err := db.Conn().Exec("DROP TABLE page_passages"); err != nil {
		t.Fatal(err)
	}
	legacy, err := LoadRunSnapshot(ro, run.ID, false)
	if err != nil || legacy.Entities == nil || legacy.Entities.Coverage.Visible != 0 || legacy.Entities.Coverage.Typed != 1 || legacy.Entities.Coverage.VisibleConflicts != 0 {
		t.Fatalf("legacy evidence %+v, %v", legacy.Entities, err)
	}
	for _, page := range legacy.Entities.Pages {
		for _, finding := range page.Findings {
			if finding.Code == "visible_conflict" || finding.Visible != nil {
				t.Fatal("legacy snapshot invented visible evidence")
			}
		}
	}
}
