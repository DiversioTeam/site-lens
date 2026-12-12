package storage

// ValidatorCount reports coverage without exposing opaque server tokens.
func (db *DB) ValidatorCount(runID int64) (int, error) {
	var n int
	err := db.conn.QueryRow("SELECT count(*) FROM page_validators WHERE run_id=?", runID).Scan(&n)
	return n, err
}
