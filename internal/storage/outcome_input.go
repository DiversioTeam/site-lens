package storage

import (
	"database/sql"
	"errors"
	"fmt"
)

// OutcomeInput reads a pinned, site-bound receipt. Check the remaining
// budgets before copying a potentially large JSON value into Go or allocating
// its row slice. One SQLite statement avoids a size-check/read race.
func (db *DB) OutcomeInput(siteID, id int64, maxBytes, maxRows int) ([]byte, error) {
	var data []byte
	err := db.conn.QueryRow(`SELECT CASE
		WHEN length(CAST(payload_json AS BLOB)) > ? THEN NULL
		WHEN json_array_length(payload_json,'$.rows') > ? THEN NULL
		ELSE payload_json END
		FROM observation_sets WHERE site_id=? AND id=?`, maxBytes, maxRows, siteID, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || isMissingTableError(err, "observation_sets") {
		return nil, fmt.Errorf("observation set %d not found for this site", id)
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("observation set %d exceeds the remaining outcome byte or row budget", id)
	}
	return data, nil
}
