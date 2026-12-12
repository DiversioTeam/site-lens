package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func validatePassages(set seo.PassageSet) error {
	for i, p := range set.Items {
		hash, err := hex.DecodeString(p.Hash)
		if p.Order != i+1 || p.Kind == "" || err != nil || len(hash) != sha256.Size {
			return fmt.Errorf("invalid metadata for passage %d", i+1)
		}
		if p.Excluded {
			if p.Text != "" || len(p.Links) > 0 {
				return fmt.Errorf("excluded passage %d contains text or links", i+1)
			}
			continue
		}
		if p.Text == "" || sha256.Sum256([]byte(p.Text)) != [sha256.Size]byte(hash) {
			return fmt.Errorf("text hash mismatch for passage %d", i+1)
		}
	}
	return nil
}

func insertPassages(tx *sql.Tx, pageID int64, set seo.PassageSet) error {
	if err := validatePassages(set); err != nil {
		return err
	}
	raw, err := json.Marshal(set)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO page_passages (page_id,payload_json) VALUES (?,?)", pageID, string(raw))
	return err
}

// ListPassages returns saved-page ID to passage evidence, without rebuilding
// unknown historical snapshots from truncated main text.
func (db *DB) ListPassages(runID int64) (map[int64]seo.PassageSet, error) {
	rows, err := db.conn.Query(`SELECT p.id, s.payload_json FROM saved_pages p JOIN page_passages s ON s.page_id = p.id WHERE p.run_id=? ORDER BY p.id`, runID)
	if isMissingTableError(err, "page_passages") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]seo.PassageSet)
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		set, err := decodeExtractionJSON[*seo.PassageSet]("page_passages", raw)
		if err != nil || set == nil {
			return nil, fmt.Errorf("invalid passage evidence for page %d", id)
		}
		if err := validatePassages(*set); err != nil {
			return nil, fmt.Errorf("page %d: %w", id, err)
		}
		out[id] = *set
	}
	return out, rows.Err()
}
