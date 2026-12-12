package adapter

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestProviderPolicyStoredReplay(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: GPTBot\nDisallow: /\n")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Robots-Tag", "googlebot: nosnippet")
		fmt.Fprint(w, `<html><head><meta name="bingbot" content="ai-training:disallow"></head><body>Guide</body></html>`)
	}))
	defer server.Close()
	dbPath := filepath.Join(t.TempDir(), "policy.db")
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("policy", "Policy", "")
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
	if _, err := db.Conn().Exec("UPDATE runs SET created_at='2026-12-11 00:00:00' WHERE id=?", run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := seo.RuntimeConfig{MaxURLs: 1, RespectRobots: true, FollowRedirects: true}
	s := crawl.NewScheduler(cfg, nil)
	url := server.URL + "/guide"
	if err := s.AddSeed(url, 0); err != nil {
		t.Fatal(err)
	}
	orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.DefaultFetcherConfig()), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	if _, err := orch.Run(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	obs := seo.ProviderPolicyConfig{PreviewDate: "2027-03-11", Intents: []seo.ProviderIntent{{Prefix: server.URL, Product: "chatgpt", Purpose: "training", Intent: "excluded"}}}
	if err := CaptureProviderPolicy(db, run.ID, s, []string{url}, obs); err != nil {
		t.Fatal(err)
	}
	stored, err := db.ProviderPolicy(run.ID)
	if err != nil || stored == nil {
		t.Fatalf("policy %v %v", stored, err)
	}
	if err := db.SaveProviderPolicy(run.ID, *stored); err == nil {
		t.Fatal("overwrote archived snapshot")
	}
	ro, err := storage.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	replay, err := LoadRunSnapshot(ro, run.ID, true)
	if err != nil || !reflect.DeepEqual(stored, replay.ProviderPolicy) || hits.Load() != 2 {
		t.Fatalf("read-only replay differs or issued network request %v, hits %d", err, hits.Load())
	}
	found := 0
	for _, d := range stored.Decisions {
		switch {
		case d.Product == "bing" && d.Purpose == "training" && d.PreviewState == "restricted" && d.State == "allowed":
			found++
		case d.Product == "google_search" && d.Purpose == "grounding" && d.State == "restricted" && d.Reason == "snippet_exclusion":
			found++
		case d.Product == "chatgpt" && d.Purpose == "training" && d.Verdict == "matches":
			found++
		}
	}
	if found != 3 {
		t.Fatalf("expected three particular results, got %d: %+v", found, stored.Decisions)
	}
	if !strings.Contains(report.ProviderPolicyMarkdown(stored), "snippet_exclusion") || !strings.Contains(string(report.ProviderPolicyHTML(stored)), "2027-03-11") {
		t.Fatal("missing policy rendering")
	}
}
