package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestDemoProducesPrivateReplayAndIsolatedSummary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	dir := filepath.Join(t.TempDir(), "review?sample #1")
	out, err := captureStdout(t, func() error { return run([]string{"demo", "--out", dir}) })
	if err != nil {
		t.Fatal(err)
	}
	read := func(file string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("not a private demo directory: %v, %v", info, err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("demo wrote to normal home: %v, %v", entries, err)
	}
	body := string(read("private/stakeholder.html"))
	for _, bad := range []string{"Fixed — The page has no title", "pages fit on phones", "vs Run #", "#ZgotmplZ"} {
		if strings.Contains(body, bad) {
			t.Error(bad)
		}
	}
	if !strings.Contains(body, "The page now has a title.") {
		t.Error("missing title repair")
	}
	if !strings.Contains(out, fmt.Sprintf("%d findings in the report", strings.Count(body, "<tr>")-1)) || strings.Contains(body, "Findings 10") {
		t.Error(out)
	}
	db, err := storage.OpenReadOnly(filepath.Join(dir, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runs, err := db.ListRuns(1)
	if err != nil || len(runs) != 2 {
		t.Fatalf("demo runs: %+v, %v", runs, err)
	}
	var diff report.RunDiff
	if err := json.Unmarshal(read("diff.json"), &diff); err != nil {
		t.Fatal(err)
	}
	if diff.TotalIssuesDelta >= 0 || diff.OverallScoreDelta == nil || *diff.OverallScoreDelta <= 0 || diff.FindingCounts["introduced"] != 1 || strings.Contains(string(read("private/stakeholder.html")), "cannot be compared") {
		t.Fatalf("demo shows no improvement: %+v", diff)
	}
	if len(diff.FixedBrokenURLs) != 1 || !strings.HasSuffix(diff.FixedBrokenURLs[0], "/guide/") {
		t.Fatalf("missing guide repair: %+v", diff.FixedBrokenURLs)
	}
	for _, file := range []string{"private/technical.html", "private/stakeholder.html", "private/manifest.json", "private/report.json", "private/summary.md"} {
		if len(read(file)) == 0 {
			t.Errorf("empty report %s", file)
		}
	}
	for _, file := range []string{"summary/index.html", "summary/summary.json", "summary/summary.md"} {
		text := string(read(file))
		for _, marker := range []string{"127.0.0.1", "synthetic-private-marker", "Workshop handbook"} {
			if strings.Contains(text, marker) {
				t.Errorf("%s leaked %q", file, marker)
			}
		}
	}
}

func TestDemoRejectsExistingOutputOrExternalInputs(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "demo.db")
	if err := os.WriteFile(sentinel, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	newDir := filepath.Join(dir, "new")
	for _, args := range [][]string{
		{"demo", "--out", dir},
		{"demo", "--out", newDir, "--db", sentinel},
		{"--config", sentinel, "demo", "--out", newDir},
		{"demo", "--out", newDir, "https://example.org/"},
		{"demo", "--out", newDir, "--out", dir},
		{"demo", "--out"},
	} {
		if err := run(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "existing" {
		t.Fatalf("existing file modified: %q, %v", b, err)
	}
	if _, err := os.Stat(newDir); !os.IsNotExist(err) {
		t.Fatal("invalid input created output")
	}
}

func TestResumeAndIssueMessages(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := run([]string{"demo", "--out", "review"}); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join("review", "demo.db")
	err := run([]string{"--db", db, "crawl", "resume", "--run", "6"})
	if err == nil || !strings.Contains(err.Error(), db) || !strings.Contains(err.Error(), "no run 6") {
		t.Error(err)
	}
	out, err := captureStdout(t, func() error {
		return run([]string{"--db", db, "crawl", "issues", "--run", "2", "--rule", "thin_content"})
	})
	if err != nil || strings.Contains(out, "Rows inserted") || !strings.Contains(out, "Issues found") {
		t.Error(err, out)
	}
}
