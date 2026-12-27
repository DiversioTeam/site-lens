package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// IssueEvaluation records which rules ran even when they found nothing.
// Full means all subjects and controls in this family were evaluated.
type IssueEvaluation struct {
	RuleVersion string
	Full        bool
	Links       bool // only broken links, on every page
}

// A scoped refresh must not certify the whole run. Use a stable fingerprint
// so repeating a selector updates its metadata without storing query values.
func scopeFingerprint(codes, urls map[string]bool) string {
	data, _ := json.Marshal(IssueReplacementScope{
		IssueCodes: sortedStringSetValues(codes),
		URLs:       sortedStringSetValues(urls),
	})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Each full replacement supersedes the same metadata as the findings it
// replaces. The transaction covers both records, including zero-row results.
func recordIssueEvaluation(tx *sql.Tx, runID int64, prefix, version, scope string) error {
	if scope == "" {
		var err error
		if prefix == "" {
			_, err = tx.Exec(`DELETE FROM issue_evaluations WHERE run_id = ? AND rule_version = ?`, runID, version)
		} else {
			_, err = tx.Exec(`DELETE FROM issue_evaluations WHERE run_id = ? AND rule_version LIKE ?`, runID, prefix+"%")
		}
		if err != nil {
			return fmt.Errorf("delete superseded issue evaluations: %w", err)
		}
	}
	if prefix == "" {
		prefix = version
	}
	_, err := tx.Exec(`
		INSERT INTO issue_evaluations (run_id, family, scope, rule_version)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(run_id, family, scope) DO UPDATE SET
			rule_version = excluded.rule_version, evaluated_at = excluded.evaluated_at
	`, runID, prefix, scope, version)
	if err != nil {
		return fmt.Errorf("record issue evaluation: %w", err)
	}
	return nil
}

// ListIssueEvaluations returns nil on legacy read-only databases where only
// the issues themselves can establish whether a run was evaluated.
func (db *DB) ListIssueEvaluations(runID int64) ([]IssueEvaluation, error) {
	rows, err := db.conn.Query(`
		SELECT DISTINCT rule_version, scope = '', scope = ?
		FROM issue_evaluations WHERE run_id = ?
		ORDER BY rule_version, scope = '' DESC
	`, scopeFingerprint(map[string]bool{"broken_internal_link": true}, nil), runID)
	if err != nil {
		if isMissingTableError(err, "issue_evaluations") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var records []IssueEvaluation
	for rows.Next() {
		var record IssueEvaluation
		if err := rows.Scan(&record.RuleVersion, &record.Full, &record.Links); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

// IssueRuleVersions lists each code that a run has with its rule version.
func (db *DB) IssueRuleVersions(runID int64) ([]seo.DetectedIssue, error) {
	rows, err := db.conn.Query("SELECT DISTINCT issue_code, COALESCE(rule_version,'') FROM issues WHERE run_id=? ORDER BY 1, 2", runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []seo.DetectedIssue
	for rows.Next() {
		var v seo.DetectedIssue
		if err := rows.Scan(&v.Code, &v.RuleVersion); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	return versions, rows.Err()
}
