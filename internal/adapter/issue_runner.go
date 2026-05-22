package adapter

import (
	"context"
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// IssueAnalysisResult summarizes one deterministic issue-rule run.
//
// The runner stores issues in SQLite, but callers still need a small typed
// summary for CLI output, admin UI status, and tests. Counts are derived from
// the issues generated before persistence, while IssuesInserted is the number
// of rows SQLite accepted after replacing the old rows for the same rule
// version.
type IssueAnalysisResult struct {
	RuleVersion       string
	SavedPagesScanned int
	IssuesFound       int
	IssuesInserted    int
	SeverityCounts    map[seo.IssueSeverity]int
	CategoryCounts    map[seo.IssueCategory]int
	CodeCounts        map[string]int
}

// IssueRunner maps stored saved-page facts into the deterministic issue-rule
// engine and writes the resulting report facts back to storage.
//
// It lives in adapter because it is boundary glue:
//
//	storage.SavedPage ──▶ extract.IssuePage ──▶ seo.DetectedIssue ──▶ storage
//
// Keeping this outside internal/crawl preserves the crawl boundary: crawling
// fetches and stores facts, but it does not import the concrete extractor or
// decide report issue semantics.
type IssueRunner struct {
	db     *storage.DB
	engine extract.IssueRuleEngine
}

// NewIssueRunner returns an issue runner with the default deterministic rule
// engine.
func NewIssueRunner(db *storage.DB) *IssueRunner {
	return NewIssueRunnerWithEngine(db, extract.NewIssueRuleEngine())
}

// NewIssueRunnerWithEngine returns an issue runner with a caller-supplied rule
// engine. Tests use this to set tiny thresholds or custom rule-version labels
// without changing production defaults.
func NewIssueRunnerWithEngine(db *storage.DB, engine extract.IssueRuleEngine) *IssueRunner {
	return &IssueRunner{db: db, engine: normalizeIssueEngine(engine)}
}

// Run refreshes deterministic issues for one crawl run.
//
// First principle: deterministic rule output is reproducible. Therefore Run
// replaces the issue rows for (run_id, rule_version) instead of appending new
// copies each time the command is executed.
//
// The whole workflow is intentionally boring and visible:
//
//	List saved pages ─▶ map to rule inputs ─▶ run rules ─▶ replace stored issues
//
// If any step fails, callers keep the crawl facts that already exist; only the
// issue refresh fails.
func (r *IssueRunner) Run(ctx context.Context, runID int64) (IssueAnalysisResult, error) {
	if r == nil || r.db == nil {
		return IssueAnalysisResult{}, fmt.Errorf("issue runner storage is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if runID <= 0 {
		return IssueAnalysisResult{}, fmt.Errorf("run id is required")
	}
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}

	pages, err := r.db.ListPages(runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("list saved pages for run %d: %w", runID, err)
	}
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}

	inputs := issuePagesFromSavedPages(pages)
	issues := r.engine.AnalyzePages(inputs)
	result := summarizeIssues(r.engine.RuleVersion, len(pages), issues)
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}

	inserted, err := r.db.ReplaceIssuesForRunVersion(runID, r.engine.RuleVersion, issues)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("replace issues for run %d: %w", runID, err)
	}
	result.IssuesInserted = inserted
	return result, nil
}

// normalizeIssueEngine applies production defaults at the boundary. This lets
// tests pass partial engines while keeping persisted issue rows versioned and
// thresholded consistently.
func normalizeIssueEngine(engine extract.IssueRuleEngine) extract.IssueRuleEngine {
	engine.RuleVersion = strings.TrimSpace(engine.RuleVersion)
	if engine.RuleVersion == "" {
		engine.RuleVersion = extract.DefaultIssueRuleVersion
	}
	if engine.ThinContentWordThreshold <= 0 {
		engine.ThinContentWordThreshold = extract.DefaultThinContentWordThreshold
	}
	return engine
}

// issuePagesFromSavedPages is the explicit storage-to-rules mapping.
//
// Keep this boring. If a rule needs a new stored fact, add it to IssuePage and
// map that field here instead of letting the rule engine import storage or read
// SQLite directly.
func issuePagesFromSavedPages(pages []storage.SavedPage) []extract.IssuePage {
	inputs := make([]extract.IssuePage, 0, len(pages))
	for _, page := range pages {
		inputs = append(inputs, extract.IssuePage{
			ID:              page.ID,
			RunID:           page.RunID,
			URL:             page.NormalizedURL,
			StatusCode:      page.StatusCode,
			ContentType:     page.ContentType,
			Title:           page.Title,
			MetaDescription: page.MetaDescription,
			H1:              page.H1,
			CanonicalURL:    page.CanonicalURL,
			RobotsMeta:      page.RobotsMeta,
			WordCount:       page.WordCount,
			TextHash:        page.TextHash,
		})
	}
	return inputs
}

// summarizeIssues builds the compact status payload used by the CLI, tests,
// and future admin UI. The detailed findings live in the issues table; this is
// only the run-level rollup humans see immediately after a refresh.
func summarizeIssues(ruleVersion string, savedPagesScanned int, issues []seo.DetectedIssue) IssueAnalysisResult {
	result := IssueAnalysisResult{
		RuleVersion:       ruleVersion,
		SavedPagesScanned: savedPagesScanned,
		IssuesFound:       len(issues),
		SeverityCounts:    make(map[seo.IssueSeverity]int),
		CategoryCounts:    make(map[seo.IssueCategory]int),
		CodeCounts:        make(map[string]int),
	}
	for _, issue := range issues {
		result.SeverityCounts[issue.Severity]++
		result.CategoryCounts[issue.Category]++
		result.CodeCounts[issue.Code]++
	}
	return result
}
