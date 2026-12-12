package storage

import (
	"database/sql"
	"fmt"
	"strings"
)

// PassageIndex is a temporary SQLite connection scoped to a single benchmark.
// No FTS extension is loaded dynamically and the crawl database stays read-only.
type PassageIndex struct{ db *sql.DB }

type PassageEntry struct {
	Title, Section, Text, Locale string
}

func NewPassageIndex(entries []PassageEntry) (*PassageIndex, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := indexEntries(db, entries); err != nil {
		db.Close()
		return nil, fmt.Errorf("create in-memory FTS5 index: %w", err)
	}
	return &PassageIndex{db}, nil
}

func indexEntries(db *sql.DB, entries []PassageEntry) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE VIRTUAL TABLE passages USING fts5(title,section,body,locale UNINDEXED,tokenize='unicode61')`); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO passages(rowid,title,section,body,locale) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, p := range entries {
		if _, err := stmt.Exec(i+1, p.Title, p.Section, p.Text, strings.ToLower(p.Locale)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *PassageIndex) Close() error { return p.db.Close() }

// Search streams passage indices in ranked order. The exact baseline requires
// all terms, BM25 allows alternatives. Ties follow the caller's stable order.
func (p *PassageIndex) Search(terms []string, locale string, bm25 bool, visit func(int) bool) error {
	if len(terms) == 0 {
		return fmt.Errorf("empty retrieval query")
	}
	quoted := make([]string, len(terms))
	for i, t := range terms {
		quoted[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	join, order := " AND ", "rowid"
	if bm25 {
		join, order = " OR ", "bm25(passages,5.0,3.0,1.0),rowid"
	}
	rows, err := p.db.Query("SELECT rowid FROM passages WHERE passages MATCH ? AND locale=? ORDER BY "+order, strings.Join(quoted, join), strings.ToLower(locale))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if !visit(id - 1) {
			break
		}
	}
	return rows.Err()
}
