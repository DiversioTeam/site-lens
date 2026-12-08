package adapter

import (
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLoadRunSnapshotFallbackAppliesRunReferenceYear(t *testing.T) {
	db, runID := setupIssueRunnerRun(t, "stale-year-fallback")
	defer db.Close()

	// Pin the run creation timestamp to 2026 so the test is completely
	// deterministic regardless of wall-clock time.
	if _, err := db.Conn().Exec(`UPDATE runs SET created_at = ? WHERE id = ?`, "2026-01-01 00:00:00", runID); err != nil {
		t.Fatalf("set run created_at: %v", err)
	}

	page := contentSignalSavedPage(
		runID,
		"https://example.com/recruiting-guide",
		"Recruiting Strategy (2024 Guide) | Example",
		"A practical recruiting handbook with updated hiring benchmarks and checklists.",
		testSHA256Hex("a"),
		650,
		"text-hash-recruiting-guide",
	)
	if _, err := db.InsertPages([]storage.SavedPage{page}); err != nil {
		t.Fatalf("InsertPages: %v", err)
	}

	inMemorySnap, err := LoadRunSnapshot(db, runID, true)
	if err != nil {
		t.Fatalf("LoadRunSnapshot(evaluateInMemory=true): %v", err)
	}

	// With zero stored issues, evaluateInMemory=false takes the automatic
	// read-only fallback path and must initialize ReferenceYear identically.
	fallbackSnap, err := LoadRunSnapshot(db, runID, false)
	if err != nil {
		t.Fatalf("LoadRunSnapshot(evaluateInMemory=false): %v", err)
	}

	inMemoryCounts := make(map[string]int)
	for _, iss := range inMemorySnap.Issues {
		inMemoryCounts[iss.Code]++
	}
	fallbackCounts := make(map[string]int)
	for _, iss := range fallbackSnap.Issues {
		fallbackCounts[iss.Code]++
	}

	if inMemoryCounts[extract.IssueCodeStaleYearInTitle] != 1 {
		t.Fatalf("evaluateInMemory=true emitted %d %s issues, want 1 (all codes: %#v)",
			inMemoryCounts[extract.IssueCodeStaleYearInTitle], extract.IssueCodeStaleYearInTitle, inMemoryCounts)
	}
	if fallbackCounts[extract.IssueCodeStaleYearInTitle] != 1 {
		t.Fatalf("evaluateInMemory=false fallback emitted %d %s issues, want 1 (all codes: %#v)",
			fallbackCounts[extract.IssueCodeStaleYearInTitle], extract.IssueCodeStaleYearInTitle, fallbackCounts)
	}
}

func TestLoadReportDataPreservesStoredRuleVersionProvenance(t *testing.T) {
	db, runID := setupIssueRunnerRun(t, "rule-version-provenance")
	defer db.Close()

	page := contentSignalSavedPage(
		runID,
		"https://example.com/template-leak",
		"%%title%% | Example",
		"A page with an unrendered title placeholder stored before v11 existed.",
		testSHA256Hex("b"),
		650,
		"text-hash-template-leak",
	)
	if _, err := db.InsertPages([]storage.SavedPage{page}); err != nil {
		t.Fatalf("InsertPages: %v", err)
	}

	const legacyRuleVersion = "extraction-issues-v10"
	if _, err := db.ReplaceIssuesForRunVersion(runID, legacyRuleVersion, []seo.DetectedIssue{
		{
			RunID:       runID,
			URL:         page.NormalizedURL,
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        extract.IssueCodeMissingMetaDescription,
			Title:       "Missing meta description",
			RuleVersion: legacyRuleVersion,
		},
	}); err != nil {
		t.Fatalf("seed legacy v10 issue: %v", err)
	}

	// Default report reads stored v10 findings and must preserve v10 provenance
	// rather than claiming v11 ran.
	storedReport, err := LoadReportData(db, runID, ReportLoadOptions{EvaluateInMemory: false})
	if err != nil {
		t.Fatalf("LoadReportData(EvaluateInMemory=false): %v", err)
	}
	if storedReport.Provenance.RuleVersion != legacyRuleVersion {
		t.Fatalf("stored report RuleVersion = %q, want %q", storedReport.Provenance.RuleVersion, legacyRuleVersion)
	}
	for _, g := range storedReport.IssueGroups {
		if g.Code == extract.IssueCodeTemplateVariableLeak {
			t.Fatalf("stored v10 report should not invent %s findings", extract.IssueCodeTemplateVariableLeak)
		}
	}

	// Explicit --re-eval runs current v11 rules and reports v11 provenance + the leak.
	reEvalReport, err := LoadReportData(db, runID, ReportLoadOptions{EvaluateInMemory: true})
	if err != nil {
		t.Fatalf("LoadReportData(EvaluateInMemory=true): %v", err)
	}
	if reEvalReport.Provenance.RuleVersion != extract.DefaultIssueRuleVersion {
		t.Fatalf("re-eval report RuleVersion = %q, want %q", reEvalReport.Provenance.RuleVersion, extract.DefaultIssueRuleVersion)
	}
	foundLeak := false
	for _, g := range reEvalReport.IssueGroups {
		if g.Code == extract.IssueCodeTemplateVariableLeak {
			foundLeak = true
			break
		}
	}
	if !foundLeak {
		t.Fatalf("re-eval v11 report missing %s finding", extract.IssueCodeTemplateVariableLeak)
	}

	// Mixed stored rule versions (e.g. after a scoped rerun) must be surfaced explicitly.
	if _, err := db.ReplaceIssuesForRunVersion(runID, "custom-check-v1", []seo.DetectedIssue{
		{
			RunID:       runID,
			URL:         page.NormalizedURL,
			Severity:    seo.IssueInfo,
			Category:    seo.IssueCategoryTechnical,
			Code:        "custom_check",
			Title:       "Custom check",
			RuleVersion: "custom-check-v1",
		},
	}); err != nil {
		t.Fatalf("seed second rule version: %v", err)
	}
	mixedReport, err := LoadReportData(db, runID, ReportLoadOptions{EvaluateInMemory: false})
	if err != nil {
		t.Fatalf("LoadReportData(mixed): %v", err)
	}
	wantMixed := "mixed (custom-check-v1, extraction-issues-v10)"
	if mixedReport.Provenance.RuleVersion != wantMixed {
		t.Fatalf("mixed report RuleVersion = %q, want %q", mixedReport.Provenance.RuleVersion, wantMixed)
	}
}
