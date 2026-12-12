package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// SaveProviderPolicy freezes the original decisions. A later release must
// never replace an old registry or interpret an old crawl as a new fetch.
func (db *DB) SaveProviderPolicy(runID int64, snapshot seo.ProviderPolicySnapshot) error {
	if runID <= 0 || snapshot.RegistryVersion == "" || snapshot.RegistryHash == "" || snapshot.AsOf == "" {
		return fmt.Errorf("missing provider policy provenance")
	}
	if len(snapshot.Registry) == 0 || seo.ProviderRegistryHash(snapshot.Registry) != snapshot.RegistryHash {
		return fmt.Errorf("provider registry fingerprint mismatch")
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = db.conn.Exec("INSERT INTO provider_policies (run_id,snapshot_json) VALUES (?,?)", runID, string(data))
	return err
}

func (db *DB) ProviderPolicy(runID int64) (*seo.ProviderPolicySnapshot, error) {
	var raw string
	err := db.conn.QueryRow("SELECT snapshot_json FROM provider_policies WHERE run_id=?", runID).Scan(&raw)
	if err == sql.ErrNoRows || (err != nil && isMissingTableError(err, "provider_policies")) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result seo.ProviderPolicySnapshot
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, fmt.Errorf("decode provider policy: %w", err)
	}
	return &result, nil
}
