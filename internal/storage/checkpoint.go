package storage

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Keep potentially large frontier state out of ordinary run listings.
const checkpointSchema = `
CREATE TABLE IF NOT EXISTS crawl_recovery (
 run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
 version INTEGER, config_sha256 TEXT, payload_json TEXT, digest TEXT,
 normalization TEXT, coverage TEXT, discovered INTEGER, scheduled INTEGER,
 attempted INTEGER, saved INTEGER, failed INTEGER, depth INTEGER
);
CREATE TABLE IF NOT EXISTS crawl_checkpoints (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    config_sha256 TEXT NOT NULL,
    payload_json TEXT NOT NULL CHECK(json_valid(payload_json)),
    digest TEXT NOT NULL
);
`

const maxCheckpointBytes = 256 << 20

var checkpointHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validateCheckpoint(c seo.CrawlCheckpoint) error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported crawl checkpoint version %d", c.Version)
	}
	if !checkpointHash.MatchString(c.ConfigHash) {
		return errors.New("invalid checkpoint configuration hash")
	}
	if len(c.Payload) > maxCheckpointBytes {
		return errors.New("checkpoint exceeds 256 MiB")
	}
	body := bytes.TrimSpace(c.Payload)
	if len(body) == 0 || body[0] != '{' || !utf8.Valid(c.Payload) || !json.Valid(c.Payload) {
		return errors.New("checkpoint payload must be one JSON object")
	}
	return nil
}

func validCheckpointMetrics(m seo.RunMetrics) bool {
	return m.DepthReached >= 0 && m.SavedPages >= 0 && m.FailedAttempts >= 0 &&
		m.Attempted >= m.SavedPages && m.FailedAttempts <= m.Attempted-m.SavedPages &&
		m.Scheduled >= m.Attempted && m.Discovered >= m.Scheduled
}

// Include the run's persistent inputs and progress as well as the opaque
// payload. Lengths delimit variable fields. This detects inconsistent records
// and accidental corruption, without treating a local digest as a signature.
func checkpointDigest(id int64, c seo.CrawlCheckpoint, m seo.RunMetrics, config, normalization string, coverage []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "crawl:%d:%d:%s:%d:%d:%d:%d:%d:%d:", id, c.Version, c.ConfigHash,
		m.Discovered, m.Scheduled, m.Attempted, m.SavedPages, m.FailedAttempts, m.DepthReached)
	fmt.Fprintf(h, "%d:%s%d:%s%d:", len(config), config, len(normalization), normalization, len(coverage))
	h.Write(coverage)
	h.Write(c.Payload)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// PauseRun commits a previously completed attempt boundary. Once the writer
// owns the run, no observer can see a paused state with stale progress or a
// partial snapshot. A rollback leaves all existing page and attempt rows intact.
func (db *DB) PauseRun(id int64, c seo.CrawlCheckpoint, m seo.RunMetrics, coverage seo.CrawlCoverage) error {
	if id < 1 || !validCheckpointMetrics(m) || coverage.CompletionReason != "paused" || coverage.NormalizationVersion == "" {
		return errors.New("invalid paused run progress")
	}
	if err := validateCheckpoint(c); err != nil {
		return err
	}
	data, err := json.Marshal(coverage.Dispositions)
	if err != nil {
		return err
	}
	if len(data) > maxCheckpointBytes {
		return errors.New("paused coverage exceeds 256 MiB")
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM crawl_recovery WHERE run_id=?", id); err != nil {
		return err
	}
	var config string
	err = tx.QueryRow(`UPDATE runs SET
		state='paused', paused_at=datetime('now'), checkpoint_json=NULL,
		discovered=?, scheduled=?, attempted=?, saved_pages=?, failed_attempts=?, depth_reached=?
		WHERE id=? AND state='running'
		AND (SELECT count(*) FROM url_attempts WHERE run_id=runs.id)=?
		AND (SELECT count(*) FROM saved_pages WHERE run_id=runs.id)=?
		RETURNING config_json`, m.Discovered, m.Scheduled, m.Attempted, m.SavedPages, m.FailedAttempts, m.DepthReached, id, m.Attempted, m.SavedPages).Scan(&config)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("cannot pause run %d: state or stored evidence count changed", id)
	}
	if err != nil {
		return fmt.Errorf("pause run %d: %w", id, err)
	}
	if _, err = tx.Exec(`INSERT INTO crawl_coverage(run_id,normalization_version,completion_reason,dispositions_json)
		VALUES(?,?,'paused',?)`, id, coverage.NormalizationVersion, string(data)); err != nil {
		return fmt.Errorf("save paused coverage: %w", err)
	}
	digest := checkpointDigest(id, c, m, config, coverage.NormalizationVersion, data)
	if _, err = tx.Exec(`INSERT INTO crawl_checkpoints(run_id,version,config_sha256,payload_json,digest)
		VALUES(?,?,?,?,?)`, id, c.Version, c.ConfigHash, string(c.Payload), digest); err != nil {
		return fmt.Errorf("save crawl checkpoint: %w", err)
	}
	return tx.Commit()
}

type checkpointReader interface {
	QueryRow(string, ...any) *sql.Row
}

// LoadCheckpoint reads a single consistent SQLite snapshot, including on a
// read-only connection. A pre-checkpoint database has no resumable runs.
func (db *DB) LoadCheckpoint(id int64) (*seo.CrawlCheckpoint, error) {
	if id < 1 {
		return nil, errors.New("checkpoint requires a positive run ID")
	}
	c, err := readCheckpoint(db.conn, id)
	if err != nil && isMissingTableError(err, "crawl_checkpoints") {
		return nil, nil
	}
	return c, err
}

func readCheckpoint(q checkpointReader, id int64) (*seo.CrawlCheckpoint, error) {
	var c seo.CrawlCheckpoint
	var m seo.RunMetrics
	var config, state, normalization, reason, digest string
	var payload, coverage []byte
	var attempts, pages int
	err := q.QueryRow(`SELECT c.version, c.config_sha256,
		CASE WHEN length(CAST(c.payload_json AS BLOB))<=? THEN c.payload_json END, c.digest,
		r.config_json,r.state,r.discovered,r.scheduled,r.attempted,r.saved_pages,r.failed_attempts,r.depth_reached,
		v.normalization_version,v.completion_reason,
		CASE WHEN length(CAST(v.dispositions_json AS BLOB))<=? THEN v.dispositions_json END,
		(SELECT count(*) FROM url_attempts WHERE run_id=c.run_id),
		(SELECT count(*) FROM saved_pages WHERE run_id=c.run_id)
		FROM crawl_checkpoints c LEFT JOIN runs r ON r.id=c.run_id
		LEFT JOIN crawl_coverage v ON v.run_id=c.run_id WHERE c.run_id=?`,
		maxCheckpointBytes, maxCheckpointBytes, id).Scan(&c.Version, &c.ConfigHash, &payload, &digest,
		&config, &state, &m.Discovered, &m.Scheduled, &m.Attempted, &m.SavedPages, &m.FailedAttempts, &m.DepthReached,
		&normalization, &reason, &coverage, &attempts, &pages)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load checkpoint for run %d: %w", id, err)
	}
	c.Payload = payload
	if err := validateCheckpoint(c); err != nil {
		return nil, err
	}
	if state != "paused" || reason != "paused" || !validCheckpointMetrics(m) || m.Attempted != attempts || m.SavedPages != pages ||
		len(coverage) == 0 || digest != checkpointDigest(id, c, m, config, normalization, coverage) {
		return nil, fmt.Errorf("inconsistent checkpoint or stored progress for run %d", id)
	}
	return &c, nil
}

// ResumeRun consumes exactly the checkpoint already validated by the caller.
// Read and compare inside the same transaction as the guarded state update.
// Competing resumptions can only succeed once. Final coverage replaces the
// partial record when the resumed crawl stops at its next boundary.
func (db *DB) ResumeRun(id int64, expected seo.CrawlCheckpoint) error {
	if id < 1 {
		return errors.New("checkpoint requires a positive run ID")
	}
	if err := validateCheckpoint(expected); err != nil {
		return err
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Going back and going on are one step. If it fails, every page stays.
	if p := db.plan; p != nil && p.id == id {
		if _, err := recoverRun(tx, id, p.accept); err != nil {
			return fmt.Errorf("resume run %d: %w", id, err)
		}
	}
	actual, err := readCheckpoint(tx, id)
	if err != nil {
		return err
	}
	if actual == nil || expected.Version != actual.Version || expected.ConfigHash != actual.ConfigHash || !bytes.Equal(expected.Payload, actual.Payload) {
		return fmt.Errorf("run %d: missing or stale checkpoint", id)
	}
	for _, query := range []string{
		`INSERT OR REPLACE INTO crawl_recovery SELECT c.run_id,c.version,c.config_sha256,c.payload_json,c.digest,
 v.normalization_version,v.dispositions_json,r.discovered,r.scheduled,r.attempted,r.saved_pages,r.failed_attempts,r.depth_reached
 FROM crawl_checkpoints c JOIN runs r ON r.id=c.run_id JOIN crawl_coverage v ON v.run_id=r.id WHERE r.id=?`,
		`UPDATE runs SET state='running',resumed_at=datetime('now'),checkpoint_json=NULL WHERE id=? AND state='paused'`,
		`DELETE FROM crawl_coverage WHERE run_id=? AND completion_reason='paused'`,
		`DELETE FROM crawl_checkpoints WHERE run_id=?`,
	} {
		result, err := tx.Exec(query, id)
		if err != nil {
			return fmt.Errorf("resume run %d: %w", id, err)
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			return fmt.Errorf("resume run %d: state or checkpoint changed", id)
		}
	}
	if err := recordOwner(tx, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.plan = nil
	return nil
}

// RecoveryPoint keeps one validated attempt boundary separate from live metrics.
func (db *DB) RecoveryPoint(id int64, c seo.CrawlCheckpoint, m seo.RunMetrics, v seo.CrawlCoverage) error {
	if err := validateCheckpoint(c); err != nil {
		return err
	}
	data, err := json.Marshal(v.Dispositions)
	if err != nil {
		return err
	}
	if len(data) > maxCheckpointBytes {
		return nil
	}
	run, err := db.GetRun(id)
	if err != nil {
		return err
	}
	digest := checkpointDigest(id, c, m, run.ConfigJSON, v.NormalizationVersion, data)
	_, err = db.conn.Exec(`INSERT OR REPLACE INTO crawl_recovery VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, c.Version, c.ConfigHash, string(c.Payload), digest, v.NormalizationVersion, string(data), m.Discovered, m.Scheduled, m.Attempted, m.SavedPages, m.FailedAttempts, m.DepthReached)
	return err
}

// Recoverable reports whether a run left a recovery point.
func (db *DB) Recoverable(id int64) (ok bool, err error) {
	err = db.conn.QueryRow("SELECT EXISTS(SELECT 1 FROM crawl_recovery WHERE run_id=?)", id).Scan(&ok)
	return
}

// Recovery describes the work after the last recovery point.
type Recovery struct {
	Pages    int      // saved pages that will be read again
	Answers  int      // recorded answers that must be found again
	Attempts int      // recorded addresses up to that point
	Requests []string // each address the crawl had already asked for
	Closed   []string // addresses for which it read robots.txt alone
}

// withoutRequest reports an outcome that the crawl decided on its own, so the
// server was never asked.
func withoutRequest(outcome string) bool {
	switch seo.AttemptStatus(outcome) {
	case seo.AttemptRobotsDenied, seo.AttemptRobotsUnavailable, seo.AttemptFilteredOut, seo.AttemptBudgetExceeded, seo.AttemptOutOfScope, seo.AttemptRateLimited:
		return true
	}
	return false
}

func (r *Recovery) readRequests(tx *sql.Tx, id int64) error {
	rows, err := tx.Query(`SELECT a.raw_url,coalesce(h.hops_json,''),coalesce(a.error_type,'') FROM url_attempts a LEFT JOIN attempt_history h ON h.attempt_id=a.id
 WHERE a.run_id=?1 ORDER BY a.id LIMIT -1 OFFSET (SELECT attempted FROM crawl_recovery WHERE run_id=?1)`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw, history, outcome string
		if err := rows.Scan(&raw, &history, &outcome); err != nil {
			return err
		}
		var hops []seo.ResponseHop
		if json.Unmarshal([]byte(history), &hops) != nil || len(hops) == 0 {
			hops = []seo.ResponseHop{{RequestURL: raw, Termination: outcome}}
		}
		for _, h := range hops {
			if h.StatusCode > 0 || !withoutRequest(h.Termination) {
				r.Requests = append(r.Requests, h.RequestURL)
			} else if o := seo.AttemptStatus(h.Termination); o == seo.AttemptRobotsDenied || o == seo.AttemptRobotsUnavailable {
				r.Closed = append(r.Closed, h.RequestURL)
			}
		}
		// Going back removes the record of every answer, also of a redirect, a
		// document or a closed address. Without room to ask again it would be lost.
		if outcome != string(seo.AttemptBudgetExceeded) {
			r.Answers++
		}
	}
	return rows.Err()
}

// acceptRecovery sees the restored checkpoint before anything is final. An
// error keeps every saved page. The checkpoint it returns replaces the old one.
type acceptRecovery func(seo.CrawlCheckpoint, Recovery) (seo.CrawlCheckpoint, error)

// recoveryPlan repeats an accepted recovery inside the write that resumes a run.
type recoveryPlan struct {
	id     int64
	accept acceptRecovery
}

// RecoverRun turns a run that ended early into a paused one. It discards only
// the unfinished tail.
func (db *DB) RecoverRun(id int64, accept acceptRecovery) (*Recovery, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out, err := recoverRun(tx, id, accept)
	if out == nil || err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// PlanRecovery returns the checkpoint that RecoverRun would leave, without a
// change to the database. ResumeRun carries the plan out.
func (db *DB) PlanRecovery(id int64, accept acceptRecovery) (*seo.CrawlCheckpoint, *Recovery, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var from, next seo.CrawlCheckpoint
	out, err := recoverRun(tx, id, func(c seo.CrawlCheckpoint, r Recovery) (seo.CrawlCheckpoint, error) {
		from = c
		var err error
		next, err = accept(c, r)
		return next, err
	})
	if out == nil || err != nil {
		return nil, nil, err
	}
	db.plan = &recoveryPlan{id, func(c seo.CrawlCheckpoint, r Recovery) (seo.CrawlCheckpoint, error) {
		if c.ConfigHash != from.ConfigHash || !bytes.Equal(c.Payload, from.Payload) || !reflect.DeepEqual(r, *out) {
			return c, errors.New("the run changed in the meantime. Try again")
		}
		return next, nil
	}}
	return &next, out, nil
}

// recoverRun verifies the restored checkpoint against the stored row counts and
// digest. It returns nil for a run that has nothing to recover.
func recoverRun(tx *sql.Tx, id int64, accept acceptRecovery) (*Recovery, error) {
	var state string
	err := tx.QueryRow(`SELECT state FROM runs JOIN crawl_recovery ON id=run_id WHERE id=?`, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	run := &Run{ID: id, State: state}
	if err := checkRunOwner(tx, run); err != nil {
		return nil, err
	}
	if run.State != "failed" && run.State != "stopped" {
		return nil, nil
	}
	out := new(Recovery)
	if err := tx.QueryRow(`SELECT (SELECT count(*) FROM saved_pages WHERE run_id=?1)-saved,attempted FROM crawl_recovery WHERE run_id=?1`, id).Scan(&out.Pages, &out.Attempts); err != nil {
		return nil, err
	}
	if err := out.readRequests(tx, id); err != nil {
		return nil, err
	}
	for _, q := range []string{
		`UPDATE runs SET state='paused',failed_at=NULL,paused_at=datetime('now'),
 (discovered,scheduled,attempted,saved_pages,failed_attempts,depth_reached)=
 (SELECT discovered,scheduled,attempted,saved,failed,depth FROM crawl_recovery WHERE run_id=?1) WHERE id=?1`,
		`DELETE FROM url_attempts WHERE run_id=?1 AND id IN (SELECT id FROM url_attempts WHERE run_id=?1 ORDER BY id LIMIT -1 OFFSET (SELECT attempted FROM runs WHERE id=?1))`,
		`DELETE FROM saved_pages WHERE run_id=?1 AND id IN (SELECT id FROM saved_pages WHERE run_id=?1 ORDER BY id LIMIT -1 OFFSET (SELECT saved_pages FROM runs WHERE id=?1))`,
		`DELETE FROM links WHERE run_id=?1 AND source_url NOT IN (SELECT normalized_url FROM saved_pages WHERE run_id=?1)`,
		`DELETE FROM render_observations WHERE run_id=?1 AND url NOT IN (SELECT normalized_url FROM saved_pages WHERE run_id=?1)`,
		`DELETE FROM issues WHERE run_id=?`, `DELETE FROM issue_evaluations WHERE run_id=?`,
		`INSERT OR REPLACE INTO crawl_coverage SELECT run_id,normalization,'paused',coverage FROM crawl_recovery WHERE run_id=?`,
		`INSERT INTO crawl_checkpoints SELECT run_id,version,config_sha256,payload_json,digest FROM crawl_recovery WHERE run_id=?`,
		`DELETE FROM crawl_recovery WHERE run_id=?`,
	} {
		if _, err = tx.Exec(q, id); err != nil {
			return nil, err
		}
	}
	cp, err := readCheckpoint(tx, id)
	if err != nil {
		return nil, err
	}
	if cp == nil {
		return nil, fmt.Errorf("run %d has no durable checkpoint", id)
	}
	next, err := accept(*cp, *out)
	if err != nil {
		return nil, err
	}
	if err := validateCheckpoint(next); err != nil {
		return nil, err
	}
	var m seo.RunMetrics
	var config, normalization string
	var coverage []byte
	if err := tx.QueryRow(`SELECT config_json,discovered,scheduled,attempted,saved_pages,failed_attempts,depth_reached,normalization_version,dispositions_json
 FROM runs JOIN crawl_coverage ON run_id=id WHERE id=?`, id).Scan(&config, &m.Discovered, &m.Scheduled, &m.Attempted, &m.SavedPages, &m.FailedAttempts, &m.DepthReached, &normalization, &coverage); err != nil {
		return nil, err
	}
	if _, err := tx.Exec("UPDATE crawl_checkpoints SET payload_json=?,digest=? WHERE run_id=?", string(next.Payload), checkpointDigest(id, next, m, config, normalization, coverage), id); err != nil {
		return nil, err
	}
	return out, nil
}
