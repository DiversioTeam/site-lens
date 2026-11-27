package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestReportCompareQueryAndAnalyticsCommandsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}

	proj, err := db.CreateProject("demo-site", "Demo Site", "")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	site, err := db.CreateSite(proj.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	run1, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatalf("CreateRun 1: %v", err)
	}
	_ = db.SetRunState(run1.ID, "completed")
	status200 := 200
	status404 := 404
	if err := db.InsertAttempts([]storage.URLAttempt{
		{RunID: run1.ID, RawURL: "https://example.com/", NormalizedURL: "https://example.com/", AttemptNumber: 1, StatusCode: &status200, ContentType: "text/html"},
		{RunID: run1.ID, RawURL: "https://example.com/missing", NormalizedURL: "https://example.com/missing", AttemptNumber: 1, StatusCode: &status404, ContentType: "text/html"},
	}); err != nil {
		t.Fatalf("InsertAttempts run1: %v", err)
	}
	if _, err := db.InsertPages([]storage.SavedPage{{
		RunID:           run1.ID,
		RawURL:          "https://example.com/",
		NormalizedURL:   "https://example.com/",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "Example Home Page",
		MetaDescription: "Example site description for end to end CLI report test.",
		MainText:        "Hello [vc_row][vc_column] raw shortcode",
		WordCount:       120,
		TextHash:        "h1",
		IsInternal:      true,
	}}); err != nil {
		t.Fatalf("InsertPages run1: %v", err)
	}

	run2, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatalf("CreateRun 2: %v", err)
	}
	_ = db.SetRunState(run2.ID, "completed")
	if err := db.InsertAttempts([]storage.URLAttempt{
		{RunID: run2.ID, RawURL: "https://example.com/", NormalizedURL: "https://example.com/", AttemptNumber: 1, StatusCode: &status200, ContentType: "text/html"},
	}); err != nil {
		t.Fatalf("InsertAttempts run2: %v", err)
	}
	if _, err := db.InsertPages([]storage.SavedPage{{
		RunID:           run2.ID,
		RawURL:          "https://example.com/",
		NormalizedURL:   "https://example.com/",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "Example Home Page",
		MetaDescription: "Example site description for end to end CLI report test.",
		H1:              "Example Home",
		H1Count:         1,
		CanonicalURL:    "https://example.com/",
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		JSONLDJSON:      `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebSite\"}","valid":true}]`,
		MainText:        "Clean modern content without shortcodes.",
		WordCount:       450,
		TextHash:        "h2",
		IsInternal:      true,
	}}); err != nil {
		t.Fatalf("InsertPages run2: %v", err)
	}
	_ = db.Close()

	// Import an analytics snapshot via CLI.
	snapFile := filepath.Join(dir, "analytics.json")
	if err := os.WriteFile(snapFile, []byte(`{
		"source": "combined",
		"property_id": "sc-domain:example.com",
		"period_start": "2026-01-01",
		"period_end": "2026-01-31",
		"metrics": {
			"clicks": 500,
			"impressions": 12000,
			"views": 2400,
			"ai_referral_sessions": 95,
			"ai_referral_key_events": 2
		}
	}`), 0o644); err != nil {
		t.Fatalf("write analytics file: %v", err)
	}
	if err := run([]string{"--db", dbPath, "analytics", "import", "--site", "example.com", "--file", snapFile}); err != nil {
		t.Fatalf("analytics import: %v", err)
	}
	if err := run([]string{"--db", dbPath, "analytics", "summary", "--site", "example.com", "--format", "json", "--read-only"}); err != nil {
		t.Fatalf("analytics summary: %v", err)
	}

	// Generate full report package in read-only mode with automatic comparison.
	outDir := filepath.Join(dir, "pkg", "2026-06-01")
	if err := run([]string{"--db", dbPath, "report", "generate", "--run", "2", "--compare", "1", "--out", outDir, "--read-only", "--re-eval", "--update-current"}); err != nil {
		t.Fatalf("report generate package: %v", err)
	}
	for _, name := range []string{"report.json", "summary.md", "stakeholder.html", "technical.html", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("missing generated file %s: %v", name, err)
		}
	}

	// Stdout markdown & JSON modes.
	if err := run([]string{"--db", dbPath, "report", "generate", "--run", "1", "--format", "markdown", "--read-only", "--re-eval"}); err != nil {
		t.Fatalf("report generate markdown: %v", err)
	}
	if err := run([]string{"--db", dbPath, "compare", "--base", "1", "--target", "2", "--format", "json", "--read-only", "--re-eval"}); err != nil {
		t.Fatalf("compare json: %v", err)
	}
	if err := run([]string{"--db", dbPath, "query", "--run", "1", "--category", "AI/GEO", "--format", "json", "--read-only", "--re-eval"}); err != nil {
		t.Fatalf("query AI/GEO: %v", err)
	}
	if err := run([]string{"--db", dbPath, "query", "--run", "1", "--status", "4xx", "--format", "markdown", "--read-only"}); err != nil {
		t.Fatalf("query 4xx: %v", err)
	}
}
