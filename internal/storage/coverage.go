package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func (db *DB) SaveCoverage(runID int64, c seo.CrawlCoverage) error {
	data, err := json.Marshal(c.Dispositions)
	if err != nil {
		return err
	}
	_, err = db.conn.Exec(`INSERT INTO crawl_coverage(run_id, normalization_version, completion_reason, dispositions_json)
 VALUES (?, ?, ?, ?)`, runID, c.NormalizationVersion, c.CompletionReason, string(data))
	return err
}

// RunCoverage returns no inferred completion reason for databases created
// before coverage collection or for a crawl that has not finished yet.
func (db *DB) RunCoverage(runID int64) (seo.CrawlCoverage, error) {
	var c seo.CrawlCoverage
	var raw string
	err := db.conn.QueryRow(`SELECT normalization_version, completion_reason, dispositions_json FROM crawl_coverage WHERE run_id=?`, runID).Scan(&c.NormalizationVersion, &c.CompletionReason, &raw)
	if err == sql.ErrNoRows || (err != nil && isMissingTableError(err, "crawl_coverage")) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(raw), &c.Dispositions); err != nil {
		return c, fmt.Errorf("decode coverage for run %d: %w", runID, err)
	}
	return c, nil
}

func validateHops(hops []seo.ResponseHop) error {
	for i, h := range hops {
		if h.Sequence != i+1 || h.Parent != i || h.Try < 1 || h.RequestURL == "" || h.Termination == "" || h.ElapsedMs < 0 ||
			(h.StatusCode != 0 && (h.StatusCode < 100 || h.StatusCode > 599)) ||
			(i == 0 && h.Try != 1) || (i > 0 && (h.Try < hops[i-1].Try || h.Try > hops[i-1].Try+1)) {
			return fmt.Errorf("invalid response hop %d", i+1)
		}
	}
	return nil
}

// RedirectStatus uses the first redirect on the final try. The terminal
// status remains available independently, including a redirected 404.
func (a URLAttempt) RedirectStatus() int {
	if len(a.Hops) > 0 {
		lastTry := a.Hops[len(a.Hops)-1].Try
		for _, h := range a.Hops {
			if h.Try == lastTry && h.StatusCode >= 300 && h.StatusCode < 400 && h.StatusCode != 304 {
				return h.StatusCode
			}
		}
	}
	if a.StatusCode != nil && *a.StatusCode >= 300 && *a.StatusCode < 400 && *a.StatusCode != 304 {
		return *a.StatusCode
	}
	return 0
}

// RunNormalization returns the address rules of a run, or "" if it kept none.
func (db *DB) RunNormalization(runID int64) (version string, err error) {
	err = db.conn.QueryRow("SELECT normalization_version FROM crawl_coverage WHERE run_id=?", runID).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return version, err
}

// SavedAddress finds one page by the exact spelling that the run saved. Two
// pages with the same spelling have no answer.
func (db *DB) SavedAddress(runID int64, typed string) (string, error) {
	rows, err := db.conn.Query("SELECT normalized_url FROM saved_pages WHERE run_id=?1 AND (normalized_url=?2 OR raw_url=?2) ORDER BY normalized_url=?2 DESC,id LIMIT 2", runID, typed)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return "", err
		}
		found = append(found, key)
	}
	if err := rows.Err(); err != nil || len(found) == 0 {
		return "", err
	}
	if len(found) == 2 && found[0] != typed {
		return "", nil
	}
	return found[0], nil
}

// HiddenAddress finds the one saved page whose address reads like shown once
// its keys are hidden.
func (db *DB) HiddenAddress(runID int64, shown string) (string, error) {
	pages, err := db.conn.Query("SELECT normalized_url,raw_url FROM saved_pages WHERE run_id=? ORDER BY id", runID)
	if err != nil {
		return "", err
	}
	defer pages.Close()
	found := ""
	for pages.Next() {
		var key, raw string
		if err := pages.Scan(&key, &raw); err != nil {
			return "", err
		}
		if normalize.RedactURL(key) != shown && normalize.RedactURL(raw) != shown {
			continue
		}
		if found != "" && found != key {
			return "", nil
		}
		found = key
	}
	return found, pages.Err()
}

// NotFailed splits the attempts of a run by the definition that reports use.
func (db *DB) NotFailed(runID int64) (seo.NotFailed, error) {
	var n seo.NotFailed
	_, join, err := db.historyColumns()
	if err != nil {
		return n, err
	}
	hops := "''"
	if join != "" {
		hops = "COALESCE(h.hops_json,'')"
	}
	rows, err := db.conn.Query("SELECT COALESCE(error_type,''),COALESCE(status_code,0),raw_url,"+hops+" FROM url_attempts "+join+` WHERE run_id=? AND (status_code IN (401,403,429) OR error_type IN (?,?,?,?,?,?))`,
		runID, seo.AttemptRobotsDenied, seo.AttemptBudgetExceeded, seo.AttemptOutOfScope, seo.AttemptFileTooLarge, seo.AttemptRateLimited, seo.AttemptFilteredOut)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	for rows.Next() {
		var status seo.AttemptStatus
		var code int
		var address, raw string
		if err := rows.Scan(&status, &code, &address, &raw); err != nil {
			return n, err
		}
		var list []seo.ResponseHop
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &list); err != nil {
				return n, fmt.Errorf("decode redirects of run %d: %w", runID, err)
			}
		}
		n.Add(status, code, address, list)
	}
	return n, rows.Err()
}
