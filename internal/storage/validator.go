package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const validatorSchema = `
CREATE TABLE IF NOT EXISTS page_validators (
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    normalized_url TEXT NOT NULL,
    page_id INTEGER NOT NULL UNIQUE REFERENCES saved_pages(id) ON DELETE CASCADE,
    etag TEXT NOT NULL,
    hop_json TEXT NOT NULL CHECK(json_valid(hop_json)),
    digest TEXT NOT NULL,
    PRIMARY KEY(run_id,normalized_url)
);
`

// ValidatorSource contains the effective representation for a conditional
// request. A real 304 remains in attempt_history, separate from this 200.
type ValidatorSource struct {
	Tag   string
	Hop   seo.ResponseHop
	Page  SavedPage
	Links []Link
}

var (
	validatorETag        = regexp.MustCompile(`^"[!#-~]{1,254}"$`)
	validatorPlaceholder = regexp.MustCompile(`(?i)redacted-[0-9a-f]{32}`)
)

func validatorURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") || normalize.RedactURL(raw) != raw {
		return nil, errors.New("invalid validator URL")
	}
	return u, nil
}

func validateValidator(key, tag string, h seo.ResponseHop) error {
	if !validatorETag.MatchString(tag) {
		return errors.New("invalid strong ETag")
	}
	_, err := validatorURL(h.RequestURL)
	actual, keyErr := normalize.Normalize(h.RequestURL)
	if err != nil || keyErr != nil || actual != key || validatorPlaceholder.MatchString(key) ||
		h.StatusCode != 200 || h.Termination != "success" || h.Truncated || validateHops([]seo.ResponseHop{h}) != nil ||
		h.Conditional || h.RevalidatedFrom != 0 || len(h.InheritedHeaders) != 0 ||
		(!strings.EqualFold(h.ContentType, "text/html") && !strings.EqualFold(h.ContentType, "application/xhtml+xml")) {
		return errors.New("validator requires a complete direct HTTP 200 response matching the saved URL")
	}
	return nil
}

// Include the complete extraction and ordered occurrences in the digest so
// a later edit to any source field invalidates reuse of its ETag.
func validatorDigest(v *ValidatorSource) (string, error) {
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(v); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// SaveValidator binds a strong ETag to one existing immutable representation.
// The caller has already saved the page, passages and all link occurrences.
func (db *DB) SaveValidator(id int64, key, tag string, hop seo.ResponseHop) error {
	if id < 1 {
		return errors.New("validator requires a positive run ID")
	}
	if err := validateValidator(key, tag, hop); err != nil {
		return err
	}
	raw, err := json.Marshal(hop)
	if err != nil {
		return err
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := readValidatorSource(tx, id, key, tag, hop)
	if err != nil {
		return err
	}
	if v == nil {
		return errors.New("cannot save validator for an incomplete source")
	}
	digest, err := validatorDigest(v)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO page_validators(run_id,normalized_url,page_id,etag,hop_json,digest)
		 VALUES(?,?,?,?,?,?)`, id, key, v.Page.ID, tag, string(raw), digest); err != nil {
		return fmt.Errorf("save page validator: %w", err)
	}
	return tx.Commit()
}

// Validator fetches only one normalized target. Missing legacy evidence is a
// cache miss. Corrupt records never authorize a conditional request.
func (db *DB) Validator(id int64, key string) (*ValidatorSource, error) {
	if id < 1 {
		return nil, errors.New("validator requires a positive run ID")
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var pageID int64
	var tag, raw, digest string
	err = tx.QueryRow(`SELECT page_id,etag,hop_json,digest FROM page_validators WHERE run_id=? AND normalized_url=?`, id, key).Scan(&pageID, &tag, &raw, &digest)
	if errors.Is(err, sql.ErrNoRows) || isMissingTableError(err, "page_validators") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hop, err := decodeExtractionJSON[seo.ResponseHop]("validator hop", raw)
	if err != nil {
		return nil, err
	}
	if err := validateValidator(key, tag, hop); err != nil {
		return nil, err
	}
	v, err := readValidatorSource(tx, id, key, tag, hop)
	if err != nil || v == nil {
		return nil, err
	}
	actual, err := validatorDigest(v)
	if err != nil {
		return nil, err
	}
	if v.Page.ID != pageID || actual != digest {
		return nil, errors.New("inconsistent validator source")
	}
	return v, nil
}

func readValidatorSource(tx *sql.Tx, id int64, key, tag string, hop seo.ResponseHop) (*ValidatorSource, error) {
	query := savedPageSelect("COALESCE(h1_count,0)", "COALESCE(content_signals_json,'')", "COALESCE(accessibility_json,'')", "COALESCE(indexing_json,'')") +
		" WHERE run_id=? AND normalized_url=?"
	page, err := scanSavedPage(tx.QueryRow(query, id, key))
	if err != nil {
		return nil, fmt.Errorf("read validator page: %w", err)
	}
	source, err := validatorURL(page.RawURL)
	actual, keyErr := normalize.Normalize(page.RawURL)
	if err != nil || keyErr != nil || actual != key || page.StatusCode != 200 || !strings.EqualFold(page.ContentType, hop.ContentType) ||
		page.InternalLinksCount < 0 || page.ExternalLinksCount < 0 {
		return nil, errors.New("invalid validator page identity or status")
	}
	if page.Indexing == nil || page.JsRendered {
		return nil, nil
	}
	var raw string
	err = tx.QueryRow("SELECT payload_json FROM page_passages WHERE page_id=?", page.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || isMissingTableError(err, "page_passages") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	page.Passages, err = decodeExtractionJSON[*seo.PassageSet]("page_passages", raw)
	if err != nil || page.Passages == nil || validatePassages(*page.Passages) != nil {
		return nil, errors.New("invalid validator passage evidence")
	}

	// A left join preserves older links with no recorded occurrences. Such a
	// source must be fetched again even if the deduplicated count looks right.
	rows, err := tx.Query(`SELECT l.id,l.target_url,COALESCE(l.target_domain,''),l.is_internal,l.placement,o.position,o.anchor_text
		FROM links l LEFT JOIN link_occurrences o ON o.link_id=l.id
		WHERE l.run_id=? AND l.source_url=? ORDER BY o.position,l.id`, id, key)
	if isMissingTableError(err, "link_occurrences") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	v := &ValidatorSource{Tag: tag, Hop: hop, Page: page}
	// The crawl counts links by origin, so another scheme or port is external.
	origin := normalize.Origin(source)
	if origin == "" {
		return nil, errors.New("invalid validator source host")
	}
	var internal, external int
	for rows.Next() {
		l := Link{RunID: id, SourceURL: key}
		var position *int
		var text *string
		if err := rows.Scan(&l.ID, &l.TargetURL, &l.TargetDomain, &l.IsInternal, &l.Placement, &position, &text); err != nil {
			return nil, err
		}
		if position == nil || text == nil || *position > len(v.Links)+1 {
			return nil, nil
		}
		if *position != len(v.Links)+1 || l.Placement == "" {
			return nil, errors.New("invalid validator link occurrence")
		}
		target, err := validatorURL(l.TargetURL)
		normalized, keyErr := normalize.Normalize(l.TargetURL)
		if err != nil || keyErr != nil || normalized != l.TargetURL {
			return nil, errors.New("invalid validator link target")
		}
		if validatorPlaceholder.MatchString(l.TargetURL) {
			return nil, nil
		}
		if (l.TargetDomain != "" && l.TargetDomain != target.Hostname()) || l.IsInternal != (origin == normalize.Origin(target)) {
			return nil, errors.New("invalid validator link origin")
		}
		if l.IsInternal {
			internal++
		} else {
			external++
		}
		l.AnchorText = *text
		v.Links = append(v.Links, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if page.InternalLinksCount != internal || page.ExternalLinksCount != external {
		return nil, nil
	}
	return v, nil
}
