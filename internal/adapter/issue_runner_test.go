package adapter

import (
	"context"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIssueRunnerRunReplacesVersionedIssues(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	runner := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{
		RuleVersion:              "test-rules-v1",
		ThinContentWordThreshold: 100,
	})

	result, err := runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result.RuleVersion != "test-rules-v1" {
		t.Fatalf("RuleVersion = %q, want test-rules-v1", result.RuleVersion)
	}
	if result.SavedPagesScanned != 2 {
		t.Fatalf("SavedPagesScanned = %d, want 2", result.SavedPagesScanned)
	}
	if result.IssuesFound != 6 || result.IssuesInserted != 6 {
		t.Fatalf("issues found/inserted = %d/%d, want 6/6", result.IssuesFound, result.IssuesInserted)
	}
	if result.SeverityCounts[seo.IssueWarning] != 6 {
		t.Errorf("warning count = %d, want 6", result.SeverityCounts[seo.IssueWarning])
	}
	if result.CategoryCounts[seo.IssueCategorySEO] != 5 || result.CategoryCounts[seo.IssueCategoryContent] != 1 {
		t.Errorf("category counts = %#v, want SEO=5 Content=1", result.CategoryCounts)
	}
	if result.CodeCounts["missing_title"] != 1 || result.CodeCounts["thin_content"] != 1 {
		t.Errorf("code counts = %#v", result.CodeCounts)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 6 {
		t.Fatalf("stored issues = %d, want 6", len(storedIssues))
	}

	result, err = runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if result.IssuesInserted != 6 {
		t.Fatalf("second IssuesInserted = %d, want 6", result.IssuesInserted)
	}
	storedIssues, err = db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues after rerun: %v", err)
	}
	if len(storedIssues) != 6 {
		t.Fatalf("stored issues after rerun = %d, want 6 (replace, not append)", len(storedIssues))
	}
}

func TestIssueRunnerRequiresStorage(t *testing.T) {
	_, err := (*IssueRunner)(nil).Run(context.Background(), 1)
	if err == nil {
		t.Fatal("Run returned nil error for nil runner")
	}

	_, err = NewIssueRunner(nil).Run(context.Background(), 1)
	if err == nil {
		t.Fatal("Run returned nil error for nil storage")
	}
}

func TestIssueRunnerDefaultsBlankRuleVersion(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	runner := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{
		RuleVersion:              "   ",
		ThinContentWordThreshold: 100,
	})

	result, err := runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.RuleVersion != extract.DefaultIssueRuleVersion {
		t.Fatalf("RuleVersion = %q, want default", result.RuleVersion)
	}
}

func TestIssueRunnerHonorsContextCancellation(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewIssueRunner(db).Run(ctx, runID)
	if err != context.Canceled {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

func setupIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatalf("OpenTemp: %v", err)
	}

	project, err := db.CreateProject("issues", "Issues", "")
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

	inserted, err := db.InsertPages([]storage.SavedPage{
		{
			RunID:         run.ID,
			RawURL:        "https://example.com/missing",
			NormalizedURL: "https://example.com/missing",
			StatusCode:    200,
			ContentType:   "text/html",
			RobotsMeta:    "noindex,nofollow",
			WordCount:     42,
			TextHash:      "hash",
			IsInternal:    true,
		},
		{
			RunID:           run.ID,
			RawURL:          "https://example.com/file.pdf",
			NormalizedURL:   "https://example.com/file.pdf",
			StatusCode:      200,
			ContentType:     "application/pdf",
			Title:           "PDF",
			MetaDescription: "PDF",
			H1:              "PDF",
			CanonicalURL:    "https://example.com/file.pdf",
			WordCount:       500,
			TextHash:        "hash",
			IsInternal:      true,
		},
	})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("InsertPages inserted = %d, want 2", inserted)
	}

	return db, run.ID
}
