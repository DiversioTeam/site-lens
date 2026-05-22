package storage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIntegration_FullLifecycle(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatalf("OpenTemp: %v", err)
	}
	defer db.Close()

	// ── Project ──────────────────────────────────────────────────
	proj, err := db.CreateProject("diversio", "Diversio Audit", "Test project")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if proj.Slug != "diversio" {
		t.Errorf("slug = %q, want %q", proj.Slug, "diversio")
	}

	// Get by slug
	proj2, err := db.GetProjectBySlug("diversio")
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
	site, err := db.CreateSite(proj.ID, "https://diversio.com", "diversio.com", "main")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if site.BaseDomain != "diversio.com" {
		t.Errorf("BaseDomain = %q, want %q", site.BaseDomain, "diversio.com")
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
		{RunID: run.ID, RawURL: "https://diversio.com", NormalizedURL: "https://diversio.com", AttemptNumber: 1, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 150},
		{RunID: run.ID, RawURL: "https://diversio.com/about", NormalizedURL: "https://diversio.com/about", AttemptNumber: 1, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 200},
		{RunID: run.ID, RawURL: "https://diversio.com/broken", NormalizedURL: "https://diversio.com/broken", AttemptNumber: 1, StatusCode: intPtr(404), ContentType: "text/html", ResponseTimeMs: 100},
		// DNS error attempt (no status code)
		{RunID: run.ID, RawURL: "https://dead.example.com", NormalizedURL: "https://dead.example.com", AttemptNumber: 1, ErrorType: "dns_not_found", ErrorMessage: "no such host"},
		// Duplicate attempt (same normalized URL, retry)
		{RunID: run.ID, RawURL: "https://diversio.com", NormalizedURL: "https://diversio.com", AttemptNumber: 2, StatusCode: intPtr(200), ContentType: "text/html", ResponseTimeMs: 120},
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
		{RunID: run.ID, RawURL: "https://diversio.com", NormalizedURL: "https://diversio.com", StatusCode: 200, Title: "Home", H2: []string{"Hero", "Features"}, H3: []string{"Nested"}, Depth: 0, IsInternal: true, WordCount: 500},
		{RunID: run.ID, RawURL: "https://diversio.com/about", NormalizedURL: "https://diversio.com/about", StatusCode: 200, Title: "About", Depth: 1, IsInternal: true, WordCount: 300},
		// Deliberately try to insert a duplicate (same normalized URL)
		{RunID: run.ID, RawURL: "https://www.diversio.com", NormalizedURL: "https://diversio.com", StatusCode: 200, Title: "Home (dup)", Depth: 0, IsInternal: true, WordCount: 500},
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
		{RunID: run.ID, SourceURL: "https://diversio.com", TargetURL: "https://diversio.com/about", AnchorText: "About", IsInternal: true, TargetDomain: "diversio.com", Placement: "navigation"},
		{RunID: run.ID, SourceURL: "https://diversio.com", TargetURL: "https://external.example/", AnchorText: "External", IsInternal: false, TargetDomain: "external.example", Placement: "body"},
		// Duplicate edge: same run/source/target/placement, different anchor text.
		{RunID: run.ID, SourceURL: "https://diversio.com", TargetURL: "https://diversio.com/about", AnchorText: "About again", IsInternal: true, TargetDomain: "diversio.com", Placement: "navigation"},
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
			Code:        "missing_title",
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
			Code:        "missing_h1",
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
	if len(storedIssues) != 1 || storedIssues[0].Code != "missing_h1" {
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
	checkpointData := map[string]interface{}{
		"seen":  []string{"https://diversio.com", "https://diversio.com/about"},
		"queue": []string{},
	}
	cpJSON, _ := json.Marshal(checkpointData)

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
