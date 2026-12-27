package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func validateDiscovery(d *seo.Discovery) error {
	if d.Version != 1 {
		return fmt.Errorf("unsupported discovery version %d", d.Version)
	}
	for _, m := range d.Memberships {
		if m.URL == "" || m.Manifest < 0 || m.Manifest >= len(d.Manifests) || m.Position < 1 || m.Position > d.Manifests[m.Manifest].Count {
			return errors.New("invalid manifest membership")
		}
	}
	return nil
}

func saveRunDiscovery(tx *sql.Tx, runID int64, d *seo.Discovery) error {
	if d == nil {
		return nil
	}
	if err := validateDiscovery(d); err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO run_discovery(run_id,evidence_json) VALUES (?,?) ON CONFLICT(run_id) DO UPDATE SET evidence_json=excluded.evidence_json", runID, string(raw))
	return err
}

func (db *DB) RunDiscovery(runID int64) (*seo.Discovery, error) {
	var raw string
	err := db.conn.QueryRow("SELECT evidence_json FROM run_discovery WHERE run_id=?", runID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || (err != nil && isMissingTableError(err, "run_discovery")) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d seo.Discovery
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, fmt.Errorf("decode discovery: %w", err)
	}
	if err = validateDiscovery(&d); err != nil {
		return nil, err
	}
	// An earlier version may have saved a key that is hidden today.
	hide := func(addresses ...*string) {
		for _, a := range addresses {
			*a = normalize.RedactURL(*a)
		}
	}
	for i := range d.Inventory {
		r := &d.Inventory[i]
		hide(&r.URL, &r.Preferred, &r.MigrationTarget)
		for j := range r.Aliases {
			hide(&r.Aliases[j])
		}
	}
	for i := range d.Manifests {
		m := &d.Manifests[i]
		hide(&m.URL, &m.WrittenURL, &m.FinalURL, &m.Parent)
	}
	for i := range d.Memberships {
		m := &d.Memberships[i]
		hide(&m.URL, &m.ReadURL)
		for j := range m.Alternates {
			hide(&m.Alternates[j].URL)
		}
	}
	return &d, nil
}

// UpdateDiscovery records the result of resuming interrupted sitemap setup.
func (db *DB) UpdateDiscovery(id int64, d *seo.Discovery) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = saveRunDiscovery(tx, id, d); err != nil {
		return err
	}
	return tx.Commit()
}
