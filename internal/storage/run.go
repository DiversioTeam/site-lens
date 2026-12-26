package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Run represents a single crawl execution with explicit lifecycle state.
type Run struct {
	ID     int64  `json:"id"`
	SiteID int64  `json:"site_id"`
	State  string `json:"state"` // queued | running | paused | stopping | stopped | failed | completed

	// Configuration snapshot
	ConfigJSON string `json:"config_json"`

	// Explicit metrics
	Discovered     int `json:"discovered"`
	Scheduled      int `json:"scheduled"`
	Attempted      int `json:"attempted"`
	SavedPages     int `json:"saved_pages"`
	FailedAttempts int `json:"failed_attempts"`
	DepthReached   int `json:"depth_reached"`

	FailedAt    *string `json:"failed_at,omitempty"`
	StartedAt   *string `json:"started_at,omitempty"`
	PausedAt    *string `json:"paused_at,omitempty"`
	ResumedAt   *string `json:"resumed_at,omitempty"`
	StoppedAt   *string `json:"stopped_at,omitempty"`
	CompletedAt *string `json:"completed_at,omitempty"`

	CheckpointJSON *string `json:"checkpoint_json,omitempty"`
	CreatedAt      string  `json:"created_at"`
}

// CreateRun creates a new run in 'queued' state.
func (db *DB) CreateRun(siteID int64, configJSON string) (*Run, error) {
	return db.CreateRunWithDiscovery(siteID, configJSON, nil)
}

// CreateRunWithDiscovery atomically freezes the inputs that produced the
// queue. A failed inventory write must not leave an orphaned queued run.
func (db *DB) CreateRunWithDiscovery(siteID int64, configJSON string, d *seo.Discovery) (*Run, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	r := &Run{}
	err = tx.QueryRow(`
		INSERT INTO runs (site_id, config_json, state)
		VALUES (?, ?, 'queued')
		RETURNING id, site_id, state, config_json,
			discovered, scheduled, attempted, saved_pages, failed_attempts, depth_reached,
			failed_at, started_at, paused_at, resumed_at, stopped_at, completed_at,
			checkpoint_json, created_at
	`, siteID, configJSON).Scan(
		&r.ID, &r.SiteID, &r.State, &r.ConfigJSON,
		&r.Discovered, &r.Scheduled, &r.Attempted, &r.SavedPages, &r.FailedAttempts, &r.DepthReached,
		&r.FailedAt, &r.StartedAt, &r.PausedAt, &r.ResumedAt, &r.StoppedAt, &r.CompletedAt,
		&r.CheckpointJSON, &r.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err = saveRunDiscovery(tx, r.ID, d); err != nil {
		return nil, fmt.Errorf("save discovery: %w", err)
	}
	if err = recordOwner(tx, r.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}

// GetRun retrieves a run by ID.
func (db *DB) GetRun(id int64) (*Run, error) {
	r := &Run{}
	err := db.conn.QueryRow(`
		SELECT id, site_id, state, COALESCE(config_json,''),
			discovered, scheduled, attempted, saved_pages, failed_attempts, depth_reached,
			failed_at, started_at, paused_at, resumed_at, stopped_at, completed_at,
			checkpoint_json, created_at
		FROM runs WHERE id = ?
	`, id).Scan(
		&r.ID, &r.SiteID, &r.State, &r.ConfigJSON,
		&r.Discovered, &r.Scheduled, &r.Attempted, &r.SavedPages, &r.FailedAttempts, &r.DepthReached,
		&r.FailedAt, &r.StartedAt, &r.PausedAt, &r.ResumedAt, &r.StoppedAt, &r.CompletedAt,
		&r.CheckpointJSON, &r.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, db.checkOwner(r)
}

// ListRuns returns runs for a site, most recent first.
func (db *DB) ListRuns(siteID int64) ([]*Run, error) {
	rows, err := db.conn.Query(`
		SELECT id, site_id, state, COALESCE(config_json,''),
			discovered, scheduled, attempted, saved_pages, failed_attempts, depth_reached,
			failed_at, started_at, paused_at, resumed_at, stopped_at, completed_at,
			checkpoint_json, created_at
		FROM runs WHERE site_id = ? ORDER BY created_at DESC
	`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := rows.Scan(
			&r.ID, &r.SiteID, &r.State, &r.ConfigJSON,
			&r.Discovered, &r.Scheduled, &r.Attempted, &r.SavedPages, &r.FailedAttempts, &r.DepthReached,
			&r.FailedAt, &r.StartedAt, &r.PausedAt, &r.ResumedAt, &r.StoppedAt, &r.CompletedAt,
			&r.CheckpointJSON, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	for _, r := range runs {
		if err := db.checkOwner(r); err != nil {
			return nil, err
		}
	}
	return runs, rows.Err()
}

// TransitionRun attempts an atomic state transition.
// Returns the updated run or an error if the transition is invalid.
// Valid transitions:
//
//	queued   -> running
//	running  -> paused | stopping
//	stopping -> stopped
//	paused   -> running
//	running  -> completed
//	running  -> failed
func (db *DB) TransitionRun(id int64, from, to string) (*Run, error) {
	var result sql.Result
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	switch {
	case from == "queued" && to == "running":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, started_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "running" && to == "paused":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, paused_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "paused" && to == "running":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, resumed_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "running" && to == "stopping":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "stopping" && to == "stopped":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, stopped_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "running" && to == "completed":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, completed_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	case from == "running" && to == "failed":
		result, err = tx.Exec(`
			UPDATE runs SET state = ?, failed_at = datetime('now')
			WHERE id = ? AND state = ?
		`, to, id, from)

	default:
		return nil, fmt.Errorf("run %d: invalid transition from %s to %s", id, from, to)
	}

	if err != nil {
		return nil, err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return nil, fmt.Errorf("run %d: cannot transition from %s to %s (state mismatch or already transitioned)", id, from, to)
	}

	if to == "completed" || to == "stopped" {
		if _, err = tx.Exec("DELETE FROM crawl_recovery WHERE run_id=?", id); err != nil {
			return nil, err
		}
	}
	if to == "running" {
		if err := recordOwner(tx, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return db.GetRun(id)
}

// UpdateRunMetrics updates the run's counters and optionally its checkpoint.
// Pass an empty string for checkpointJSON to leave the existing checkpoint untouched.
func (db *DB) UpdateRunMetrics(id int64, discovered, scheduled, attempted, savedPages, failedAttempts, depthReached int, checkpointJSON string) error {
	if checkpointJSON == "" {
		_, err := db.conn.Exec(`
			UPDATE runs SET
				discovered = ?, scheduled = ?, attempted = ?, saved_pages = ?,
				failed_attempts = ?, depth_reached = ?
			WHERE id = ?
		`, discovered, scheduled, attempted, savedPages, failedAttempts, depthReached, id)
		return err
	}
	_, err := db.conn.Exec(`
		UPDATE runs SET
			discovered = ?, scheduled = ?, attempted = ?, saved_pages = ?,
			failed_attempts = ?, depth_reached = ?,
			checkpoint_json = ?
		WHERE id = ?
	`, discovered, scheduled, attempted, savedPages, failedAttempts, depthReached, checkpointJSON, id)
	return err
}

// SetRunState sets the run state directly (for initialization/testing).
func (db *DB) SetRunState(id int64, state string) error {
	_, err := db.conn.Exec(`UPDATE runs SET state = ? WHERE id = ?`, state, id)
	return err
}

// MarshalConfig serializes a RuntimeConfig to JSON for storage.
func MarshalConfig(cfg *seo.RuntimeConfig) (string, error) {
	data, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UnmarshalConfig deserializes a JSON string to RuntimeConfig.
func UnmarshalConfig(s string) (*seo.RuntimeConfig, error) {
	cfg := &seo.RuntimeConfig{}
	if err := json.Unmarshal([]byte(s), cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func hostID() []byte {
	name, err := os.Hostname()
	if err != nil {
		return []byte{}
	}
	id := sha256.Sum256([]byte(name))
	return id[:]
}
func recordOwner(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("INSERT OR REPLACE INTO run_owners(run_id,host,pid) VALUES(?,?,?)", id, hostID(), os.Getpid())
	return err
}

// Report a dead local writer without modifying read-only snapshots. Never
// infer death from elapsed time, a foreign machine or missing legacy data.
func (db *DB) checkOwner(r *Run) error { return checkRunOwner(db.conn, r) }
func checkRunOwner(q checkpointReader, r *Run) error {
	if r.State != "queued" && r.State != "running" && r.State != "stopping" {
		return nil
	}
	var pid int
	host := hostID()
	if len(host) == 0 {
		return nil
	}
	err := q.QueryRow("SELECT pid FROM run_owners WHERE run_id=? AND host=?", r.ID, host).Scan(&pid)
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	defer process.Release()
	if err := process.Signal(syscall.Signal(0)); !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
		return nil
	}
	r.State = "stopped"
	return q.QueryRow(`SELECT count(*),count(CASE WHEN error_type NOT IN ('','redirect') THEN 1 END),
 (SELECT count(*) FROM saved_pages WHERE run_id=?) FROM url_attempts WHERE run_id=?`, r.ID, r.ID).Scan(&r.Attempted, &r.FailedAttempts, &r.SavedPages)
}

// FinishSetup freezes the settled seed and the evidence that built the queue.
func (db *DB) FinishSetup(id, siteID int64, config string, discovery *seo.Discovery) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var updated int64
	if err = tx.QueryRow("UPDATE runs SET site_id=?,config_json=? WHERE id=? AND state='queued' RETURNING id", siteID, config, id).Scan(&updated); err != nil {
		return err
	}
	if err = saveRunDiscovery(tx, id, discovery); err != nil {
		return err
	}
	return tx.Commit()
}
