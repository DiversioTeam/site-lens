package storage

import (
	"database/sql"
)

// Site represents a domain/URL scope within a project.
type Site struct {
	ID         int64   `json:"id"`
	ProjectID  int64   `json:"project_id"`
	BaseURL    string  `json:"base_url"`
	BaseDomain string  `json:"base_domain"`
	Label      *string `json:"label,omitempty"`
	CreatedAt  string  `json:"created_at"`
}

// CreateSite inserts a new site within a project.
func (db *DB) CreateSite(projectID int64, baseURL, baseDomain, label string) (*Site, error) {
	s := &Site{}
	err := db.conn.QueryRow(`
		INSERT INTO sites (project_id, base_url, base_domain, label)
		VALUES (?, ?, ?, ?)
		RETURNING id, project_id, base_url, base_domain, COALESCE(label,''), created_at
	`, projectID, baseURL, baseDomain, label).Scan(
		&s.ID, &s.ProjectID, &s.BaseURL, &s.BaseDomain, &s.Label, &s.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// GetSite retrieves a site by ID.
func (db *DB) GetSite(id int64) (*Site, error) {
	s := &Site{}
	err := db.conn.QueryRow(`
		SELECT id, project_id, base_url, base_domain, COALESCE(label,''), created_at
		FROM sites WHERE id = ?
	`, id).Scan(
		&s.ID, &s.ProjectID, &s.BaseURL, &s.BaseDomain, &s.Label, &s.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ListSites returns all sites for a project.
func (db *DB) ListSites(projectID int64) ([]*Site, error) {
	rows, err := db.conn.Query(`
		SELECT id, project_id, base_url, base_domain, COALESCE(label,''), created_at
		FROM sites WHERE project_id = ? ORDER BY created_at DESC
	`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []*Site
	for rows.Next() {
		s := &Site{}
		if err := rows.Scan(&s.ID, &s.ProjectID, &s.BaseURL, &s.BaseDomain, &s.Label, &s.CreatedAt); err != nil {
			return nil, err
		}
		sites = append(sites, s)
	}
	return sites, rows.Err()
}

// DeleteSite deletes a site and all associated data (CASCADE).
func (db *DB) DeleteSite(id int64) error {
	result, err := db.conn.Exec(`DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ResolveSite uses a single write statement so two new crawls share a site.
func (db *DB) ResolveSite(projectID int64, baseURL, domain string) (*Site, error) {
	_, err := db.conn.Exec(`INSERT INTO sites(project_id,base_url,base_domain)
SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM sites WHERE project_id=? AND base_domain=?)`, projectID, baseURL, domain, projectID, domain)
	if err != nil {
		return nil, err
	}
	var id int64
	if err = db.conn.QueryRow("SELECT id FROM sites WHERE project_id=? AND base_domain=? ORDER BY id LIMIT 1", projectID, domain).Scan(&id); err != nil {
		return nil, err
	}
	return db.GetSite(id)
}

// MoveSite gives a site the other form of its address, so what somebody
// imported for it stays with its first crawl. Imported observations belong to a
// property with the old address, so such a site keeps it. It also leaves a site alone when a run
// other than runID read something there, or can still do so.
func (db *DB) MoveSite(projectID, runID int64, from, baseURL, to string) error {
	_, err := db.conn.Exec(`UPDATE sites SET base_url=?4,base_domain=?5 WHERE project_id=?1 AND base_domain=?3
 AND NOT EXISTS(SELECT 1 FROM runs r WHERE r.site_id=sites.id AND r.id!=?2 AND (r.state NOT IN ('failed','stopped','completed')
  OR EXISTS(SELECT 1 FROM saved_pages WHERE run_id=r.id)))
 AND NOT EXISTS(SELECT 1 FROM observation_sets o WHERE o.site_id=sites.id)
 AND NOT EXISTS(SELECT 1 FROM sites s WHERE s.project_id=?1 AND s.base_domain=?5)`, projectID, runID, from, baseURL, to)
	return err
}

// DropUnusedSite removes a site that nothing refers to.
func (db *DB) DropUnusedSite(id int64) error {
	_, err := db.conn.Exec(`DELETE FROM sites WHERE id=?1
 AND NOT EXISTS(SELECT 1 FROM runs WHERE site_id=?1)
 AND NOT EXISTS(SELECT 1 FROM analytics_snapshots WHERE site_id=?1)
 AND NOT EXISTS(SELECT 1 FROM site_ai_checks WHERE site_id=?1)
 AND NOT EXISTS(SELECT 1 FROM observation_sets WHERE site_id=?1)`, id)
	return err
}
