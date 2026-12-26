package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const experienceSchema = `
CREATE TABLE IF NOT EXISTS experience_evidence (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    digest TEXT NOT NULL,
    evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json)),
    UNIQUE(run_id,digest)
);
`

// A site can first be crawled on HTTP and later on HTTPS. The recorded seed
// identifies the actual run origin. Legacy settings can omit it.
func experienceBase(configJSON, site string) (string, error) {
	var cfg struct {
		SeedURL string `json:"seed_url"`
	}
	if configJSON != "" && json.Unmarshal([]byte(configJSON), &cfg) != nil {
		return "", fmt.Errorf("invalid experience run settings")
	}
	if cfg.SeedURL == "" {
		return site, nil
	}
	// The scheme can vary but the run must still belong to the same site.
	host := func(raw string) (string, error) {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return "", fmt.Errorf("invalid experience origin")
		}
		return normalize.HTTPHost(u)
	}
	siteHost, siteErr := host(site)
	runHost, runErr := host(cfg.SeedURL)
	if siteErr != nil || runErr != nil || siteHost != runHost {
		return "", fmt.Errorf("experience run origin does not match site")
	}
	return cfg.SeedURL, nil
}

// Decode into fresh slices. The import validator normalizes URLs and
// compacts diagnostic lists in place, so never give it caller-owned state.
func validateExperience(raw []byte, base string) (seo.ExperienceEvidence, []byte, error) {
	e, err := analytics.ParseExperience(raw, base)
	if err != nil {
		return seo.ExperienceEvidence{}, nil, err
	}
	canonical, err := json.Marshal(e)
	if err != nil {
		return seo.ExperienceEvidence{}, nil, err
	}
	// Escaping or credential redaction may expand a valid input.
	if len(canonical) > analytics.MaxExportBytes {
		return seo.ExperienceEvidence{}, nil, fmt.Errorf("normalized experience evidence exceeds size limit")
	}
	return e, canonical, nil
}

func experienceDigest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// SaveExperience checks the run and appends normalized evidence in the same
// transaction. Reimports are no-ops only when the stored bytes agree.
func (db *DB) SaveExperience(runID int64, e seo.ExperienceEvidence) error {
	if runID < 1 {
		return fmt.Errorf("experience requires a positive run ID")
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cfg, site string
	if err := tx.QueryRow(`SELECT COALESCE(r.config_json,''),s.base_url
		FROM runs r JOIN sites s ON s.id=r.site_id WHERE r.id=?`, runID).Scan(&cfg, &site); err != nil {
		return fmt.Errorf("load experience run %d: %w", runID, err)
	}
	base, err := experienceBase(cfg, site)
	if err != nil {
		return err
	}
	_, data, err := validateExperience(raw, base)
	if err != nil {
		return fmt.Errorf("experience evidence: %w", err)
	}
	digest := experienceDigest(data)
	result, err := tx.Exec(`INSERT INTO experience_evidence(run_id,digest,evidence_json)
		VALUES(?,?,?) ON CONFLICT(run_id,digest) DO NOTHING`, runID, digest, string(data))
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		var same bool
		if err := tx.QueryRow(`SELECT evidence_json=? FROM experience_evidence WHERE run_id=? AND digest=?`, string(data), runID, digest).Scan(&same); err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("experience digest conflicts with stored payload for run %d", runID)
		}
	}
	return tx.Commit()
}

// Experience replays only intact, canonical v1 observations for this origin.
// Keep pre-experience databases readable without creating tables or inferring
// coverage. Reject the entire set rather than silently losing a damaged row.
func (db *DB) Experience(runID int64) ([]seo.ExperienceEvidence, error) {
	if runID < 1 {
		return nil, fmt.Errorf("experience requires a positive run ID")
	}
	rows, err := db.conn.Query(`SELECT e.id, e.digest,
		CASE WHEN length(CAST(e.evidence_json AS BLOB)) <= ? THEN e.evidence_json END,
		COALESCE(r.config_json,''),s.base_url
		FROM experience_evidence e LEFT JOIN runs r ON r.id=e.run_id
		LEFT JOIN sites s ON s.id=r.site_id WHERE e.run_id=? ORDER BY e.id`, analytics.MaxExportBytes, runID)
	if err != nil {
		if isMissingTableError(err, "experience_evidence") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []seo.ExperienceEvidence
	var base string
	for rows.Next() {
		var id int64
		var digest, cfg, site string
		var raw []byte
		if err := rows.Scan(&id, &digest, &raw, &cfg, &site); err != nil {
			return nil, err
		}
		if len(raw) == 0 || digest != experienceDigest(raw) {
			return nil, fmt.Errorf("invalid experience size or digest for record %d", id)
		}
		if len(out) == 0 {
			base, err = experienceBase(cfg, site)
			if err != nil {
				return nil, err
			}
		}
		e, _, err := validateExperience(raw, base)
		if err != nil {
			return nil, fmt.Errorf("experience record %d: %w", id, err)
		}
		// An earlier version hid fewer keys, so compare without hiding any.
		var plain seo.ExperienceEvidence
		if err := json.Unmarshal(raw, &plain); err != nil {
			return nil, fmt.Errorf("experience record %d: %w", id, err)
		}
		if canonical, err := json.Marshal(plain); err != nil || !bytes.Equal(raw, canonical) {
			return nil, fmt.Errorf("noncanonical experience evidence for record %d", id)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
