package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestResumeMatchesUninterruptedCrawl(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	hits := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(requests) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.RequestURI)
		mu.Unlock()
		w.Header().Set("Cache-Control", "max-age=600")
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
			return
		case "/map.xml":
			fmt.Fprint(w, "<urlset><url><loc>/detached</loc></url></urlset>")
			return
		case "/llms.txt":
			fmt.Fprint(w, "# Fixture")
			return
		case "/old":
			http.Redirect(w, r, "/offer", 301)
			return
		case "/not-found":
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<html lang="en"><main><h1>%s</h1>`, r.URL.Path)
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<a href="/section">Browse</a><a href="/section">Section</a><a href="/old">Old</a><a href="/private">Blocked</a><a href="/skip">Skip</a>`)
		case "/section":
			fmt.Fprint(w, `<a href="/offer">Price</a><a href="/detail">Details</a><a href="/not-found">Missing</a>`)
		case "/detail":
			fmt.Fprint(w, `<a href="/section">Back</a>`)
		}
		fmt.Fprint(w, "</main></html>")
	}))
	defer server.Close()
	dir := t.TempDir()
	dbName := filepath.Join(dir, "evidence.db")
	cfg, inv, plan := filepath.Join(dir, "settings.json"), filepath.Join(dir, "inventory.json"), filepath.Join(dir, "render.json")
	put := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const config = `{"crawl":{"max_requests":32,"delay":0,"filters":{"exclude":[{"type":"path","pattern":"/skip"}]}}}`
	put(cfg, config)
	put(inv, `{"version":1,"routes":[{"url":"/section","family":"list","priority":1}]}`)
	put(plan, `{"version":1,"path_prefixes":["/"],"max_pages":2}`)
	call := func(args ...string) error {
		return run(append([]string{"--db", dbName, "--config", cfg, "crawl"}, args...))
	}
	start := []string{"run", server.URL + "/", "--depth", "3", "--revision", "demo", "--inventory", inv, "--sitemap", server.URL + "/map.xml", "--render-plan", plan}
	if err := call(start...); err != nil {
		t.Fatal(err)
	}
	want := hits()
	if err := call(append(start, "--pause-after", "1")...); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{inv, plan} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	db, err := storage.OpenReadOnly(dbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkPaused := func(n int) {
		t.Helper()
		r, err := db.GetRun(2)
		if err != nil || r == nil || r.State != "paused" || r.Attempted != n || r.Scheduled <= r.Attempted || r.PausedAt == nil {
			t.Fatalf("run = %+v, err=%v", r, err)
		}
		snap, err := adapter.LoadReportData(db, 2, adapter.ReportLoadOptions{})
		if err != nil || snap.Health.Overall != nil || snap.Run.CompletionReason != "paused" || snap.AIGEO.SiteCheck != nil {
			t.Fatalf("paused state %+v %+v %v", snap.Run, snap.Health, err)
		}
		if cp, err := db.LoadCheckpoint(2); err != nil || cp == nil {
			t.Fatalf("missing checkpoint %v", err)
		}
	}
	checkPaused(1)
	pausedHits := hits()
	put(cfg, strings.Replace(config, "32", "33", 1))
	if err := call("resume", "--run", "2"); err == nil || !strings.Contains(err.Error(), "different crawl settings") {
		t.Fatalf("configuration changed: %v", err)
	}
	put(cfg, config)
	for _, bad := range [][]string{{"--revision", "other"}, {"--delay", "1"}, {"--pause-after", "0"}, {"--render-worker", "missing.mjs"}, {"--inventory", inv}} {
		if err := call(append([]string{"resume", "--run", "2"}, bad...)...); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	checkPaused(1)
	if !slices.Equal(hits(), pausedHits) {
		t.Fatal("network activity during failed resume")
	}
	if err := call("resume", "--run", "2", "--revision", "demo", "--pause-after", "2"); err != nil {
		t.Fatal(err)
	}
	checkPaused(3)
	if err := call("resume", "--run", "2"); err != nil {
		t.Fatal(err)
	}
	if err := call("resume", "--run", "2"); err == nil {
		t.Fatal("resumed completed run")
	}
	got := hits()[len(want):]
	if !slices.Equal(want, got) || slices.Contains(got, "/private") || slices.Contains(got, "/skip") {
		t.Fatalf("traffic drift\nwant %v\n got %v", want, got)
	}
	if cp, err := db.LoadCheckpoint(2); err != nil || cp != nil {
		t.Fatalf("stale checkpoint %v", err)
	}
	a, err := adapter.LoadRunSnapshot(db, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := adapter.LoadRunSnapshot(db, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.State != "completed" || a.Scheduled != b.Scheduled || a.Attempted != b.Attempted || a.SavedPagesCount != b.SavedPagesCount || a.FailedAttempts != b.FailedAttempts || a.Discovered != b.Discovered || a.DepthReached != b.DepthReached || b.CompletionReason != "exhausted" || !reflect.DeepEqual(a.Dispositions, b.Dispositions) || !reflect.DeepEqual(a.Rendering, b.Rendering) || len(b.Rendering.Pages) != 2 || !reflect.DeepEqual(a.Discovery, b.Discovery) {
		t.Fatalf("resume differs from control: %v %v", a.Dispositions, b.Dispositions)
	}
	semanticHash := func(s report.RunSnapshot) [32]byte {
		var findings []string
		for _, i := range s.Issues {
			findings = append(findings, fmt.Sprintf("%s|%s|%s|%s", i.URL, i.Code, i.Severity, i.Details))
		}
		slices.Sort(findings)
		raw, err := json.Marshal([]any{s.Links, findings})
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(raw)
	}
	if semanticHash(a) != semanticHash(b) {
		t.Fatal("semantic graph or findings changed")
	}
	var first []byte
	for _, snapshot := range []report.RunSnapshot{a, b} {
		graph, err := adapter.AuditGraph(db, snapshot.RunID, snapshot)
		if err != nil || graph == nil || graph.Unreachable != 1 || graph.Bottlenecks != 1 || !graph.Incomplete {
			t.Fatalf("navigation evidence: %+v %v", graph, err)
		}
		encoded, err := json.Marshal(graph)
		if err != nil || first != nil && string(encoded) != string(first) {
			t.Fatal("graph observations changed after resuming")
		}
		first = encoded
		path, err := report.GraphPath(graph, server.URL+"/detail")
		if err != nil || path.Distance == nil || *path.Distance != 2 || path.Steps[0].Text != "Browse" || path.Steps[0].Position != 1 {
			t.Fatalf("wrong path: %+v %v", path, err)
		}
		for _, row := range graph.Rows {
			if strings.HasSuffix(row.URL, "/section") && (row.Anchors != 3 || row.Inbound != 2) {
				t.Fatalf("lost repeated anchor occurrences: %+v", row)
			}
		}
	}
	for _, format := range []string{"text", "markdown", "json"} {
		if err := run([]string{"--db", dbName, "query", "--run", "2", "--graph", "--to", server.URL + "/detail", "--format", format}); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range [][]string{{"--to", server.URL + "/detail"}, {"--graph", "--to", server.URL + "/detail", "--limit", "1"}, {"--graph", "--entities"}, {"--graph", "--to", "/relative"}} {
		if err := run(append([]string{"--db", dbName, "query", "--run", "2"}, flags...)); err == nil {
			t.Fatalf("bad graph flags accepted: %v", flags)
		}
	}
	if !slices.Equal(hits()[len(want):], want) {
		t.Fatal("graph query contacted fixture")
	}
	if a.ProviderPolicy == nil || b.ProviderPolicy == nil || len(a.ProviderPolicy.Decisions) != len(b.ProviderPolicy.Decisions) {
		t.Fatal("provider priorities not preserved")
	}
}

func TestResumeDoesNotResetRequestBudget(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<main><a href="/2">Two</a><a href="/3">Three</a></main>`)
	}))
	defer server.Close()
	dir := t.TempDir()
	dbName, cfg := filepath.Join(dir, "audit.db"), filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"crawl":{"max_requests":3,"delay":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) error {
		return run(append([]string{"--db", dbName, "--config", cfg, "crawl"}, args...))
	}
	if err := call("run", "--pause-after", "1", server.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if err := call("resume", "--run", "1"); err != nil {
		t.Fatal(err)
	}
	db, err := storage.OpenReadOnly(dbName)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := db.RunCoverage(1)
	mu.Lock()
	defer mu.Unlock()
	if err != nil || c.CompletionReason != "budget" || c.Dispositions[server.URL+"/3"] != "request_limit" || !slices.Equal(hits, []string{"/robots.txt", "/", "/2"}) {
		t.Fatalf("budget: %v %v %v", c, hits, err)
	}
}

func TestResumeFinalizationErrorKeepsCompletedPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/llms.txt":
			fmt.Fprint(w, "# fixture")
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<main><a href="/second">Next</a></main>`)
		}
	}))
	defer server.Close()
	name := filepath.Join(t.TempDir(), "audit.db")
	if err := run([]string{"--db", name, "crawl", "run", server.URL + "/", "--max-urls", "2", "--pause-after", "1", "--delay", "0"}); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := adapter.NewIssueRunner(db).Run(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec(`CREATE TRIGGER fail_policy BEFORE INSERT ON provider_policies BEGIN SELECT RAISE(ABORT, 'policy write failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", name, "crawl", "resume", "--run", "1"}); err == nil || !strings.Contains(err.Error(), "policy write failed") {
		t.Fatalf("lost finalization error %v", err)
	}
	r, err := db.GetRun(1)
	if err != nil || r.State != "paused" || r.CompletedAt != nil || r.SavedPages != 2 {
		t.Fatalf("run %+v %v", r, err)
	}
	snap, err := adapter.LoadRunSnapshot(db, 1, false)
	if err != nil || snap.CompletionReason != "paused" {
		t.Fatalf("completion reason: %v %v", snap.CompletionReason, err)
	}
	for _, i := range snap.Issues {
		if i.URL == server.URL+"/second" && i.Code == "missing_title" {
			if _, err := db.Conn().Exec("DROP TRIGGER fail_policy"); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"--db", name, "crawl", "resume", "--run", "1"}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("reported pre-pause issues after the final evaluation failed")
}
func TestDefaultPauseOnInterrupt(t *testing.T) {
	_, stop, pause := crawlContext(nil)
	defer stop()
	if pause == nil {
		t.Fatal("no pause handler")
	}
}
