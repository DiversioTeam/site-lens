// Package storage provides the SQLite persistence layer.
package storage

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"

	"errors"
	"modernc.org/sqlite"
	"time"
)

// savedPagesTableName is kept as a named constant because the migration helpers
// and SQL read/write paths all refer to the same SQLite table shape. Keeping
// the table name centralized makes additive backfill code easier to read and
// less error-prone when future schema work touches the same table.
const (
	savedPagesTableName = "saved_pages"

	// savedPagesTableInfoPragmaSQL is the one schema-inspection query used by the
	// temporary additive backfill path. Keeping the exact PRAGMA text in one
	// named constant makes the migration helper read more like a tiny workflow
	// than a string-building exercise.
	savedPagesTableInfoPragmaSQL = "PRAGMA table_info(" + savedPagesTableName + ")"

	// savedPagesH1CountColumn is a scalar extraction fact used by the
	// multiple_h1 deterministic issue rule. It lives beside saved_pages.h1: h1 is
	// the first heading text, while h1_count preserves how many non-empty H1
	// elements extraction saw.
	savedPagesH1CountColumn = "h1_count"

	addSavedPagesH1CountSQL        = "ALTER TABLE " + savedPagesTableName + " ADD COLUMN " + savedPagesH1CountColumn + " INTEGER NOT NULL DEFAULT 0"
	addSavedPagesContentSignalsSQL = "ALTER TABLE " + savedPagesTableName + " ADD COLUMN " + extractionJSONFieldContentSignals + " TEXT"
	addSavedPagesAccessibilitySQL  = "ALTER TABLE " + savedPagesTableName + " ADD COLUMN " + extractionJSONFieldAccessibility + " TEXT"
)

type savedPagesAdditiveColumn struct {
	Name string
	SQL  string
}

// savedPagesAdditiveColumns is a tiny ordered migration bridge:
//
//	fresh DB: InitSQL creates every column
//	old DB:   this list adds missing safe, additive columns
//
// Keep the entries boring and append-only. Anything more complex belongs in a
// real numbered migration system.
var savedPagesAdditiveColumns = []savedPagesAdditiveColumn{
	{Name: savedPagesH1CountColumn, SQL: addSavedPagesH1CountSQL},
	{Name: extractionJSONFieldContentSignals, SQL: addSavedPagesContentSignalsSQL},
	{Name: extractionJSONFieldAccessibility, SQL: addSavedPagesAccessibilitySQL},
	{Name: "indexing_json", SQL: "ALTER TABLE saved_pages ADD COLUMN indexing_json TEXT"},
}

// DB wraps a SQLite connection with application-specific operations.
type DB struct {
	conn *sql.DB
	path string
	plan *recoveryPlan
}

// Keep a filesystem name separate from SQLite's URI options. In particular,
// a '?' in a parent directory must never redirect a write outside it.
func sqliteFileURI(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve database path: %w", err)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	return u.String(), nil
}

// Open opens (or creates) the SQLite database at the given path,
// applies the schema, and enables WAL mode.
func Open(path string) (*DB, error) {
	// Switching journal modes can return BUSY without invoking the busy handler.
	for attempt := 1; ; attempt++ {
		db, err := openOnce(path)
		var sqliteErr *sqlite.Error
		if errors.As(err, &sqliteErr) && sqliteErr.Code()&255 == 8 {
			return nil, errors.New("this database or its folder is read-only. Add --read-only if the command has it, or make both writable")
		}
		if !errors.As(err, &sqliteErr) || sqliteErr.Code()&255 != 5 {
			return db, err
		}
		if attempt == 4 {
			return nil, fmt.Errorf("the database is busy, wait for the other writer and try again")
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
}

const damagedText = "this Site Lens database is damaged or incomplete, restore a backup or choose a new path"

// Explain replaces SQLite's words for a broken file. Any other error stays.
func Explain(err error) error {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && (sqliteErr.Code()&255 == 11 || sqliteErr.Code()&255 == 26) {
		return errors.New(damagedText)
	}
	return err
}

func openOnce(path string) (*DB, error) {
	if path == ":memory:" {
		return OpenTemp()
	}
	uri, err := sqliteFileURI(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	// SQLite derives WAL and shared memory permissions from the main file.
	// Reserve new names atomically without changing the process umask.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err = f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	if err := checkDatabase(path, uri, true); err != nil {
		return nil, err
	}
	conn, err := sql.Open("sqlite", uri+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if _, err := conn.Exec(fmt.Sprintf("PRAGMA application_id=%d", applicationID)); err != nil {
		conn.Close()
		return nil, err
	}
	// WAL persists on disk. Foreign keys must be enabled on every connection.
	if _, err := conn.Exec("PRAGMA journal_mode=WAL"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}

	db := &DB{conn: conn, path: path}

	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return db, nil
}

var memoryID atomic.Uint64

// OpenTemp opens an in-memory database for testing.
func OpenTemp() (*DB, error) {
	// Each pool shares a schema internally and stays isolated from other pools.
	uri := fmt.Sprintf("file:temp-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", memoryID.Add(1))
	conn, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, fmt.Errorf("open in-memory db: %w", err)
	}

	db := &DB{conn: conn, path: ":memory:"}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, err
	}

	return db, nil
}

// Close closes the database connection.
func (db *DB) Close() error {
	return db.conn.Close()
}

// Conn returns the underlying *sql.DB for direct queries.
func (db *DB) Conn() *sql.DB {
	return db.conn
}

// Path returns the database file path.
func (db *DB) Path() string {
	return db.path
}

// migrate applies the current storage shape in the safest order we have today.
//
// First principle:
//
//	new database  -> CREATE TABLE ...
//	old database  -> keep the data, then add any missing additive columns
//
// `InitSQL()` is enough for fresh installs, but it is not enough for an older
// SQLite file that already has a `saved_pages` table from a previous version:
// `CREATE TABLE IF NOT EXISTS` will leave that old table unchanged.
//
// That is why migrate does two passes:
//
//  1. Run InitSQL() for fresh installs and idempotent indexes/tables.
//  2. Run tiny additive backfills for columns older local DBs may not have.
//
// Once Site Lens grows full numbered migrations, this helper can shrink back to
// a normal migration dispatcher. Until then, keeping the logic explicit here is
// better than surprising engineers with "no such column" at runtime.
func (db *DB) migrate() error {
	if _, err := db.conn.Exec(InitSQL()); err != nil {
		return err
	}
	if err := db.ensureSavedPagesAdditiveColumns(); err != nil {
		return err
	}
	return nil
}

// ensureSavedPagesAdditiveColumns backfills the small set of saved_pages columns
// that were added before Site Lens had a full migration framework.
//
// Why this exists:
//
//	older DB file                     newer code
//	saved_pages without column   +->  INSERT/SELECT h1_count/content_signals_json
//
// Without these ALTER statements, older local databases would open
// successfully but fail later when extraction/storage code tried to read or
// write the new facts.
//
// Keep this list additive only. Renames, type changes, and data transforms
// should move into a real numbered migration system instead of growing this
// temporary bridge.
func (db *DB) ensureSavedPagesAdditiveColumns() error {
	for _, column := range savedPagesAdditiveColumns {
		hasColumn, err := db.savedPagesHasColumn(column.Name)
		if err != nil {
			return err
		}
		if hasColumn {
			continue
		}
		if _, err := db.conn.Exec(column.SQL); err != nil {
			return fmt.Errorf("add %s.%s column: %w", savedPagesTableName, column.Name, err)
		}
	}
	return nil
}

// savedPagesHasColumn answers the only migration question Site Lens needs
// today:
//
//	"Does the already-open saved_pages table have the column newer code expects?"
//
// The helper is intentionally table-specific. Using a narrow helper here is
// easier to understand than pretending we already need a generic table/column
// migration framework.
func (db *DB) savedPagesHasColumn(columnName string) (bool, error) {
	rows, err := db.conn.Query(savedPagesTableInfoPragmaSQL)
	if err != nil {
		return false, fmt.Errorf("pragma table_info(%s): %w", savedPagesTableName, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			columnType string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultVal, &pk); err != nil {
			return false, fmt.Errorf("scan %s columns: %w", savedPagesTableName, err)
		}
		if name == columnName {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("read %s columns: %w", savedPagesTableName, err)
	}
	return false, nil
}

// SLNS. Inspect the main file without creating journals or shared memory.
// Older releases have no ID but share the saved page extraction schema.
const applicationID = 0x534c4e53

func checkDatabase(path, uri string, create bool) error {
	info, err := os.Stat(path)
	if create && (os.IsNotExist(err) || err == nil && info.Size() == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("choose a regular Site Lens database file")
	}
	known, err := recognized(uri + "?mode=ro&immutable=1")
	if err != nil || known {
		return err
	}
	// An older release that is still open can hold its first tables in the journal
	// alone. The probe above does not read that one.
	for _, suffix := range []string{"-wal", "-journal"} {
		if side, err := os.Stat(path + suffix); err == nil && side.Size() > 0 {
			if known, err := recognized(uri + "?mode=ro"); err != nil || known {
				return err
			}
			break
		}
	}
	if head := make([]byte, 100); readHead(path, head) && string(head[:16]) == "SQLite format 3\x00" && binary.BigEndian.Uint32(head[68:]) == applicationID {
		return errors.New(damagedText)
	} else if string(head[:16]) == "SQLite format 3\x00" { // 0.3.0 left no mark in the file.
		return fmt.Errorf("this file is not a Site Lens database, or it is damaged. Restore a backup, or choose a Site Lens database or a new path")
	}
	return fmt.Errorf("this file is not a Site Lens database, choose a Site Lens database or a new path")
}

func readHead(path string, head []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = io.ReadFull(f, head)
	return err == nil
}

func recognized(dsn string) (bool, error) {
	probe, err := sql.Open("sqlite", dsn)
	if err != nil {
		return false, err
	}
	defer probe.Close()
	var id int
	if probe.QueryRow("PRAGMA application_id").Scan(&id) != nil {
		return false, nil
	}
	if id != 0 {
		return id == applicationID, nil
	}
	var count int
	err = probe.QueryRow(`SELECT count(*) FROM pragma_table_info('saved_pages')
WHERE name IN ('run_id','normalized_url','raw_url','status_code','robots_meta','meta_tags_json','text_hash','js_rendered')
AND EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='saved_pages')`).Scan(&count)
	return err == nil && count == 8, nil
}
