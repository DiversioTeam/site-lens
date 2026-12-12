package storage

import (
	"database/sql"
	"fmt"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// VisitEntityEvidence streams saved blocks in page order. One page of passage
// text at a time avoids keeping a second copy of the whole crawl in memory.
// Callbacks must not start nested queries on the same database.
func (db *DB) VisitEntityEvidence(runID int64, visit func(id int64, blocks []seo.JSONLDRecord, passages *seo.PassageSet) error) error {
	rows, err := db.conn.Query(`SELECT p.id, p.json_ld_json, CASE
		WHEN s.page_id IS NULL THEN NULL
		WHEN p.json_ld_json IS NULL OR p.json_ld_json='' THEN '{}'
		ELSE s.payload_json END
		FROM saved_pages p LEFT JOIN page_passages s ON s.page_id=p.id
		WHERE p.run_id=? ORDER BY p.id`, runID)
	if isMissingTableError(err, "page_passages") {
		rows, err = db.conn.Query(`SELECT id,json_ld_json,NULL FROM saved_pages WHERE run_id=? ORDER BY id`, runID)
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var scripts, raw sql.NullString
		if err := rows.Scan(&id, &scripts, &raw); err != nil {
			return err
		}
		blocks, err := decodeExtractionJSON[[]seo.JSONLDRecord](extractionJSONFieldJSONLD, scripts.String)
		if err != nil {
			return fmt.Errorf("page %d JSON-LD: %w", id, err)
		}
		var passages *seo.PassageSet
		if raw.Valid {
			passages, err = decodeExtractionJSON[*seo.PassageSet]("page_passages", raw.String)
			if err != nil || passages == nil {
				return fmt.Errorf("page %d has invalid passage JSON", id)
			}
			if err := validatePassages(*passages); err != nil {
				return fmt.Errorf("page %d: %w", id, err)
			}
		}
		if err := visit(id, blocks, passages); err != nil {
			return err
		}
	}
	return rows.Err()
}
