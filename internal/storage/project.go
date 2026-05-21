package storage

import (
	"database/sql"
)

// Project represents a top-level organizational unit.
type Project struct {
	ID          int64   `json:"id"`
	Slug        string  `json:"slug"`
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

// CreateProject inserts a new project and returns it.
func (db *DB) CreateProject(slug, name, description string) (*Project, error) {
	p := &Project{}
	err := db.conn.QueryRow(`
		INSERT INTO projects (slug, name, description)
		VALUES (?, ?, ?)
		RETURNING id, slug, name, description, created_at, updated_at
	`, slug, name, description).Scan(
		&p.ID, &p.Slug, &p.Name, &p.Description, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// GetProject retrieves a project by ID.
func (db *DB) GetProject(id int64) (*Project, error) {
	p := &Project{}
	err := db.conn.QueryRow(`
		SELECT id, slug, name, COALESCE(description,''), created_at, updated_at
		FROM projects WHERE id = ?
	`, id).Scan(
		&p.ID, &p.Slug, &p.Name, &p.Description, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// GetProjectBySlug retrieves a project by slug.
func (db *DB) GetProjectBySlug(slug string) (*Project, error) {
	p := &Project{}
	err := db.conn.QueryRow(`
		SELECT id, slug, name, COALESCE(description,''), created_at, updated_at
		FROM projects WHERE slug = ?
	`, slug).Scan(
		&p.ID, &p.Slug, &p.Name, &p.Description, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ListProjects returns all projects, most recently updated first.
func (db *DB) ListProjects() ([]*Project, error) {
	rows, err := db.conn.Query(`
		SELECT id, slug, name, COALESCE(description,''), created_at, updated_at
		FROM projects ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var projects []*Project
	for rows.Next() {
		p := &Project{}
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Description, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

// UpdateProject updates a project's name and description.
func (db *DB) UpdateProject(id int64, name, description string) (*Project, error) {
	p := &Project{}
	err := db.conn.QueryRow(`
		UPDATE projects SET name = ?, description = ?, updated_at = datetime('now')
		WHERE id = ?
		RETURNING id, slug, name, COALESCE(description,''), created_at, updated_at
	`, name, description, id).Scan(
		&p.ID, &p.Slug, &p.Name, &p.Description, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// DeleteProject deletes a project and all associated data (CASCADE).
func (db *DB) DeleteProject(id int64) error {
	result, err := db.conn.Exec(`DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
