package storage

// VisitOverlapText uses URL order for stable sampling. Do not copy an
// oversized or already truncated document into the analysis process.
// As with the passage reader, the visitor must not open nested queries.
func (db *DB) VisitOverlapText(runID int64, maxBytes int, visit func(id int64, text string, truncated bool) bool) error {
	rows, err := db.conn.Query(`SELECT id,
	CASE WHEN main_text_truncated=0 AND length(CAST(main_text AS BLOB))<=? THEN main_text ELSE '' END,
	main_text_truncated!=0 OR COALESCE(length(CAST(main_text AS BLOB)),0)>?
	FROM saved_pages WHERE run_id=? ORDER BY normalized_url,id`, maxBytes, maxBytes, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var text string
		var truncated bool
		if err := rows.Scan(&id, &text, &truncated); err != nil {
			return err
		}
		if !visit(id, text, truncated) {
			break
		}
	}
	return rows.Err()
}
