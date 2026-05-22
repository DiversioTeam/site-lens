package storage

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// InsertIssues batch-inserts detected issues for a run.
//
// Use this when the caller intentionally wants to append findings. For
// deterministic rule reruns, prefer ReplaceIssuesForRunVersion so repeated runs
// of the same rule version do not duplicate report rows.
func (db *DB) InsertIssues(issues []seo.DetectedIssue) (int, error) {
	if len(issues) == 0 {
		return 0, nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO issues (
			run_id, page_id, url, severity, category,
			issue_code, issue_title, details, rule_version
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for i := range issues {
		issue := &issues[i]
		if err := validateIssueForInsert(issue); err != nil {
			return inserted, err
		}
		result, err := stmt.Exec(
			issue.RunID, issue.PageID, issue.URL, string(issue.Severity), string(issue.Category),
			issue.Code, issue.Title, nullStr(issue.Details), nullStr(issue.RuleVersion),
		)
		if err != nil {
			return inserted, fmt.Errorf("insert issue %q for %q: %w", issue.Code, issue.URL, err)
		}
		n, _ := result.RowsAffected()
		if n > 0 {
			inserted++
		}
	}

	if err := tx.Commit(); err != nil {
		return inserted, err
	}
	return inserted, nil
}

// ReplaceIssuesForRunVersion deletes existing issues for the same run/rule
// version and inserts the provided issue set in a single transaction.
//
// First principle: deterministic rules are reproducible. Re-running the same
// rule version should replace its previous output, not append duplicate rows.
// Keeping the operation in one transaction means reports never see a half-
// deleted / half-inserted issue set.
func (db *DB) ReplaceIssuesForRunVersion(runID int64, ruleVersion string, issues []seo.DetectedIssue) (int, error) {
	if runID <= 0 {
		return 0, fmt.Errorf("run id is required")
	}
	ruleVersion = strings.TrimSpace(ruleVersion)
	if ruleVersion == "" {
		return 0, fmt.Errorf("rule version is required")
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') = ?`, runID, ruleVersion); err != nil {
		return 0, fmt.Errorf("delete existing issues: %w", err)
	}

	if len(issues) == 0 {
		if err := tx.Commit(); err != nil {
			return 0, err
		}
		return 0, nil
	}

	stmt, err := tx.Prepare(`
		INSERT INTO issues (
			run_id, page_id, url, severity, category,
			issue_code, issue_title, details, rule_version
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for i := range issues {
		issue := &issues[i]
		if issue.RunID != runID {
			return inserted, fmt.Errorf("issue %q has run_id %d, want %d", issue.Code, issue.RunID, runID)
		}
		issue.RuleVersion = strings.TrimSpace(issue.RuleVersion)
		if issue.RuleVersion == "" {
			issue.RuleVersion = ruleVersion
		}
		if issue.RuleVersion != ruleVersion {
			return inserted, fmt.Errorf("issue %q has rule_version %q, want %q", issue.Code, issue.RuleVersion, ruleVersion)
		}
		if err := validateIssueForInsert(issue); err != nil {
			return inserted, err
		}

		result, err := stmt.Exec(
			issue.RunID, issue.PageID, issue.URL, string(issue.Severity), string(issue.Category),
			issue.Code, issue.Title, nullStr(issue.Details), nullStr(issue.RuleVersion),
		)
		if err != nil {
			return inserted, fmt.Errorf("insert issue %q for %q: %w", issue.Code, issue.URL, err)
		}
		n, _ := result.RowsAffected()
		if n > 0 {
			inserted++
		}
	}

	if err := tx.Commit(); err != nil {
		return inserted, err
	}
	return inserted, nil
}

// ListIssues returns detected issues for a run in insertion order.
func (db *DB) ListIssues(runID int64) ([]seo.DetectedIssue, error) {
	rows, err := db.conn.Query(`
		SELECT id, run_id, page_id, url, severity, category,
			issue_code, issue_title, COALESCE(details, ''), COALESCE(rule_version, '')
		FROM issues WHERE run_id = ? ORDER BY id
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var issues []seo.DetectedIssue
	for rows.Next() {
		var issue seo.DetectedIssue
		var severity, category string
		var pageID sql.NullInt64
		if err := rows.Scan(
			&issue.ID, &issue.RunID, &pageID, &issue.URL, &severity, &category,
			&issue.Code, &issue.Title, &issue.Details, &issue.RuleVersion,
		); err != nil {
			return nil, err
		}
		if pageID.Valid {
			v := pageID.Int64
			issue.PageID = &v
		}
		issue.Severity = seo.IssueSeverity(severity)
		issue.Category = seo.IssueCategory(category)
		issues = append(issues, issue)
	}
	return issues, rows.Err()
}

// validateIssueForInsert keeps bad report facts out of SQLite. The issues table
// is intentionally typed at the Go boundary: severity/category must come from
// known constants, and identity fields must be present before a finding can be
// stored.
func validateIssueForInsert(issue *seo.DetectedIssue) error {
	if issue.RunID <= 0 {
		return fmt.Errorf("issue %q has invalid run_id %d", issue.Code, issue.RunID)
	}
	if issue.PageID != nil && *issue.PageID <= 0 {
		return fmt.Errorf("issue %q has invalid page_id %d", issue.Code, *issue.PageID)
	}
	if strings.TrimSpace(issue.URL) == "" {
		return fmt.Errorf("issue %q has empty url", issue.Code)
	}
	if strings.TrimSpace(issue.Code) == "" {
		return fmt.Errorf("issue code is required for url %q", issue.URL)
	}
	if strings.TrimSpace(issue.Title) == "" {
		return fmt.Errorf("issue %q has empty title", issue.Code)
	}
	if !validIssueSeverity(issue.Severity) {
		return fmt.Errorf("issue %q has invalid severity %q", issue.Code, issue.Severity)
	}
	if !validIssueCategory(issue.Category) {
		return fmt.Errorf("issue %q has invalid category %q", issue.Code, issue.Category)
	}
	return nil
}

func validIssueSeverity(severity seo.IssueSeverity) bool {
	switch severity {
	case seo.IssueError, seo.IssueWarning, seo.IssueInfo:
		return true
	default:
		return false
	}
}

func validIssueCategory(category seo.IssueCategory) bool {
	switch category {
	case seo.IssueCategorySEO,
		seo.IssueCategoryTechnical,
		seo.IssueCategoryContent,
		seo.IssueCategoryMobile,
		seo.IssueCategoryAccessibility,
		seo.IssueCategorySocial,
		seo.IssueCategoryPerformance:
		return true
	default:
		return false
	}
}
