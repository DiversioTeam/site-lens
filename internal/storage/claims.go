package storage

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ClaimPassages reads only the named saved page and verifies its stored order
// and text hashes. An older crawl without passage evidence stays unknown.
func (db *DB) ClaimPassages(runID, pageID int64, key string) (*seo.PassageSet, error) {
	var raw []byte
	err := db.conn.QueryRow(`SELECT CASE WHEN length(CAST(v.payload_json AS BLOB))<=4194304 THEN v.payload_json END
	FROM page_passages v JOIN saved_pages p ON p.id=v.page_id
	WHERE p.run_id=? AND p.id=? AND p.normalized_url=?`, runID, pageID, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || isMissingTableError(err, "page_passages") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := decodeExtractionJSON[*seo.PassageSet]("claim passages", string(raw))
	if err != nil || p == nil || len(p.Items) > 512 || validatePassages(*p) != nil {
		return nil, fmt.Errorf("invalid or oversized claim evidence for page %d", pageID)
	}
	for _, item := range p.Items {
		if len(item.Text) > 4096 || len(item.Section) > 256 || len(item.Links) > 12 {
			return nil, fmt.Errorf("invalid claim passage bounds for page %d", pageID)
		}
	}
	return p, nil
}
