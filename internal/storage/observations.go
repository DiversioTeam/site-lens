package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const observationSchema = `
CREATE TABLE IF NOT EXISTS observation_sets (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    scope TEXT NOT NULL,
    period_end TEXT NOT NULL,
    identity TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
    UNIQUE (site_id, identity, revision)
);
CREATE INDEX IF NOT EXISTS observation_sets_site_source ON observation_sets(site_id, source, scope, period_end);
`

// SaveObservations stores a validated dataset atomically. The revision covers
// the whole window. Never splice top rows from two separate provider exports.
func (db *DB) SaveObservations(siteID int64, set seo.ObservationSet) (seo.StoredObservations, error) {
	var rec seo.StoredObservations
	if siteID <= 0 || set.Version != 1 || set.Revision <= 0 || set.Source == "" || set.Scope == "" || set.PropertyID == "" || set.RetrievedAt == "" || set.Rows == nil {
		return rec, fmt.Errorf("observation set missing required metadata")
	}
	identityJSON, err := json.Marshal(set.ObservationWindow)
	if err != nil {
		return rec, err
	}
	identity := fmt.Sprintf("%x", sha256.Sum256(identityJSON))
	data, err := json.Marshal(set)
	if err != nil {
		return rec, err
	}
	var id int64
	err = db.conn.QueryRow(`INSERT INTO observation_sets(site_id,source,scope,period_end,identity,revision,payload_json)
		SELECT id,?,?,?,?,?,? FROM sites WHERE id=?
		ON CONFLICT(site_id,identity,revision) DO NOTHING RETURNING id`, set.Source, set.Scope, set.PeriodEnd, identity, set.Revision, string(data), siteID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		var payload []byte
		err = db.conn.QueryRow(`SELECT id,payload_json FROM observation_sets WHERE site_id=? AND identity=? AND revision=?`, siteID, identity, set.Revision).Scan(&id, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			return rec, fmt.Errorf("site %d not found", siteID)
		}
		if err != nil {
			return rec, err
		}
		if err = json.Unmarshal(payload, &rec.ObservationSet); err != nil {
			return rec, err
		}
		// A repeated fetch may have a different clock time. Preserve the first
		// successful retrieval unless the operator supplies another revision.
		if rec.Completeness != set.Completeness || !reflect.DeepEqual(rec.Rows, set.Rows) {
			return seo.StoredObservations{}, fmt.Errorf("conflicting observations for revision %d; supply a new revision", set.Revision)
		}
		set = rec.ObservationSet
	} else if err != nil {
		return rec, err
	}
	return seo.StoredObservations{ID: id, SiteID: siteID, ObservationSet: set}, nil
}

// ListObservations selects only the newest revision per exact series and
// window unless history is explicitly requested. Never aggregate across sets.
func (db *DB) ListObservations(siteID int64, source, scope string, history bool) ([]seo.StoredObservations, error) {
	query := `SELECT o.id,o.payload_json FROM observation_sets o WHERE o.site_id=?
		AND (?='' OR o.source=?) AND (?='' OR o.scope=?)`
	if !history {
		query += ` AND NOT EXISTS(SELECT 1 FROM observation_sets n WHERE n.site_id=o.site_id AND n.identity=o.identity AND n.revision>o.revision)`
	}
	query += ` ORDER BY o.period_end, o.source, o.scope, o.id`
	rows, err := db.conn.Query(query, siteID, source, source, scope, scope)
	if err != nil {
		if isMissingTableError(err, "observation_sets") {
			return []seo.StoredObservations{}, nil
		}
		return nil, err
	}
	defer rows.Close()
	out := []seo.StoredObservations{}
	for rows.Next() {
		var data []byte
		rec := seo.StoredObservations{SiteID: siteID}
		if err := rows.Scan(&rec.ID, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &rec.ObservationSet); err != nil {
			return nil, err
		}
		hideKeys(&rec.ObservationSet)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (db *DB) GetObservations(siteID, id int64) (seo.StoredObservations, error) {
	rec := seo.StoredObservations{ID: id, SiteID: siteID}
	var data []byte
	err := db.conn.QueryRow(`SELECT payload_json FROM observation_sets WHERE site_id=? AND id=?`, siteID, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || err != nil && isMissingTableError(err, "observation_sets") {
		return rec, fmt.Errorf("observation set %d not found for this site", id)
	}
	if err != nil {
		return rec, err
	}
	err = json.Unmarshal(data, &rec.ObservationSet)
	hideKeys(&rec.ObservationSet)
	return rec, err
}

// hideKeys covers sets that an earlier version saved. It hid fewer keys.
func hideKeys(set *seo.ObservationSet) {
	set.InspectionURL = normalize.RedactURL(set.InspectionURL)
	for k, v := range set.Filters {
		if k == "page" {
			set.Filters[k] = normalize.RedactURL(v)
		} else {
			set.Filters[k] = normalize.Redact(v)
		}
	}
	for i := range set.Rows {
		k := &set.Rows[i].ObservationKey
		k.Page, k.Query, k.SessionSource = normalize.RedactURL(k.Page), normalize.Redact(k.Query), normalize.Redact(k.SessionSource)
		if q := set.Rows[i].Inspection; q != nil {
			q.UserCanonical, q.GoogleCanonical = normalize.RedactURL(q.UserCanonical), normalize.RedactURL(q.GoogleCanonical)
			q.CoverageState = normalize.Redact(q.CoverageState)
		}
	}
}
