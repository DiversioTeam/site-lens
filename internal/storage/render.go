package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const renderObservationVersion = 1

var (
	renderIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	renderVersion    = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){1,3}(?:-[A-Za-z0-9.-]+)?$`)
)

// SaveRender appends one immutable observation for an existing source page.
// Match the effective saved identity in the same statement as the insert.
// A duplicate must fail, leaving the original observation intact.
func (db *DB) SaveRender(runID int64, o seo.RenderObservation) error {
	if runID < 1 {
		return fmt.Errorf("render observation requires a run ID")
	}
	if err := validRender(o); err != nil {
		return err
	}
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	result, err := db.conn.Exec(`INSERT INTO render_observations(run_id,url,observation_json)
		SELECT run_id,normalized_url,? FROM saved_pages
		WHERE run_id=? AND normalized_url=?`, string(b), runID, o.URL)
	if err != nil {
		return fmt.Errorf("insert render observation for run %d: %w", runID, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("render observation has no matching saved page in run %d", runID)
	}
	return nil
}

func validateRenderSignals(s seo.RenderSignals) error {
	if s.TextBytes < 0 || s.LinkCount < 0 || s.MediaCount < 0 || s.Blocks < 0 {
		return fmt.Errorf("negative render signal count")
	}
	for _, v := range []string{s.Title, s.Canonical, s.Directives, s.Text, s.Links, s.Media, s.Structured} {
		// An absent feature can have no digest.
		if v == "" {
			continue
		}
		if len(v) != sha256.Size*2 {
			return fmt.Errorf("invalid render signal digest length")
		}
		if _, err := hex.DecodeString(v); err != nil {
			return fmt.Errorf("invalid render signal digest")
		}
	}
	return nil
}

func validRender(o seo.RenderObservation) error {
	if o.Version != renderObservationVersion {
		return fmt.Errorf("unsupported render observation version %d", o.Version)
	}
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.Contains(o.URL, "#") || normalize.RedactURL(o.URL) != o.URL {
		return fmt.Errorf("expected a redacted HTTP(S) render URL")
	}
	if o.Status != "unknown" && o.Status != "observed" || !renderIdentifier.MatchString(o.Reason) {
		return fmt.Errorf("invalid render status or reason")
	}
	if o.Requests < 0 || o.ResourceBytes < 0 || o.Blocked < 0 || o.Failed < 0 || o.Blocked > o.Requests || o.Failed > o.Requests-o.Blocked {
		return fmt.Errorf("inconsistent render resource counters")
	}
	// A timeout may have only source evidence. A consent or hydration
	// diagnostic may include a complete DOM but remain inconclusive.
	if o.Status == "observed" && (o.After == nil || o.Browser == "" || o.Playwright == "") {
		return fmt.Errorf("observed render requires DOM signals and worker versions")
	}
	// The worker owns current version pins. Preserve previously recorded
	// versions instead of reinterpreting them against today's browser.
	for _, v := range []string{o.Browser, o.Playwright} {
		if v != "" && (len(v) > 64 || !renderVersion.MatchString(v)) {
			return fmt.Errorf("invalid browser or worker version")
		}
	}
	for _, values := range [][]string{o.Changes, o.Diagnostics} {
		if len(values) > 64 {
			return fmt.Errorf("too many render identifiers")
		}
		for _, v := range values {
			if !renderIdentifier.MatchString(v) {
				return fmt.Errorf("invalid render identifier")
			}
		}
	}
	if err := validateRenderSignals(o.Before); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	if o.After != nil {
		if err := validateRenderSignals(*o.After); err != nil {
			return fmt.Errorf("DOM: %w", err)
		}
	}
	if o.Axe != nil {
		if o.Axe.URL != o.URL || o.Axe.State != "initial" {
			return fmt.Errorf("render axe scan must match the initial page")
		}
		if err := analytics.ValidateAxeScan(*o.Axe); err != nil {
			return fmt.Errorf("render axe scan: %w", err)
		}
	}
	return nil
}

func decodeRender(raw string) (seo.RenderObservation, error) {
	// Read the version first so an unsupported future schema has an explicit
	// error even if it also introduced fields this decoder does not know.
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(raw), &header); err != nil {
		return seo.RenderObservation{}, fmt.Errorf("malformed render observation")
	}
	if header.Version != renderObservationVersion {
		return seo.RenderObservation{}, fmt.Errorf("unsupported render observation version %d", header.Version)
	}
	o, err := decodeExtractionJSON[seo.RenderObservation]("observation_json", raw)
	if err != nil {
		return seo.RenderObservation{}, fmt.Errorf("invalid v%d render observation fields", header.Version)
	}
	// An earlier version hid fewer keys.
	o.URL = normalize.RedactURL(o.URL)
	if o.Axe != nil {
		o.Axe.URL = normalize.RedactURL(o.Axe.URL)
	}
	return o, validRender(o)
}

// ListRenders reads the originally captured evidence in URL order. Databases
// predating browser support have no observations and need no read-time DDL.
func (db *DB) ListRenders(runID int64) ([]seo.RenderObservation, error) {
	if runID < 1 {
		return nil, fmt.Errorf("render observations require a run ID")
	}
	rows, err := db.conn.Query(`SELECT r.url, r.observation_json, p.id IS NOT NULL
		FROM render_observations r LEFT JOIN saved_pages p
		ON p.run_id=r.run_id AND p.normalized_url=r.url WHERE r.run_id=? ORDER BY r.url`, runID)
	if err != nil {
		if isMissingTableError(err, "render_observations") {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []seo.RenderObservation
	for rows.Next() {
		var key, raw string
		var matched bool
		if err := rows.Scan(&key, &raw, &matched); err != nil {
			return nil, err
		}
		o, err := decodeRender(raw)
		if err != nil {
			return nil, fmt.Errorf("decode render evidence for run %d: %w", runID, err)
		}
		if o.URL != normalize.RedactURL(key) || !matched {
			return nil, fmt.Errorf("inconsistent render observation identity for run %d", runID)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
