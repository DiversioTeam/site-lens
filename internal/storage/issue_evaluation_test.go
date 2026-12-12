package storage

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIssueEvaluationMetadataIsAtomicAndAdditive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("metadata", "Metadata", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.org", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}

	const family = "test-v"
	issue := seo.DetectedIssue{
		RunID: run.ID, URL: site.BaseURL, Code: "test", Title: "Test", Category: seo.IssueCategorySEO, Severity: seo.IssueWarning,
	}
	if _, err := db.ReplaceIssuesForRunVersionFamily(run.ID, family, "test-v1", []seo.DetectedIssue{issue}); err != nil {
		t.Fatal(err)
	}
	// Roll back the findings and metadata if a new evaluation cannot be committed.
	if _, err := db.Conn().Exec(`CREATE TRIGGER fail_evaluation BEFORE INSERT ON issue_evaluations
		BEGIN SELECT RAISE(ABORT, 'simulated metadata failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReplaceIssuesForRunVersionFamily(run.ID, family, "test-v2", nil); err == nil {
		t.Fatal("replacement succeeded despite rejected metadata")
	}
	issues, err := db.ListIssues(run.ID)
	if err != nil || len(issues) != 1 || issues[0].RuleVersion != "test-v1" {
		t.Fatalf("issues after rollback = %+v, %v", issues, err)
	}
	got, err := db.ListIssueEvaluations(run.ID)
	if err != nil || !reflect.DeepEqual(got, []IssueEvaluation{{RuleVersion: "test-v1", Full: true}}) {
		t.Fatalf("metadata after rollback = %+v, %v", got, err)
	}

	// Simulate the pre-metadata schema. The read-only path must never migrate it.
	if _, err := db.Conn().Exec("DROP TABLE issue_evaluations"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if rows, err := ro.ListIssueEvaluations(run.ID); err != nil || len(rows) != 0 {
		t.Fatalf("read-only legacy metadata = %+v, %v", rows, err)
	}
	oldRows, err := ro.ListIssues(run.ID)
	if err != nil || !reflect.DeepEqual(issues, oldRows) {
		t.Fatalf("legacy issues = %+v, %v", oldRows, err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	oldRows, err = upgraded.ListIssues(run.ID)
	if err != nil || !reflect.DeepEqual(issues, oldRows) {
		t.Fatalf("migrated issues = %+v, %v", oldRows, err)
	}
	if _, err := upgraded.ReplaceIssuesForRunVersionFamily(run.ID, family, "test-v2", nil); err != nil {
		t.Fatal(err)
	}
	got, err = upgraded.ListIssueEvaluations(run.ID)
	if err != nil || !reflect.DeepEqual(got, []IssueEvaluation{{RuleVersion: "test-v2", Full: true}}) {
		t.Fatalf("clean evaluation after migration = %+v, %v", got, err)
	}
}
