package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/schedule"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestScheduleCLIRestrictsExecutionAndKeepsPriorCrawls(t *testing.T) {
	tmp := t.TempDir()
	root, file, dbPath := filepath.Join(tmp, "state"), filepath.Join(tmp, "plan.json"), filepath.Join(tmp, "manual.db")
	var external, requests, forbidden, home atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { external.Add(1) }))
	defer other.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			forbidden.Add(1)
		}
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
		case "/llms.txt":
			fmt.Fprint(w, "# Fixture")
		case "/":
			count := home.Add(1)
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Set-Cookie", "test=secret")
			fmt.Fprintf(w, `<html lang="en"><title>Sample %d</title><main><a href="/private">Hidden</a><a href="%s/not-allowed">Offsite</a><a href="/docs">Guide</a></main></html>`, count, other.URL)
		case "/docs":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html lang="en"><title>Guide</title><main>Example</main></html>`)
		default:
			forbidden.Add(1)
		}
	}))
	defer site.Close()
	now := time.Date(2026, 2, 14, 12, 0, 0, 0, time.UTC)
	p := schedule.Plan{Version: 1, ID: "test", URL: site.URL + "/", EveryMinutes: 60, StartAt: now.Format(time.RFC3339), Missed: "latest", Retain: 1, MaxURLs: 3, MaxRequests: 10, MaxDepth: 1, MaxBytes: 1 << 20, MaxDurationSeconds: 60, DelaySeconds: 0}
	raw, _ := json.Marshal(p)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--file", file, "--dir", root, "--once"}
	flags := map[string]string{"db": dbPath}
	invoke := func(extra ...string) error {
		return scheduleCommand(t.Context(), append(args, extra...), flags, func() time.Time { return now })
	}
	if err := run(append([]string{"--db", dbPath, "schedule"}, append(args, "--dry-run", "--at", p.StartAt)...)); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("preview sent requests")
	}
	for _, name := range []string{root, dbPath} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("preview created state")
		}
	}
	for _, invalid := range [][]string{{"--at", p.StartAt}, {"--foreground"}, {"--workers", "2"}, {"--render-worker", "example.mjs"}, {"--once"}} {
		if err := invoke(invalid...); err == nil {
			t.Fatalf("accepted schedule flags %v", invalid)
		}
	}
	flags["config"] = "unused-config.json"
	if err := invoke(); err == nil {
		t.Fatal("accepted unrestricted config")
	}
	delete(flags, "config")
	if requests.Load() != 0 {
		t.Fatal("invalid flags sent requests")
	}
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	preserved, err := db.CreateProject("unrelated", "Untouched", "")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := invoke(); err != nil {
		t.Fatal(err)
	}
	if err := invoke(); err != nil {
		t.Fatal(err)
	}
	if home.Load() != 1 {
		t.Fatal("immediate call duplicated the slot")
	}
	now = now.Add(time.Hour)
	if err := invoke(); err != nil {
		t.Fatal(err)
	}
	if home.Load() != 2 || external.Load() != 0 || forbidden.Load() != 0 || requests.Load() != 8 {
		t.Fatalf("unexpected requests: home=%d total=%d external=%d forbidden=%d", home.Load(), requests.Load(), external.Load(), forbidden.Load())
	}
	check := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, p.ID, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if _, err := os.Stat(filepath.Join(root, p.ID, "slot-000000000000")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired report still exists")
	}
	var output report.ReportData
	if err := json.Unmarshal([]byte(check("slot-000000000001/report.json")), &output); err != nil {
		t.Fatal(err)
	}
	if output.Run.ID != 2 || output.Diff == nil || output.Diff.BaseRunID != 1 || output.Coverage.SavedHTMLPages != 2 || output.Coverage.DispositionCounts["blocked"] != 1 {
		t.Fatalf("incorrect scheduled comparison %+v", output.Run)
	}
	if strings.Contains(check("state.json"), "secret") || strings.Contains(check("slot-000000000001/report.json"), "test=secret") {
		t.Fatal("stored a cookie in schedule outputs")
	}
	db, err = storage.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := db.GetRun(1)
	if err != nil || first == nil || first.State != "completed" || first.SavedPages != 2 {
		t.Fatal("retention changed original crawl evidence")
	}
	pr, err := db.GetProjectBySlug("unrelated")
	if err != nil || pr == nil || pr.ID != preserved.ID {
		t.Fatal("modified unrelated project")
	}
}

func TestScheduleAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	job := schedule.Job{Output: filepath.Join(t.TempDir(), "none"), Database: filepath.Join(t.TempDir(), "none.db")}
	if _, err := executeScheduled(ctx, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
	if _, err := os.Stat(job.Database); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled schedule opened database")
	}
}
