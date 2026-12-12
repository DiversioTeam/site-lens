package storage

import "fmt"

const stringDefaultLinkPlacement = "body"

// Link represents one deduplicated source→target edge within a crawl run.
// The database uniqueness key is (run_id, source_url, target_url, placement),
// so repeated links in the same page section collapse to one stored edge.
type Link struct {
	ID           int64  `json:"id,omitempty"`
	RunID        int64  `json:"run_id"`
	SourceURL    string `json:"source_url"`
	TargetURL    string `json:"target_url"`
	AnchorText   string `json:"anchor_text,omitempty"`
	IsInternal   bool   `json:"is_internal"`
	TargetDomain string `json:"target_domain,omitempty"`
	Placement    string `json:"placement"`
	TargetStatus *int   `json:"target_status,omitempty"`
	TargetExists *bool  `json:"target_exists,omitempty"`
}

// InsertLinks batch-inserts deduplicated link edges.
//
// First principle: reports usually need to know "this page links to that page"
// before they need every repeated occurrence. The links table therefore stores
// unique edges and lets SQLite ignore duplicates with the same:
//
//	(run_id, source_url, target_url, placement)
//
// Supply each source's complete links in document order. The occurrence
// table stores anchor variants in the same transaction as unique edges.
func (db *DB) InsertLinks(links []Link) (int, error) {
	if len(links) == 0 {
		return 0, nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO links (
			run_id, source_url, target_url, anchor_text,
			is_internal, target_domain, placement
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for i := range links {
		link := &links[i]
		placement := link.Placement
		if placement == "" {
			placement = stringDefaultLinkPlacement
		}
		isInternal := 0
		if link.IsInternal {
			isInternal = 1
		}

		result, err := stmt.Exec(
			link.RunID, link.SourceURL, link.TargetURL, nullStr(link.AnchorText),
			isInternal, nullStr(link.TargetDomain), placement,
		)
		if err != nil {
			return inserted, fmt.Errorf("insert link %q -> %q: %w", link.SourceURL, link.TargetURL, err)
		}
		n, _ := result.RowsAffected()
		if n > 0 {
			inserted++
		}
	}

	if err := insertGraphAnchors(tx, links); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return inserted, err
	}
	return inserted, nil
}

// ListLinks returns stored link edges for a run in insertion order.
func (db *DB) ListLinks(runID int64) ([]Link, error) {
	rows, err := db.conn.Query(`
		SELECT id, run_id, source_url, target_url, COALESCE(anchor_text,''),
			is_internal, COALESCE(target_domain,''), placement,
			target_status, target_exists
		FROM links WHERE run_id = ? ORDER BY id
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []Link
	for rows.Next() {
		var link Link
		var isInternal int
		var targetExists *int
		if err := rows.Scan(
			&link.ID, &link.RunID, &link.SourceURL, &link.TargetURL, &link.AnchorText,
			&isInternal, &link.TargetDomain, &link.Placement,
			&link.TargetStatus, &targetExists,
		); err != nil {
			return nil, err
		}
		link.IsInternal = isInternal == 1
		if targetExists != nil {
			v := *targetExists == 1
			link.TargetExists = &v
		}
		links = append(links, link)
	}
	return links, rows.Err()
}
