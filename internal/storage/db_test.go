package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestSQLiteTreatsPathAsLiteralFilename(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, folder := range []string{"private?review", "draft#2", "100%20complete", "café & tea"} {
		t.Run(folder, func(t *testing.T) {
			path := filepath.Join(folder, "sample?copy#1.db")
			db, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.CreateProject("example", folder, ""); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			ro, err := OpenReadOnly(filepath.Join(dir, path))
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			project, err := ro.GetProjectBySlug("example")
			if err != nil || project == nil || project.Name != folder {
				t.Fatalf("wrong database: %+v, %v", project, err)
			}
			if _, err := ro.CreateProject("unexpected", "Read only", ""); err == nil {
				t.Fatal("read-only connection allowed a write")
			}
		})
	}
	if _, err := os.Stat("private"); !os.IsNotExist(err) {
		t.Fatal("wrote outside the chosen directory")
	}
}

// testExtractionIssueRuleFamilyPrefix mirrors the production extraction issue
// family prefix so the atomic family-replace test reads like the real upgrade
// path engineers care about: older -> current inside one deterministic issue
// family.
//
// Keeping it as a named constant also makes the wildcard-validation test read
// like a policy check instead of a string puzzle.
const (
	testExtractionIssueRuleFamilyPrefix = "extraction-issues-v"
	testIssueCodeMissingTitle           = "missing_title"
	testIssueCodeMissingH1              = "missing_h1"
	testIssueCodeThinContent            = "thin_content"
)

func TestIntegration_FullLifecycle(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatalf("OpenTemp: %v", err)
	}
	defer db.Close()

	// ── Project ──────────────────────────────────────────────────
	proj, err := db.CreateProject("example", "Example Audit", "Test project")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if proj.Slug != "example" {
		t.Errorf("slug = %q, want %q", proj.Slug, "example")
	}

	// Get by slug
	proj2, err := db.GetProjectBySlug("example")
	if err != nil {
		t.Fatalf("GetProjectBySlug: %v", err)
	}
	if proj2.ID != proj.ID {
		t.Errorf("GetProjectBySlug returned wrong ID: %d vs %d", proj2.ID, proj.ID)
	}

	// List
	projects, err := db.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(projects) != 1 {
		t.Errorf("expected 1 project, got %d", len(projects))
	}

	// ── Site ─────────────────────────────────────────────────────
	site, err := db.CreateSite(proj.ID, "https://example.com", "example.com", "main")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if site.BaseDomain != "example.com" {
		t.Errorf("BaseDomain = %q, want %q", site.BaseDomain, "example.com")
	}

	sites, err := db.ListSites(proj.ID)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	if len(sites) != 1 {
		t.Errorf("expected 1 site, got %d", len(sites))
	}

	// ── Run Lifecycle ────────────────────────────────────────────
	cfg := &seo.RuntimeConfig{
		MaxDepth:        3,
		MaxURLs:         100,
		Delay:           1.0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         10,
		Retries:         3,
		RespectRobots:   true,
		Concurrency:     3,
	}
	cfgJSON, err := MarshalConfig(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig: %v", err)
	}

	run, err := db.CreateRun(site.ID, cfgJSON)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if run.State != "queued" {
		t.Errorf("initial state = %q, want queued", run.State)
	}

	// Transition: queued -> running
	run, err = db.TransitionRun(run.ID, "queued", "running")
	if err != nil {
		t.Fatalf("TransitionRun queued->running: %v", err)
	}
	if run.State != "running" {
		t.Errorf("state = %q, want running", run.State)
	}
	if run.StartedAt == nil {
		t.Error("started_at should be set")
	}

	// Transition: running -> paused
	run, err = db.TransitionRun(run.ID, "running", "paused")
	if err != nil {
		t.Fatalf("TransitionRun running->paused: %v", err)
	}
	if run.PausedAt == nil {
		t.Error("paused_at should be set")
	}

	// Transition: paused -> running (resume)
	run, err = db.TransitionRun(run.ID, "paused", "running")
	if err != nil {
		t.Fatalf("TransitionRun paused->running: %v", err)
	}
	if run.ResumedAt == nil {
		t.Error("resumed_at should be set")
	}

	// Invalid transition should fail
	_, err = db.TransitionRun(run.ID, "running", "queued")
	if err == nil {
		t.Error("expected error for running->queued transition")
	}

	// ── Attempts & Pages ─────────────────────────────────────────
	attempts := []URLAttempt{
		{RunID: run.ID, RawURL: "https://example.com", NormalizedURL: "https://example.com", AttemptNumber: 1, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 150},
		{RunID: run.ID, RawURL: "https://example.com/about", NormalizedURL: "https://example.com/about", AttemptNumber: 1, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 200},
		{RunID: run.ID, RawURL: "https://example.com/broken", NormalizedURL: "https://example.com/broken", AttemptNumber: 1, StatusCode: intPtr(404), ContentType: "text/html", ResponseTimeMs: 100},
		// DNS error attempt (no status code)
		{RunID: run.ID, RawURL: "https://dead.example.com", NormalizedURL: "https://dead.example.com", AttemptNumber: 1, ErrorType: "dns_not_found", ErrorMessage: "no such host"},
		// Duplicate attempt (same normalized URL, retry)
		{RunID: run.ID, RawURL: "https://example.com", NormalizedURL: "https://example.com", AttemptNumber: 2, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 120},
	}

	if err := db.InsertAttempts(attempts); err != nil {
		t.Fatalf("InsertAttempts: %v", err)
	}

	// Verify all 5 attempts stored
	storedAttempts, err := db.ListAttempts(run.ID)
	if err != nil {
		t.Fatalf("ListAttempts: %v", err)
	}
	if len(storedAttempts) != 5 {
		t.Errorf("expected 5 attempts, got %d", len(storedAttempts))
	}

	// Insert saved pages (only the successful ones)
	pages := []SavedPage{
		{RunID: run.ID, RawURL: "https://example.com", NormalizedURL: "https://example.com", StatusCode: 200, Title: "Home", H1: "Home Heading", H1Count: 1, H2: []string{"Hero", "Features"}, H3: []string{"Nested"}, Depth: 0, IsInternal: true, WordCount: 500},
		{RunID: run.ID, RawURL: "https://example.com/about", NormalizedURL: "https://example.com/about", StatusCode: 200, Title: "About", H1: "About Heading", H1Count: 1, Depth: 1, IsInternal: true, WordCount: 300},
		// Deliberately try to insert a duplicate (same normalized URL)
		{RunID: run.ID, RawURL: "https://www.example.com", NormalizedURL: "https://example.com", StatusCode: 200, Title: "Home (dup)", H1: "Duplicate Home Heading", H1Count: 1, Depth: 0, IsInternal: true, WordCount: 500},
	}

	inserted, err := db.InsertPages(pages)
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 2 {
		t.Errorf("expected 2 pages inserted, got %d (duplicate should be ignored)", inserted)
	}

	// Verify pages
	storedPages, err := db.ListPages(run.ID)
	if err != nil {
		t.Fatalf("ListPages: %v", err)
	}
	if len(storedPages) != 2 {
		t.Fatalf("expected 2 unique pages, got %d", len(storedPages))
	}

	// Verify the duplicate was NOT stored with its alternate title
	for _, p := range storedPages {
		if p.ID == 0 {
			t.Error("saved page ID should be loaded")
		}
		if p.Title == "Home (dup)" {
			t.Error("duplicate page with alternate title should not have been stored")
		}
		if p.Title == "Home" {
			if p.H1Count != 1 {
				t.Errorf("H1Count = %d, want 1", p.H1Count)
			}
			if len(p.H2) != 2 || p.H2[0] != "Hero" || p.H2[1] != "Features" {
				t.Errorf("H2 JSON round-trip = %#v", p.H2)
			}
			if len(p.H3) != 1 || p.H3[0] != "Nested" {
				t.Errorf("H3 JSON round-trip = %#v", p.H3)
			}
		}
	}

	// ── Links ─────────────────────────────────────────────────────
	links := []Link{
		{RunID: run.ID, SourceURL: "https://example.com", TargetURL: "https://example.com/about", AnchorText: "About", IsInternal: true, TargetDomain: "example.com", Placement: "navigation"},
		{RunID: run.ID, SourceURL: "https://example.com", TargetURL: "https://external.example/", AnchorText: "External", IsInternal: false, TargetDomain: "external.example", Placement: "body"},
		// Duplicate edge: same run/source/target/placement, different anchor text.
		{RunID: run.ID, SourceURL: "https://example.com", TargetURL: "https://example.com/about", AnchorText: "About again", IsInternal: true, TargetDomain: "example.com", Placement: "navigation"},
	}
	insertedLinks, err := db.InsertLinks(links)
	if err != nil {
		t.Fatalf("InsertLinks: %v", err)
	}
	if insertedLinks != 2 {
		t.Errorf("expected 2 links inserted, got %d", insertedLinks)
	}
	storedLinks, err := db.ListLinks(run.ID)
	if err != nil {
		t.Fatalf("ListLinks: %v", err)
	}
	if len(storedLinks) != 2 {
		t.Errorf("expected 2 links, got %d", len(storedLinks))
	}
	if len(storedLinks) > 0 && !storedLinks[0].IsInternal {
		t.Errorf("first link should be internal: %+v", storedLinks[0])
	}
	if len(storedLinks) > 0 {
		_, err = db.Conn().Exec(`UPDATE links SET target_status = 200, target_exists = 1 WHERE id = ?`, storedLinks[0].ID)
		if err != nil {
			t.Fatalf("update link hydration fields: %v", err)
		}
		hydratedLinks, err := db.ListLinks(run.ID)
		if err != nil {
			t.Fatalf("ListLinks hydrated: %v", err)
		}
		if hydratedLinks[0].TargetStatus == nil || *hydratedLinks[0].TargetStatus != 200 {
			t.Errorf("TargetStatus = %#v, want 200", hydratedLinks[0].TargetStatus)
		}
		if hydratedLinks[0].TargetExists == nil || !*hydratedLinks[0].TargetExists {
			t.Errorf("TargetExists = %#v, want true", hydratedLinks[0].TargetExists)
		}
	}

	// ── Issues ────────────────────────────────────────────────────
	pageID := storedPages[0].ID
	issues := []seo.DetectedIssue{
		{
			RunID:       run.ID,
			PageID:      &pageID,
			URL:         storedPages[0].NormalizedURL,
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        testIssueCodeMissingTitle,
			Title:       "Missing title tag",
			Details:     "title is empty",
			RuleVersion: "rules-v1",
		},
	}
	insertedIssues, err := db.ReplaceIssuesForRunVersion(run.ID, "rules-v1", issues)
	if err != nil {
		t.Fatalf("ReplaceIssuesForRunVersion: %v", err)
	}
	if insertedIssues != 1 {
		t.Errorf("insertedIssues = %d, want 1", insertedIssues)
	}
	storedIssues, err := db.ListIssues(run.ID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 1 {
		t.Fatalf("expected 1 issue, got %d", len(storedIssues))
	}
	if storedIssues[0].PageID == nil || *storedIssues[0].PageID != pageID {
		t.Errorf("issue PageID = %#v, want %d", storedIssues[0].PageID, pageID)
	}
	if storedIssues[0].Severity != seo.IssueWarning || storedIssues[0].Category != seo.IssueCategorySEO {
		t.Errorf("issue severity/category = %s/%s", storedIssues[0].Severity, storedIssues[0].Category)
	}

	replacement := []seo.DetectedIssue{
		{
			RunID:       run.ID,
			URL:         storedPages[1].NormalizedURL,
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        testIssueCodeMissingH1,
			Title:       "Missing H1",
			RuleVersion: "rules-v1",
		},
	}
	insertedIssues, err = db.ReplaceIssuesForRunVersion(run.ID, "rules-v1", replacement)
	if err != nil {
		t.Fatalf("ReplaceIssuesForRunVersion replacement: %v", err)
	}
	if insertedIssues != 1 {
		t.Errorf("replacement insertedIssues = %d, want 1", insertedIssues)
	}
	storedIssues, err = db.ListIssues(run.ID)
	if err != nil {
		t.Fatalf("ListIssues replacement: %v", err)
	}
	if len(storedIssues) != 1 || storedIssues[0].Code != testIssueCodeMissingH1 {
		t.Errorf("replacement issues = %#v, want one missing_h1", storedIssues)
	}

	// ── Attempt/page stats ───────────────────────────────────────
	attemptsCount, savedCount, unsavedCount, err := db.AttemptPageStats(run.ID)
	if err != nil {
		t.Fatalf("AttemptPageStats: %v", err)
	}
	if attemptsCount != 5 {
		t.Errorf("attemptsCount = %d, want 5", attemptsCount)
	}
	if savedCount != 2 {
		t.Errorf("savedCount = %d, want 2", savedCount)
	}
	if unsavedCount != 3 {
		t.Errorf("unsavedCount = %d, want 3 (5 attempts - 2 unique = 3 errors/retries)", unsavedCount)
	}

	// ── Metrics update ───────────────────────────────────────────
	checkpointData := struct {
		Seen  []string `json:"seen"`
		Queue []string `json:"queue"`
	}{
		Seen:  []string{"https://example.com", "https://example.com/about"},
		Queue: []string{},
	}
	cpJSON, err := json.Marshal(checkpointData)
	if err != nil {
		t.Fatalf("marshal checkpoint data: %v", err)
	}

	err = db.UpdateRunMetrics(run.ID, 5, 3, 5, 2, 2, 1, string(cpJSON))
	if err != nil {
		t.Fatalf("UpdateRunMetrics: %v", err)
	}

	// Verify metrics persisted
	run, err = db.GetRun(run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.Discovered != 5 {
		t.Errorf("discovered = %d, want 5", run.Discovered)
	}
	if run.Scheduled != 3 {
		t.Errorf("scheduled = %d, want 3", run.Scheduled)
	}
	if run.Attempted != 5 {
		t.Errorf("attempted = %d, want 5", run.Attempted)
	}
	if run.SavedPages != 2 {
		t.Errorf("saved_pages = %d, want 2", run.SavedPages)
	}
	if run.FailedAttempts != 2 {
		t.Errorf("failed_attempts = %d, want 2", run.FailedAttempts)
	}

	// ── Complete the run ─────────────────────────────────────────
	run, err = db.TransitionRun(run.ID, "running", "completed")
	if err != nil {
		t.Fatalf("TransitionRun running->completed: %v", err)
	}
	if run.State != "completed" {
		t.Errorf("state = %q, want completed", run.State)
	}
	if run.CompletedAt == nil {
		t.Error("completed_at should be set")
	}

	// List runs for the site
	runs, err := db.ListRuns(site.ID)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Errorf("expected 1 run, got %d", len(runs))
	}

	// ── Cleanup: CASCADE delete project removes everything ───────
	if err := db.DeleteProject(proj.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}

	// Verify cascade: no sites, runs, pages, or attempts remain
	t.Run("cascade_delete", func(t *testing.T) {
		sites, _ := db.ListSites(proj.ID)
		if len(sites) > 0 {
			t.Error("sites should be deleted")
		}

		p, _ := db.GetProject(proj.ID)
		if p != nil {
			t.Error("project should be deleted")
		}
	})
}

func TestSavedPage_LegacyHeadingTextRoundTrip(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	proj, err := db.CreateProject("legacy", "Legacy", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(proj.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}

	_, err = db.Conn().Exec(`
		INSERT INTO saved_pages (
			run_id, raw_url, normalized_url, status_code, h2, h3, is_internal, depth
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, run.ID, "https://example.com", "https://example.com", 200, "Legacy H2", "Legacy H3", 1, 0)
	if err != nil {
		t.Fatalf("insert legacy page: %v", err)
	}

	pages, err := db.ListPages(run.ID)
	if err != nil {
		t.Fatalf("ListPages: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("expected one page, got %d", len(pages))
	}
	if len(pages[0].H2) != 1 || pages[0].H2[0] != "Legacy H2" {
		t.Errorf("legacy H2 decoded as %#v", pages[0].H2)
	}
	if len(pages[0].H3) != 1 || pages[0].H3[0] != "Legacy H3" {
		t.Errorf("legacy H3 decoded as %#v", pages[0].H3)
	}
}

// TestOpen_MigratesLegacySavedPagesColumns proves the concrete failure mode we
// are protecting against:
//
//	old local DB file
//	  + new code that expects h1_count and content_signals_json
//	  -> should open cleanly and gain the missing additive columns
//
// The test builds a deliberately older `saved_pages` table shape first, then
// reopens it through storage.Open so migrate() has to do the backfill work.
func TestOpen_MigratesLegacySavedPagesColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	_, err = raw.Exec(`
		CREATE TABLE saved_pages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_id INTEGER NOT NULL,
			raw_url TEXT NOT NULL,
			normalized_url TEXT NOT NULL,
			canonical_url TEXT,
			status_code INTEGER NOT NULL,
			content_type TEXT,
			content_length INTEGER,
			title TEXT,
			meta_description TEXT,
			h1 TEXT,
			h2 TEXT,
			h3 TEXT,
			word_count INTEGER,
			lang TEXT,
			charset TEXT,
			viewport TEXT,
			robots_meta TEXT,
			meta_tags_json TEXT,
			og_tags_json TEXT,
			twitter_tags_json TEXT,
			json_ld_json TEXT,
			schema_org_json TEXT,
			analytics_json TEXT,
			images_json TEXT,
			hreflang_json TEXT,
			is_internal INTEGER NOT NULL DEFAULT 1,
			internal_links_count INTEGER NOT NULL DEFAULT 0,
			external_links_count INTEGER NOT NULL DEFAULT 0,
			text_hash TEXT,
			main_text TEXT,
			main_text_truncated INTEGER NOT NULL DEFAULT 0,
			depth INTEGER NOT NULL DEFAULT 0,
			response_time_ms INTEGER,
			js_rendered INTEGER NOT NULL DEFAULT 0,
			saved_at TEXT NOT NULL DEFAULT (datetime('now'))
		)
	`)
	if err != nil {
		raw.Close()
		t.Fatalf("create legacy saved_pages: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close legacy sqlite: %v", err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer db.Close()

	project, err := db.CreateProject("legacy-migrate", "Legacy Migrate", "")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	normalizedTokenHash := strings.Repeat("a", sha256.Size*2)
	_, err = db.InsertPages([]SavedPage{{
		RunID:              run.ID,
		RawURL:             "https://example.com",
		NormalizedURL:      "https://example.com",
		StatusCode:         200,
		ContentType:        "text/html",
		H1:                 "Heading",
		H1Count:            1,
		ContentSignalsJSON: `{"normalized_token_hash":"` + normalizedTokenHash + `","top_terms":[{"text":"hero","count":2}]}`,
		IsInternal:         true,
	}})
	if err != nil {
		t.Fatalf("InsertPages after migration: %v", err)
	}

	pages, err := db.ListPages(run.ID)
	if err != nil {
		t.Fatalf("ListPages after migration: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("len(pages) = %d, want 1", len(pages))
	}
	if pages[0].H1Count != 1 {
		t.Fatalf("H1Count = %d, want 1 after migration", pages[0].H1Count)
	}
	if pages[0].ContentSignalsJSON == "" {
		t.Fatal("ContentSignalsJSON should round-trip after migration")
	}
}

// TestReplaceIssuesForRunVersionFamily_IsAtomic protects the main reason the
// family-replace helper exists: a failed insert must not leave the run with the
// old family rows deleted and the new family rows missing.
func TestReplaceIssuesForRunVersionFamily_IsAtomic(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	project, err := db.CreateProject("atomic-issues", "Atomic Issues", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}

	seedRuleVersion := testExtractionIssueRuleFamilyPrefix + "1"
	replacementRuleVersion := testExtractionIssueRuleFamilyPrefix + "2"
	seed := []seo.DetectedIssue{{
		RunID:       run.ID,
		URL:         "https://example.com/original",
		Severity:    seo.IssueWarning,
		Category:    seo.IssueCategorySEO,
		Code:        testIssueCodeMissingTitle,
		Title:       "Missing title tag",
		RuleVersion: seedRuleVersion,
	}}
	_, err = db.ReplaceIssuesForRunVersion(run.ID, seedRuleVersion, seed)
	if err != nil {
		t.Fatalf("seed issues: %v", err)
	}

	_, err = db.ReplaceIssuesForRunVersionFamily(run.ID, testExtractionIssueRuleFamilyPrefix, replacementRuleVersion, []seo.DetectedIssue{{
		RunID:       run.ID,
		URL:         "https://example.com/bad",
		Severity:    seo.IssueWarning,
		Category:    seo.IssueCategorySEO,
		Title:       "Missing code",
		RuleVersion: replacementRuleVersion,
	}})
	if err == nil {
		t.Fatal("expected validation error for invalid replacement issue")
	}

	issues, err := db.ListIssues(run.ID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 1 || issues[0].RuleVersion != seedRuleVersion || issues[0].Code != testIssueCodeMissingTitle {
		t.Fatalf("issues after failed atomic replace = %#v, want original seeded issue", issues)
	}
}

func TestReplaceIssuesForRunVersionFamilyScope_ReplacesOnlyTargetedEvidence(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	project, err := db.CreateProject("scoped-issues", "Scoped Issues", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}

	oldVersion := testExtractionIssueRuleFamilyPrefix + "3"
	currentVersion := testExtractionIssueRuleFamilyPrefix + "4"
	seed := []seo.DetectedIssue{
		{
			RunID:       run.ID,
			URL:         "https://example.com/a",
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        testIssueCodeMissingH1,
			Title:       "Missing H1",
			RuleVersion: oldVersion,
		},
		{
			RunID:       run.ID,
			URL:         "https://example.com/b",
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        testIssueCodeMissingH1,
			Title:       "Missing H1",
			RuleVersion: oldVersion,
		},
		{
			RunID:       run.ID,
			URL:         "https://example.com/a",
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategoryContent,
			Code:        testIssueCodeThinContent,
			Title:       "Thin content",
			RuleVersion: oldVersion,
		},
	}
	if _, err := db.ReplaceIssuesForRunVersion(run.ID, oldVersion, seed); err != nil {
		t.Fatalf("seed issues: %v", err)
	}

	inserted, err := db.ReplaceIssuesForRunVersionFamilyScope(run.ID, testExtractionIssueRuleFamilyPrefix, currentVersion, IssueReplacementScope{
		IssueCodes: []string{testIssueCodeMissingH1},
		URLs:       []string{"https://example.com/a"},
	}, nil)
	if err != nil {
		t.Fatalf("ReplaceIssuesForRunVersionFamilyScope: %v", err)
	}
	if inserted != 0 {
		t.Fatalf("inserted = %d, want 0 when scoped rerun now passes", inserted)
	}

	issues, err := db.ListIssues(run.ID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("issues = %#v, want two untargeted old issues", issues)
	}
	for _, issue := range issues {
		if issue.Code == testIssueCodeMissingH1 && issue.URL == "https://example.com/a" {
			t.Fatalf("targeted stale issue should be removed: %#v", issues)
		}
	}
}

func TestIssueStorage_ValidatesRequiredFields(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.InsertIssues([]seo.DetectedIssue{{
		RunID:    1,
		URL:      "https://example.com",
		Severity: seo.IssueWarning,
		Category: seo.IssueCategorySEO,
		Title:    "Missing code",
	}})
	if err == nil || !strings.Contains(err.Error(), "issue code") {
		t.Fatalf("InsertIssues error = %v, want missing issue code validation", err)
	}

	_, err = db.ReplaceIssuesForRunVersion(1, " ", nil)
	if err == nil || !strings.Contains(err.Error(), "rule version") {
		t.Fatalf("ReplaceIssuesForRunVersion error = %v, want empty rule version validation", err)
	}

	_, err = db.ReplaceIssuesForRunVersionFamily(1, "extraction-issues-%", testExtractionIssueRuleFamilyPrefix+"2", nil)
	if err == nil || !strings.Contains(err.Error(), "wildcards") {
		t.Fatalf("ReplaceIssuesForRunVersionFamily error = %v, want wildcard prefix validation", err)
	}
}

func TestTransitionRun_InvalidStates(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	proj, err := db.CreateProject("test", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(proj.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}

	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}

	// Can't go from queued to completed
	_, err = db.TransitionRun(run.ID, "queued", "completed")
	if err == nil {
		t.Error("expected error for queued->completed")
	}

	// Must be in running state first
	_, err = db.TransitionRun(run.ID, "queued", "running")
	if err != nil {
		t.Fatal(err)
	}

	// Running -> stopping
	_, err = db.TransitionRun(run.ID, "running", "stopping")
	if err != nil {
		t.Fatal(err)
	}

	// Stopping -> stopped
	_, err = db.TransitionRun(run.ID, "stopping", "stopped")
	if err != nil {
		t.Fatal(err)
	}

	// Can't go from stopped back to running
	_, err = db.TransitionRun(run.ID, "stopped", "running")
	if err == nil {
		t.Error("expected error for stopped->running")
	}
}

func intPtr(i int) *int { return &i }

func TestPoolIntegrity(t *testing.T) {
	for _, memory := range []bool{true, false} {
		var db *DB
		var err error
		if memory {
			db, err = OpenTemp()
		} else {
			db, err = Open(filepath.Join(t.TempDir(), "pool.db"))
		}
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for range 2 {
			conn, err := db.conn.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			var enabled, count int
			if err := conn.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&enabled); err != nil || enabled != 1 {
				t.Error(memory, enabled, err)
			}
			if err := conn.QueryRowContext(t.Context(), "SELECT count(*) FROM issues").Scan(&count); err != nil {
				t.Error(memory, err)
			}
		}
	}
}
func TestRefuseForeignDatabase(t *testing.T) {
	for _, ddl := range []string{"CREATE TABLE bookmarks(url TEXT)", "CREATE TABLE projects(id INTEGER); CREATE TABLE runs(id INTEGER)", "PRAGMA application_id=1234;CREATE TABLE saved_pages(id INTEGER)"} {
		path := filepath.Join(t.TempDir(), "other.db")
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = raw.Exec(ddl); err != nil {
			t.Fatal(err)
		}
		raw.Close()
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, open := range []func(string) (*DB, error){OpenReadOnly, Open} {
			if db, err := open(path); err == nil {
				db.Close()
				t.Error("opened foreign file")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Error("changed foreign file", err)
			}
		}
	}
}
func TestSharedDatabaseWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, slug := range []string{"one", "two"} {
		go func() {
			<-start
			db, err := Open(path)
			if err == nil {
				defer db.Close()
				var ms int
				if err = db.Conn().QueryRow("PRAGMA busy_timeout").Scan(&ms); err == nil && ms < 1000 {
					err = fmt.Errorf("timeout %d", ms)
				}
				if err == nil {
					_, err = db.CreateProject(slug, slug, "")
				}
			}
			done <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
func TestStoppedWhenWriterDied(t *testing.T) {
	db, id := setupExtractionJSONRun(t)
	defer db.Close()
	if _, err := db.TransitionRun(id, "queued", "running"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec("UPDATE run_owners SET pid=2147483647 WHERE run_id=?", id); err != nil {
		t.Fatal(err)
	}
	r, err := db.GetRun(id)
	if err != nil || r.State != "stopped" {
		t.Fatal(r, err)
	}
}

// A release before application IDs that is still open keeps its first tables in
// the journal. It is a Site Lens database all the same.
func TestLegacyDatabaseInItsJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE saved_pages(id INTEGER PRIMARY KEY, run_id INTEGER, normalized_url TEXT, raw_url TEXT, status_code INTEGER, robots_meta TEXT, meta_tags_json TEXT, text_hash TEXT, js_rendered INTEGER)",
	} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	uri, err := sqliteFileURI(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDatabase(path, uri, false); err != nil {
		t.Fatal(err)
	}
}
