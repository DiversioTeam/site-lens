package storage

import (
	"database/sql"
	"fmt"
	"sort"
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

// IssueReplacementScope limits a deterministic issue replacement to a specific
// control, page, or control+page pair.
//
// This is the storage primitive behind GRC-style verification flows:
//
//	user fixes one page
//	      │
//	      ▼
//	rerun one rule for that page
//	      │
//	      ▼
//	delete+insert only that scoped evidence
//
// Empty scope is intentionally invalid for scoped replacement; use the existing
// full replace helpers when replacing an entire rule version/family.
type IssueReplacementScope struct {
	IssueCodes []string
	URLs       []string
}

// ReplaceIssuesForRunVersion deletes existing issues for the same run/rule
// version and inserts the provided issue set in a single transaction.
//
// First principle: deterministic rules are reproducible. Re-running the same
// rule version should replace its previous output, not append duplicate rows.
// Keeping the operation in one transaction means reports never see a half-
// deleted / half-inserted issue set.
func (db *DB) ReplaceIssuesForRunVersion(runID int64, ruleVersion string, issues []seo.DetectedIssue) (int, error) {
	ruleVersion, err := validateIssueReplaceInputs(runID, ruleVersion)
	if err != nil {
		return 0, err
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') = ?`, runID, ruleVersion); err != nil {
		return 0, fmt.Errorf("delete existing issues: %w", err)
	}

	return commitIssueReplacement(tx, runID, "", ruleVersion, "", issues)
}

// ReplaceIssuesForRunVersionFamily atomically replaces all issues for a run
// whose rule_version belongs to one logical family, then inserts the new
// current-version issue set.
//
// Mental model:
//
//	extraction-issues-v4
//	extraction-issues-v5   -> same family: extraction-issues-v
//	extraction-issues-v6
//
// Why this exists in addition to ReplaceIssuesForRunVersion:
//
//   - ReplaceIssuesForRunVersion is the exact primitive: replace one exact
//     `(run_id, rule_version)` pair.
//
//   - Some callers, especially the deterministic extraction issue runner, want a
//     stronger promise: one current issue set for the whole family on a run.
//
//   - Doing the family delete and the insert in one transaction avoids this bad
//     state on failure:
//
//     DELETE old family rows
//     INSERT new rows fails
//     => run temporarily has no current deterministic extraction findings
//
// By keeping both steps in one transaction, readers either see the old family
// rows or the new family rows, never a half-upgraded gap.
//
// Important detail: `prefix` is an application-level family prefix, not a raw
// SQL LIKE pattern. The helper appends its own trailing `%` internally and
// rejects prefixes that already contain wildcard characters. That keeps callers
// describing rule families in domain terms instead of sneaking SQL matching
// rules into the API contract.
func (db *DB) ReplaceIssuesForRunVersionFamily(runID int64, prefix, ruleVersion string, issues []seo.DetectedIssue) (int, error) {
	ruleVersion, prefix, err := validateIssueFamilyReplaceInputs(runID, prefix, ruleVersion)
	if err != nil {
		return 0, err
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') LIKE ?`, runID, prefix+"%"); err != nil {
		return 0, fmt.Errorf("delete existing issue family: %w", err)
	}

	return commitIssueReplacement(tx, runID, prefix, ruleVersion, "", issues)
}

// ReplaceIssuesForRunVersionFamilyScope atomically replaces only the issue rows
// in one family that match a scoped control/page selector.
//
// Unlike ReplaceIssuesForRunVersionFamily, this does not delete every
// extraction-issues-v* row for the run. That makes it safe for UI/API workflows
// such as "rerun missing_h1 for this page" after a user fixes one page.
func (db *DB) ReplaceIssuesForRunVersionFamilyScope(runID int64, prefix, ruleVersion string, scope IssueReplacementScope, issues []seo.DetectedIssue) (int, error) {
	ruleVersion, prefix, err := validateIssueFamilyReplaceInputs(runID, prefix, ruleVersion)
	if err != nil {
		return 0, err
	}
	codeSet := normalizedStringSet(scope.IssueCodes)
	urlSet := normalizedStringSet(scope.URLs)
	if len(codeSet) == 0 && len(urlSet) == 0 {
		return 0, fmt.Errorf("issue replacement scope requires at least one issue code or URL")
	}
	for i := range issues {
		issue := &issues[i]
		if len(codeSet) == 0 && issue.PageID == nil {
			return 0, fmt.Errorf("issue %q without a page ID is outside page replacement scope", issue.Code)
		}
		if len(codeSet) > 0 && !codeSet[strings.TrimSpace(issue.Code)] {
			return 0, fmt.Errorf("issue %q is outside replacement issue_code scope", issue.Code)
		}
		if len(urlSet) > 0 && !urlSet[strings.TrimSpace(issue.URL)] {
			return 0, fmt.Errorf("issue %q for %q is outside replacement URL scope", issue.Code, issue.URL)
		}
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if err := deleteScopedIssueFamilyTx(tx, runID, prefix, codeSet, urlSet); err != nil {
		return 0, err
	}

	return commitIssueReplacement(tx, runID, prefix, ruleVersion, scopeFingerprint(codeSet, urlSet), issues)
}

func commitIssueReplacement(tx *sql.Tx, runID int64, prefix, ruleVersion, scope string, issues []seo.DetectedIssue) (int, error) {
	inserted, err := insertIssuesForReplaceTx(tx, runID, ruleVersion, issues)
	if err != nil {
		return 0, err
	}
	if err := recordIssueEvaluation(tx, runID, prefix, ruleVersion, scope); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

// deleteScopedIssueFamilyTx deletes stale evidence for exactly the scope being
// retested.
//
// The three branches intentionally avoid dynamic SQL argument bags:
//
//	rule+page scope  -> delete each (issue_code, url) pair
//	rule scope       -> delete each issue_code
//	page scope       -> delete each url
//
// That makes the data boundary obvious and keeps scoped replacement easy to
// audit when this grows into admin/API retest workflows.
func deleteScopedIssueFamilyTx(tx *sql.Tx, runID int64, prefix string, codeSet, urlSet map[string]bool) error {
	codeValues := sortedStringSetValues(codeSet)
	urlValues := sortedStringSetValues(urlSet)
	ruleVersionPattern := prefix + "%"

	if len(codeValues) > 0 && len(urlValues) > 0 {
		for _, code := range codeValues {
			for _, pageURL := range urlValues {
				if _, err := tx.Exec(
					`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') LIKE ? AND issue_code = ? AND url = ?`,
					runID, ruleVersionPattern, code, pageURL,
				); err != nil {
					return fmt.Errorf("delete scoped issue family for code %q url %q: %w", code, pageURL, err)
				}
			}
		}
		return nil
	}

	if len(codeValues) > 0 {
		for _, code := range codeValues {
			if _, err := tx.Exec(
				`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') LIKE ? AND issue_code = ?`,
				runID, ruleVersionPattern, code,
			); err != nil {
				return fmt.Errorf("delete scoped issue family for code %q: %w", code, err)
			}
		}
		return nil
	}

	// A site's root may also be a saved page. URL-only refreshes own
	// page-linked findings exclusively. Explicit codes above are already
	// subject-specific, including legacy page findings with no page ID.
	for _, pageURL := range urlValues {
		if _, err := tx.Exec(
			`DELETE FROM issues WHERE run_id = ? AND COALESCE(rule_version, '') LIKE ? AND url = ? AND page_id IS NOT NULL`,
			runID, ruleVersionPattern, pageURL,
		); err != nil {
			return fmt.Errorf("delete scoped issue family for url %q: %w", pageURL, err)
		}
	}
	return nil
}

func sortedStringSetValues(set map[string]bool) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

func validateIssueFamilyReplaceInputs(runID int64, prefix, ruleVersion string) (string, string, error) {
	ruleVersion, err := validateIssueReplaceInputs(runID, ruleVersion)
	if err != nil {
		return "", "", err
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return "", "", fmt.Errorf("rule version prefix is required")
	}
	if strings.ContainsAny(prefix, "%_") {
		return "", "", fmt.Errorf("rule version prefix %q must not contain SQL LIKE wildcards", prefix)
	}
	if !strings.HasPrefix(ruleVersion, prefix) {
		return "", "", fmt.Errorf("rule version %q must start with prefix %q", ruleVersion, prefix)
	}
	return ruleVersion, prefix, nil
}

func normalizedStringSet(values []string) map[string]bool {
	set := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = true
		}
	}
	return set
}

// validateIssueReplaceInputs normalizes the shared preconditions for the exact
// and family replace helpers so the transactional methods can stay focused on
// database work instead of repeating the same guard clauses.
func validateIssueReplaceInputs(runID int64, ruleVersion string) (string, error) {
	if runID <= 0 {
		return "", fmt.Errorf("run id is required")
	}
	ruleVersion = strings.TrimSpace(ruleVersion)
	if ruleVersion == "" {
		return "", fmt.Errorf("rule version is required")
	}
	return ruleVersion, nil
}

// insertIssuesForReplaceTx is the shared "insert the replacement set" step used
// by both exact-version and family-version replace flows.
//
// It intentionally runs inside an already-open transaction so callers can
// decide what should be deleted first:
//
//	exact replace   -> delete one exact rule_version
//	family replace  -> delete all rows with a prefix family
//
// The insert rules stay identical either way: every inserted issue must belong
// to the requested run and final rule version, and every row must pass the same
// storage validation gate.
func insertIssuesForReplaceTx(tx *sql.Tx, runID int64, ruleVersion string, issues []seo.DetectedIssue) (int, error) {
	if len(issues) == 0 {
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
	return inserted, nil
}

// ListIssues returns detected issues for a run in insertion order.
func (db *DB) ListIssues(runID int64) ([]seo.DetectedIssue, error) {
	rows, _, err := db.readIssues(issueColumns+",0 FROM issues WHERE run_id=? ORDER BY id", runID)
	return rows, err
}

const issueColumns = `SELECT id, run_id, page_id, url, severity, category,
			issue_code, issue_title, COALESCE(details, ''), COALESCE(rule_version, '')`

func (db *DB) readIssues(query string, args ...any) ([]seo.DetectedIssue, int, error) {
	var total int
	rows, err := db.conn.Query(query, args...)
	if err != nil {
		return nil, 0, err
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
			&total); err != nil {
			return nil, 0, err
		}
		if pageID.Valid {
			v := pageID.Int64
			issue.PageID = &v
		}
		issue.Severity = seo.IssueSeverity(severity)
		issue.Category = seo.IssueCategory(category)
		issues = append(issues, issue)
	}
	return issues, total, rows.Err()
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
		seo.IssueCategoryPerformance,
		seo.IssueCategoryAIGEO:
		return true
	default:
		return false
	}
}
