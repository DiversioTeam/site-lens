package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// SaveSiteAIReadiness stores one site-level AI crawler / /llms.txt check.
func (db *DB) SaveSiteAIReadiness(check seo.SiteAIReadiness) (*seo.SiteAIReadiness, error) {
	if check.SiteID <= 0 {
		return nil, fmt.Errorf("site_id is required")
	}
	crawlersJSON, err := json.Marshal(check.Crawlers)
	if err != nil {
		return nil, fmt.Errorf("marshal crawlers: %w", err)
	}
	out := check
	err = db.conn.QueryRow(`
		INSERT INTO site_ai_checks (
			site_id, run_id, base_url, robots_url, robots_status,
			llms_txt_url, llms_txt_status, llms_txt_bytes, crawlers_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, checked_at
	`, check.SiteID, check.RunID, check.BaseURL, check.RobotsURL, check.RobotsStatus,
		check.LLMSTxtURL, check.LLMSTxtStatus, check.LLMSTxtBytes, string(crawlersJSON),
	).Scan(&out.ID, &out.CheckedAt)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// GetLatestSiteAIReadiness returns the most recent AI readiness check for a run
// (preferred) or for the site when no run-linked check exists.
func (db *DB) GetLatestSiteAIReadiness(siteID int64, runID *int64) (*seo.SiteAIReadiness, error) {
	var row *sql.Row
	if runID != nil && *runID > 0 {
		row = db.conn.QueryRow(`
			SELECT id, site_id, run_id, base_url, robots_url, robots_status,
				llms_txt_url, llms_txt_status, llms_txt_bytes, COALESCE(crawlers_json, ''), checked_at
			FROM site_ai_checks
			WHERE site_id = ? AND (run_id = ? OR run_id IS NULL)
			ORDER BY CASE WHEN run_id = ? THEN 0 ELSE 1 END, id DESC
			LIMIT 1
		`, siteID, *runID, *runID)
	} else {
		row = db.conn.QueryRow(`
			SELECT id, site_id, run_id, base_url, robots_url, robots_status,
				llms_txt_url, llms_txt_status, llms_txt_bytes, COALESCE(crawlers_json, ''), checked_at
			FROM site_ai_checks
			WHERE site_id = ?
			ORDER BY id DESC
			LIMIT 1
		`, siteID)
	}

	var check seo.SiteAIReadiness
	var rawRunID sql.NullInt64
	var crawlersJSON string
	if err := row.Scan(
		&check.ID, &check.SiteID, &rawRunID, &check.BaseURL, &check.RobotsURL, &check.RobotsStatus,
		&check.LLMSTxtURL, &check.LLMSTxtStatus, &check.LLMSTxtBytes, &crawlersJSON, &check.CheckedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		// Older read-only databases created before site_ai_checks existed should
		// degrade gracefully rather than failing report generation.
		if isMissingTableError(err, "site_ai_checks") {
			return nil, nil
		}
		return nil, err
	}
	if rawRunID.Valid {
		v := rawRunID.Int64
		check.RunID = &v
	}
	if strings.TrimSpace(crawlersJSON) != "" {
		if err := json.Unmarshal([]byte(crawlersJSON), &check.Crawlers); err != nil {
			return nil, fmt.Errorf("decode crawlers_json: %w", err)
		}
	}
	return &check, nil
}

// SaveAnalyticsSnapshot inserts a normalized longitudinal analytics window for
// a site (GSC, GA4, AI/LLM referrals, or combined).
func (db *DB) SaveAnalyticsSnapshot(snapshot seo.AnalyticsSnapshot) (*seo.AnalyticsSnapshot, error) {
	if snapshot.SiteID <= 0 {
		return nil, fmt.Errorf("site_id is required")
	}
	if strings.TrimSpace(string(snapshot.Source)) == "" {
		return nil, fmt.Errorf("source is required")
	}
	if strings.TrimSpace(snapshot.PeriodStart) == "" || strings.TrimSpace(snapshot.PeriodEnd) == "" {
		return nil, fmt.Errorf("period_start and period_end are required")
	}

	metricsJSON, err := json.Marshal(snapshot.Metrics)
	if err != nil {
		return nil, fmt.Errorf("marshal metrics: %w", err)
	}
	var topPagesJSON *string
	if len(snapshot.TopPages) > 0 {
		raw, err := json.Marshal(snapshot.TopPages)
		if err != nil {
			return nil, fmt.Errorf("marshal top_pages: %w", err)
		}
		s := string(raw)
		topPagesJSON = &s
	}
	var aiEnginesJSON *string
	if len(snapshot.AIEngines) > 0 {
		raw, err := json.Marshal(snapshot.AIEngines)
		if err != nil {
			return nil, fmt.Errorf("marshal ai_engines: %w", err)
		}
		s := string(raw)
		aiEnginesJSON = &s
	}

	out := snapshot
	err = db.conn.QueryRow(`
		INSERT INTO analytics_snapshots (
			site_id, source, property_id, period_start, period_end,
			metrics_json, top_pages_json, ai_engines_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, collected_at
	`, snapshot.SiteID, string(snapshot.Source), nullStr(snapshot.PropertyID),
		snapshot.PeriodStart, snapshot.PeriodEnd,
		string(metricsJSON), topPagesJSON, aiEnginesJSON,
	).Scan(&out.ID, &out.CollectedAt)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListAnalyticsSnapshots returns analytics snapshots for a site ordered
// chronologically by period_end ascending so callers can render longitudinal
// year-to-date trends directly.
func (db *DB) ListAnalyticsSnapshots(siteID int64) ([]seo.AnalyticsSnapshot, error) {
	rows, err := db.conn.Query(`
		SELECT id, site_id, source, COALESCE(property_id, ''), period_start, period_end,
			metrics_json, COALESCE(top_pages_json, ''), COALESCE(ai_engines_json, ''), collected_at
		FROM analytics_snapshots
		WHERE site_id = ?
		ORDER BY period_end ASC, id ASC
	`, siteID)
	if err != nil {
		if isMissingTableError(err, "analytics_snapshots") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()

	var snapshots []seo.AnalyticsSnapshot
	for rows.Next() {
		var s seo.AnalyticsSnapshot
		var source, metricsJSON, topPagesJSON, aiEnginesJSON string
		if err := rows.Scan(
			&s.ID, &s.SiteID, &source, &s.PropertyID, &s.PeriodStart, &s.PeriodEnd,
			&metricsJSON, &topPagesJSON, &aiEnginesJSON, &s.CollectedAt,
		); err != nil {
			return nil, err
		}
		s.Source = seo.AnalyticsSource(source)
		if err := json.Unmarshal([]byte(metricsJSON), &s.Metrics); err != nil {
			return nil, fmt.Errorf("decode metrics_json for snapshot %d: %w", s.ID, err)
		}
		if strings.TrimSpace(topPagesJSON) != "" {
			if err := json.Unmarshal([]byte(topPagesJSON), &s.TopPages); err != nil {
				return nil, fmt.Errorf("decode top_pages_json for snapshot %d: %w", s.ID, err)
			}
		}
		if strings.TrimSpace(aiEnginesJSON) != "" {
			if err := json.Unmarshal([]byte(aiEnginesJSON), &s.AIEngines); err != nil {
				return nil, fmt.Errorf("decode ai_engines_json for snapshot %d: %w", s.ID, err)
			}
		}
		snapshots = append(snapshots, s)
	}
	return snapshots, rows.Err()
}

// OpenReadOnly opens an existing SQLite database in strict read-only mode
// without executing schema migrations or writing WAL files when immutable is
// not required. This allows reporting/query commands to inspect historical
// databases safely without mutating them.
func OpenReadOnly(path string) (*DB, error) {
	conn, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, fmt.Errorf("open read-only db: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping read-only db: %w", err)
	}
	return &DB{conn: conn, path: path}, nil
}

// ReportPackageRecord represents one persisted entry in report_packages.
type ReportPackageRecord struct {
	ID              int64
	ProjectID       int64
	RunID           int64
	CompareRunID    *int64
	ReportDate      string
	ReportType      string
	SchemaVersion   string
	RuleVersion     string
	ConfigJSON      string
	PackagePath     string
	StakeholderHTML string
	TechnicalHTML   string
	RawDataJSON     string
	CreatedAt       string
}

// SaveReportPackage inserts provenance metadata for a generated report package.
func (db *DB) SaveReportPackage(rec ReportPackageRecord) (*ReportPackageRecord, error) {
	out := rec
	err := db.conn.QueryRow(`
		INSERT INTO report_packages (
			project_id, run_id, report_date, report_type, compare_run_id,
			schema_version, rule_version, config_json,
			package_path, stakeholder_html, technical_html, raw_data_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, created_at
	`, rec.ProjectID, rec.RunID, rec.ReportDate, rec.ReportType, rec.CompareRunID,
		rec.SchemaVersion, rec.RuleVersion, rec.ConfigJSON,
		rec.PackagePath, nullStr(rec.StakeholderHTML), nullStr(rec.TechnicalHTML), nullStr(rec.RawDataJSON),
	).Scan(&out.ID, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func isMissingTableError(err error, tableName string) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") && strings.Contains(msg, strings.ToLower(tableName))
}
