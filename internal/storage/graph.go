package storage

import (
	"database/sql"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const graphSchema = `
CREATE TABLE IF NOT EXISTS link_occurrences (
    link_id INTEGER NOT NULL REFERENCES links(id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK(position>0),
    anchor_text TEXT NOT NULL,
    PRIMARY KEY(link_id,position)
) WITHOUT ROWID;
`

// InsertLinks receives the complete set of extracted links for each source
// in DOM order. Preserve repeated text and placement without changing edge
// uniqueness, atomicity or the return count on a duplicate batch.
func insertGraphAnchors(tx *sql.Tx, links []Link) error {
	stmt, err := tx.Prepare(`INSERT INTO link_occurrences(link_id,position,anchor_text)
SELECT id,?,? FROM links WHERE run_id=? AND source_url=? AND target_url=? AND placement=?
ON CONFLICT(link_id,position) DO NOTHING`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	type key struct {
		run    int64
		source string
	}
	positions := make(map[key]int)
	for _, link := range links {
		k := key{link.RunID, link.SourceURL}
		positions[k]++
		if link.Placement == "" {
			link.Placement = stringDefaultLinkPlacement
		}
		if _, err := stmt.Exec(positions[k], normalize.Redact(link.AnchorText), link.RunID, link.SourceURL, link.TargetURL, link.Placement); err != nil {
			return fmt.Errorf("record link occurrence: %w", err)
		}
	}
	return nil
}

// VisitGraphAnchors streams occurrences from the original link evidence.
// Old HTTP links of HTTPS pages are included and are not internal.
// The bool signals whether the optional table existed. A mixed-age database
// still exposes each older edge once, with unknown position.
func (db *DB) VisitGraphAnchors(runID int64, visit func(anchor seo.GraphAnchor, internal bool)) (bool, error) {
	rows, err := db.conn.Query(`SELECT l.source_url,l.target_url,l.placement,COALESCE(o.position,0),COALESCE(o.anchor_text,l.anchor_text,''),l.is_internal
FROM links l LEFT JOIN link_occurrences o ON o.link_id=l.id
WHERE l.run_id=? AND (l.is_internal=1 OR l.source_url LIKE 'https:%' AND l.target_url LIKE 'http:%') ORDER BY l.id,o.position`, runID)
	if err != nil {
		if isMissingTableError(err, "link_occurrences") {
			return false, nil
		}
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var anchor seo.GraphAnchor
		var internal bool
		if err := rows.Scan(&anchor.Source, &anchor.Target, &anchor.Placement, &anchor.Position, &anchor.Text, &internal); err != nil {
			return false, err
		}
		anchor.Source = normalize.RedactURL(anchor.Source)
		anchor.Target = normalize.RedactURL(anchor.Target)
		anchor.Text = normalize.Redact(anchor.Text)
		visit(anchor, internal)
	}
	return true, rows.Err()
}
