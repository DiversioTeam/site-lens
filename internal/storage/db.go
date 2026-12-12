// Package storage provides the SQLite persistence layer.
package storage

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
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
	if path == ":memory:" {
		return OpenTemp()
	}
	uri, err := sqliteFileURI(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	conn, err := sql.Open("sqlite", uri+"?_journal_mode=WAL&_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	// Enable WAL and foreign keys at connection level too (belt and suspenders)
	if _, err := conn.Exec("PRAGMA journal_mode=WAL"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	db := &DB{conn: conn, path: path}

	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return db, nil
}

// OpenTemp opens an in-memory database for testing.
func OpenTemp() (*DB, error) {
	conn, err := sql.Open("sqlite", ":memory:?_journal_mode=WAL&_foreign_keys=on")
	if err != nil {
		return nil, fmt.Errorf("open in-memory db: %w", err)
	}

	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		conn.Close()
		return nil, err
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
