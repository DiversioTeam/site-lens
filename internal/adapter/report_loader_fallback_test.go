package adapter

import (
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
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
