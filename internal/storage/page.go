package storage

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// URLAttempt represents a single fetch attempt, success or failure.
type URLAttempt struct {
	FinalURL          string            `json:"final_url,omitempty"`
	Hops              []seo.ResponseHop `json:"hops,omitempty"`
	RunID             int64             `json:"run_id"`
	RawURL            string            `json:"raw_url"`
	NormalizedURL     string            `json:"normalized_url"`
	AttemptNumber     int               `json:"attempt_number"`
	StatusCode        *int              `json:"status_code,omitempty"`
	ContentType       string            `json:"content_type,omitempty"`
	ContentLength     int64             `json:"content_length,omitempty"`
	ErrorType         string            `json:"error_type,omitempty"`
	ErrorMessage      string            `json:"error_message,omitempty"`
	ResponseTimeMs    int               `json:"response_time_ms,omitempty"`
	JsRendered        bool              `json:"js_rendered"`
	RobotsAllowed     *bool             `json:"robots_allowed,omitempty"`
	RedirectChainJSON string            `json:"redirect_chain_json,omitempty"`
}

// SavedPage represents one unique successful page per run.
type SavedPage struct {
	Passages      *seo.PassageSet   `json:"passages,omitempty"` // write only, see ListPassages
	Indexing      *seo.HTMLIndexing `json:"indexing,omitempty"`
	ID            int64             `json:"id,omitempty"`
	RunID         int64             `json:"run_id"`
	RawURL        string            `json:"raw_url"`
	NormalizedURL string            `json:"normalized_url"`
	CanonicalURL  string            `json:"canonical_url,omitempty"`
	StatusCode    int               `json:"status_code"`
	ContentType   string            `json:"content_type,omitempty"`
	ContentLength int64             `json:"content_length,omitempty"`

	// Extracted metadata
	Title           string `json:"title,omitempty"`
	MetaDescription string `json:"meta_description,omitempty"`
	// H1 is the first non-empty H1 text. H1Count is the count of all non-empty
	// H1 elements seen during extraction. Keeping both lets reports display one
	// simple heading while issue rules can detect multiple primary headings from
	// stored facts without reparsing HTML.
	H1         string   `json:"h1,omitempty"`
	H1Count    int      `json:"h1_count,omitempty"`
	H2         []string `json:"h2,omitempty"`
	H3         []string `json:"h3,omitempty"`
	WordCount  int      `json:"word_count,omitempty"`
	Lang       string   `json:"lang,omitempty"`
	Charset    string   `json:"charset,omitempty"`
	Viewport   string   `json:"viewport,omitempty"`
	RobotsMeta string   `json:"robots_meta,omitempty"`

	// Rich extracted payloads (JSON strings)
	MetaTagsJSON       string `json:"meta_tags_json,omitempty"`
	OGTagsJSON         string `json:"og_tags_json,omitempty"`
	TwitterTagsJSON    string `json:"twitter_tags_json,omitempty"`
	JSONLDJSON         string `json:"json_ld_json,omitempty"`
	SchemaOrgJSON      string `json:"schema_org_json,omitempty"`
	AnalyticsJSON      string `json:"analytics_json,omitempty"`
	ImagesJSON         string `json:"images_json,omitempty"`
	HreflangJSON       string `json:"hreflang_json,omitempty"`
	ContentSignalsJSON string `json:"content_signals_json,omitempty"`
	AccessibilityJSON  string `json:"accessibility_json,omitempty"`

	// Counts
	InternalLinksCount int `json:"internal_links_count"`
	ExternalLinksCount int `json:"external_links_count"`

	// Content signals
	TextHash          string `json:"text_hash,omitempty"`
	MainText          string `json:"main_text,omitempty"`
	MainTextTruncated bool   `json:"main_text_truncated"`

	// Classification
	IsInternal     bool `json:"is_internal"`
	Depth          int  `json:"depth"`
	ResponseTimeMs int  `json:"response_time_ms,omitempty"`
	JsRendered     bool `json:"js_rendered"`
}

// InsertAttempts batch-inserts URL attempts. Uses a transaction for performance.
func (db *DB) InsertAttempts(attempts []URLAttempt) error {
	if len(attempts) == 0 {
		return nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO url_attempts (
			run_id, raw_url, normalized_url, attempt_number,
			status_code, content_type, content_length,
			error_type, error_message, response_time_ms,
			js_rendered, robots_allowed, redirect_chain_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i := range attempts {
		a := &attempts[i]
		var robotsAllowed *int
		if a.RobotsAllowed != nil {
			v := 0
			if *a.RobotsAllowed {
				v = 1
			}
			robotsAllowed = &v
		}

		jsRendered := 0
		if a.JsRendered {
			jsRendered = 1
		}

		result, err := stmt.Exec(
			a.RunID, a.RawURL, a.NormalizedURL, a.AttemptNumber,
			a.StatusCode, nullStr(a.ContentType), a.ContentLength,
			nullStr(a.ErrorType), nullStr(a.ErrorMessage), a.ResponseTimeMs,
			jsRendered, robotsAllowed, nullStr(a.RedirectChainJSON),
		)
		if err != nil {
			return fmt.Errorf("insert attempt %q: %w", a.RawURL, err)
		}
		if a.FinalURL != "" || len(a.Hops) > 0 {
			if err := validateHops(a.Hops); err != nil {
				return err
			}
			raw, err := json.Marshal(a.Hops)
			if err != nil {
				return err
			}
			id, err := result.LastInsertId()
			if err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT INTO attempt_history(attempt_id, final_url, hops_json) VALUES (?, ?, ?)", id, a.FinalURL, string(raw)); err != nil {
				return fmt.Errorf("save response history: %w", err)
			}
		}
	}

	return tx.Commit()
}

// InsertPages batch-inserts saved pages. Uses INSERT OR IGNORE to silently
// skip duplicates that violate the UNIQUE(run_id, normalized_url) constraint.
// Returns the number of pages actually inserted.
func (db *DB) InsertPages(pages []SavedPage) (int, error) {
	if len(pages) == 0 {
		return 0, nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO saved_pages (
			run_id, raw_url, normalized_url, canonical_url,
			status_code, content_type, content_length,
			title, meta_description, h1, h1_count, h2, h3, word_count,
			lang, charset, viewport, robots_meta,
			meta_tags_json, og_tags_json, twitter_tags_json,
			json_ld_json, schema_org_json, analytics_json,
			images_json, hreflang_json, content_signals_json, accessibility_json,
			internal_links_count, external_links_count,
			text_hash, main_text, main_text_truncated, indexing_json,
			is_internal, depth, response_time_ms, js_rendered
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	inserted := 0
	for i := range pages {
		p := &pages[i]

		isInternal := 0
		if p.IsInternal {
			isInternal = 1
		}
		jsRendered := 0
		if p.JsRendered {
			jsRendered = 1
		}
		mainTextTruncated := 0
		if p.MainTextTruncated {
			mainTextTruncated = 1
		}

		h2JSON, err := stringSliceJSON(p.H2)
		if err != nil {
			return inserted, fmt.Errorf("encode h2 for page %q: %w", p.NormalizedURL, err)
		}
		h3JSON, err := stringSliceJSON(p.H3)
		if err != nil {
			return inserted, fmt.Errorf("encode h3 for page %q: %w", p.NormalizedURL, err)
		}
		if err := p.ValidateExtractionJSON(); err != nil {
			return inserted, fmt.Errorf("validate extraction JSON for page %q: %w", p.NormalizedURL, err)
		}
		var indexing string
		if p.Indexing != nil {
			data, err := json.Marshal(p.Indexing)
			if err != nil {
				return inserted, fmt.Errorf("marshal indexing evidence: %w", err)
			}
			indexing = string(data)
		}

		result, err := stmt.Exec(
			p.RunID, p.RawURL, p.NormalizedURL, nullStr(p.CanonicalURL),
			p.StatusCode, nullStr(p.ContentType), p.ContentLength,
			nullStr(p.Title), nullStr(p.MetaDescription),
			nullStr(p.H1), p.H1Count, nullStr(h2JSON), nullStr(h3JSON), storedWords(p),
			nullStr(p.Lang), nullStr(p.Charset), nullStr(p.Viewport), nullStr(p.RobotsMeta),
			nullStr(p.MetaTagsJSON), nullStr(p.OGTagsJSON), nullStr(p.TwitterTagsJSON),
			nullStr(p.JSONLDJSON), nullStr(p.SchemaOrgJSON), nullStr(p.AnalyticsJSON),
			nullStr(p.ImagesJSON), nullStr(p.HreflangJSON), nullStr(p.ContentSignalsJSON), nullStr(p.AccessibilityJSON),
			p.InternalLinksCount, p.ExternalLinksCount,
			nullStr(p.TextHash), nullStr(p.MainText), mainTextTruncated, nullStr(indexing),
			isInternal, p.Depth, p.ResponseTimeMs, jsRendered,
		)
		if err != nil {
			return inserted, fmt.Errorf("insert page %q: %w", p.NormalizedURL, err)
		}

		n, _ := result.RowsAffected()
		if n > 0 {
			if p.Passages != nil {
				id, err := result.LastInsertId()
				if err != nil {
					return 0, err
				}
				if err := insertPassages(tx, id, *p.Passages); err != nil {
					return 0, err
				}
			}
			inserted++
		}
	}

	if err := tx.Commit(); err != nil {
		return inserted, err
	}

	return inserted, nil
}

// AttemptPageStats returns run-level counts: total attempts, unique
// saved pages, and the count of attempts that did NOT produce a saved
// page (errors, retries, robots-denied, etc.).
func (db *DB) AttemptPageStats(runID int64) (attempts, saved, unsaved int, err error) {
	err = db.conn.QueryRow(`
		SELECT COUNT(*) FROM url_attempts WHERE run_id = ?
	`, runID).Scan(&attempts)
	if err != nil {
		return
	}

	err = db.conn.QueryRow(`
		SELECT COUNT(*) FROM saved_pages WHERE run_id = ?
	`, runID).Scan(&saved)
	if err != nil {
		return
	}

	unsaved = attempts - saved
	if unsaved < 0 {
		unsaved = 0
	}
	return
}

// ListAttempts returns all attempts for a run.
func (db *DB) ListAttempts(runID int64) ([]URLAttempt, error) {
	fields, join, err := db.historyColumns()
	if err != nil {
		return nil, err
	}
	rows, _, err := db.readAttempts(attemptColumns+fields+",0 FROM url_attempts "+join+" WHERE run_id=? ORDER BY id", runID)
	return rows, err
}

func (db *DB) historyColumns() (string, string, error) {

	// Old read-only files cannot be migrated. Missing history stays unknown.
	var hasHistory bool
	if err := db.conn.QueryRow("SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='attempt_history')").Scan(&hasHistory); err != nil {
		return "", "", err
	}
	fields, join := "'', ''", ""
	if hasHistory {
		fields = "COALESCE(h.final_url,''), COALESCE(h.hops_json,'')"
		join = "LEFT JOIN attempt_history h ON h.attempt_id = url_attempts.id"
	}
	return fields, join, nil
}

const attemptColumns = `SELECT run_id, raw_url, normalized_url,` + attemptDetails + `COALESCE(redirect_chain_json,''),`

const attemptDetails = `attempt_number,
			status_code, COALESCE(content_type,''), COALESCE(content_length, 0),
			COALESCE(error_type,''), COALESCE(error_message,''), COALESCE(response_time_ms, 0),
			js_rendered, robots_allowed,`

func (db *DB) readAttempts(query string, args ...any) ([]URLAttempt, int, error) {
	var total int
	rows, err := db.conn.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var attempts []URLAttempt
	for rows.Next() {
		var a URLAttempt
		var history string
		var jsRendered int
		var robotsAllowed *int
		if err := rows.Scan(
			&a.RunID, &a.RawURL, &a.NormalizedURL, &a.AttemptNumber,
			&a.StatusCode, &a.ContentType, &a.ContentLength,
			&a.ErrorType, &a.ErrorMessage, &a.ResponseTimeMs,
			&jsRendered, &robotsAllowed, &a.RedirectChainJSON, &a.FinalURL, &history,
			&total); err != nil {
			return nil, 0, err
		}
		if history != "" {
			if err := json.Unmarshal([]byte(history), &a.Hops); err != nil {
				return nil, 0, fmt.Errorf("decode response history: %w", err)
			}
			if err := validateHops(a.Hops); err != nil {
				return nil, 0, err
			}
		}
		a.JsRendered = jsRendered == 1
		if robotsAllowed != nil {
			v := *robotsAllowed == 1
			a.RobotsAllowed = &v
		}
		attempts = append(attempts, a)
	}
	return attempts, total, rows.Err()
}

// ListPages returns all saved pages for a run.
//
// It gracefully handles legacy read-only databases that predate additive
// saved_pages columns (h1_count, content_signals_json, accessibility_json) by
// substituting SQL defaults when those columns are absent.
func (db *DB) ListPages(runID int64) ([]SavedPage, error) {
	hasH1Count, err := db.savedPagesHasColumn(savedPagesH1CountColumn)
	if err != nil {
		return nil, err
	}
	hasContentSignals, err := db.savedPagesHasColumn(extractionJSONFieldContentSignals)
	if err != nil {
		return nil, err
	}
	hasAccessibility, err := db.savedPagesHasColumn(extractionJSONFieldAccessibility)
	if err != nil {
		return nil, err
	}

	h1CountExpr := "0"
	if hasH1Count {
		h1CountExpr = "COALESCE(h1_count, 0)"
	}
	contentSignalsExpr := "''"
	if hasContentSignals {
		contentSignalsExpr = "COALESCE(content_signals_json,'')"
	}
	accessibilityExpr := "''"
	if hasAccessibility {
		accessibilityExpr = "COALESCE(accessibility_json,'')"
	}
	indexingExpr := "''"
	if ok, err := db.savedPagesHasColumn("indexing_json"); err != nil {
		return nil, err
	} else if ok {
		indexingExpr = "COALESCE(indexing_json,'')"
	}

	query := savedPageSelect(h1CountExpr, contentSignalsExpr, accessibilityExpr, indexingExpr) + " WHERE run_id=? ORDER BY id"
	rows, err := db.conn.Query(query, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pages []SavedPage
	for rows.Next() {
		p, err := scanSavedPage(rows)
		if err != nil {
			return nil, err
		}
		pages = append(pages, p)
	}
	return pages, rows.Err()
}

// savedPageSelect shares the typed projection between legacy-aware listing
// and indexed lookups of single current-schema pages. The caller supplies
// internal SQL fragments for four additive columns and the selection clause.
func savedPageSelect(h1CountExpr, contentSignalsExpr, accessibilityExpr, indexingExpr string) string {
	return fmt.Sprintf(`
		SELECT id, run_id, raw_url, normalized_url, COALESCE(canonical_url,''),
			status_code, COALESCE(content_type,''), COALESCE(content_length, 0),
			COALESCE(title,''), COALESCE(meta_description,''),
			COALESCE(h1,''), %s, COALESCE(h2,''), COALESCE(h3,''), COALESCE(word_count, 0),
			COALESCE(lang,''), COALESCE(charset,''), COALESCE(viewport,''), COALESCE(robots_meta,''),
			COALESCE(meta_tags_json,''), COALESCE(og_tags_json,''), COALESCE(twitter_tags_json,''),
			COALESCE(json_ld_json,''), COALESCE(schema_org_json,''), COALESCE(analytics_json,''),
			COALESCE(images_json,''), COALESCE(hreflang_json,''), %s, %s,
			internal_links_count, external_links_count,
			COALESCE(text_hash,''), COALESCE(main_text,''), main_text_truncated, %s,
			is_internal, depth, COALESCE(response_time_ms, 0), js_rendered
		FROM saved_pages
	`, h1CountExpr, contentSignalsExpr, accessibilityExpr, indexingExpr)
}

func scanSavedPage(row interface{ Scan(...any) error }) (SavedPage, error) {
	var p SavedPage
	var isInternal, jsRendered, mainTextTruncated int
	var h2JSON, h3JSON, indexingJSON string
	if err := row.Scan(
		&p.ID, &p.RunID, &p.RawURL, &p.NormalizedURL, &p.CanonicalURL,
		&p.StatusCode, &p.ContentType, &p.ContentLength,
		&p.Title, &p.MetaDescription, &p.H1, &p.H1Count, &h2JSON, &h3JSON, &p.WordCount,
		&p.Lang, &p.Charset, &p.Viewport, &p.RobotsMeta,
		&p.MetaTagsJSON, &p.OGTagsJSON, &p.TwitterTagsJSON,
		&p.JSONLDJSON, &p.SchemaOrgJSON, &p.AnalyticsJSON,
		&p.ImagesJSON, &p.HreflangJSON, &p.ContentSignalsJSON, &p.AccessibilityJSON,
		&p.InternalLinksCount, &p.ExternalLinksCount,
		&p.TextHash, &p.MainText, &mainTextTruncated, &indexingJSON,
		&isInternal, &p.Depth, &p.ResponseTimeMs, &jsRendered,
	); err != nil {
		return SavedPage{}, err
	}
	var err error
	p.Indexing, err = decodeExtractionJSON[*seo.HTMLIndexing]("indexing_json", indexingJSON)
	if err != nil {
		return SavedPage{}, fmt.Errorf("decode indexing evidence for page %d: %w", p.ID, err)
	}
	p.H2, err = stringSliceFromJSON(h2JSON)
	if err != nil {
		return SavedPage{}, fmt.Errorf("decode h2 for page %q: %w", p.NormalizedURL, err)
	}
	p.H3, err = stringSliceFromJSON(h3JSON)
	if err != nil {
		return SavedPage{}, fmt.Errorf("decode h3 for page %q: %w", p.NormalizedURL, err)
	}
	p.IsInternal = isInternal == 1
	p.JsRendered = jsRendered == 1
	p.MainTextTruncated = mainTextTruncated == 1
	if err := p.ValidateExtractionJSON(); err != nil {
		return SavedPage{}, fmt.Errorf("decode extraction JSON for page %q: %w", p.NormalizedURL, err)
	}
	return p, nil
}

// nullStr returns nil if s is empty, otherwise &s. This converts Go
// zero-value strings to SQL NULL for optional columns.
func nullStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func stringSliceJSON(values []string) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	data, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func stringSliceFromJSON(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.HasPrefix(raw, "[") {
		// Backward-compatible read path for databases created before h2/h3 were
		// migrated from single TEXT values to typed JSON arrays.
		return []string{raw}, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	return values, nil
}

// CountPagesByStatus returns the count of saved pages with a given status code range.
func (db *DB) CountPagesByStatus(runID int64, minStatus, maxStatus int) (int, error) {
	var count int
	err := db.conn.QueryRow(`
		SELECT COUNT(*) FROM saved_pages
		WHERE run_id = ? AND status_code >= ? AND status_code <= ?
	`, runID, minStatus, maxStatus).Scan(&count)
	return count, err
}

func storedWords(p *SavedPage) any {
	if p.Indexing != nil && p.Indexing.Locale != nil {
		mode := p.Indexing.Locale.Segmentation
		if mode != "" && mode != "whitespace" {
			return nil
		}
	}
	return p.WordCount
}

// PageAccessURLs keeps request spellings and groups saved pages by exact body.
// For a denied redirect the last request is the destination, while final_url
// still names the redirecting page.
func (db *DB) PageAccessURLs(runID int64, seedKey string) (string, [][]string, error) {
	var start string
	err := db.conn.QueryRow(`SELECT COALESCE((SELECT
		COALESCE(CASE WHEN a.error_type=? THEN json_extract(h.hops_json, '$[#-1].request_url') END, h.final_url)
		FROM url_attempts a LEFT JOIN attempt_history h ON h.attempt_id=a.id
		WHERE a.run_id=? AND a.normalized_url=?
		ORDER BY a.id DESC LIMIT 1),'')`, seo.AttemptRobotsDenied, runID, seedKey).Scan(&start)
	if err != nil {
		return "", nil, err
	}
	rows, err := db.conn.Query(`SELECT raw_url,COALESCE(text_hash,'') FROM saved_pages
 WHERE run_id=? AND COALESCE(json_extract(NULLIF(content_signals_json,''),'$.refresh_url'),'')='' ORDER BY id`, runID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var pages [][]string
	byHash := map[string]int{}
	for rows.Next() {
		var raw, hash string
		if err := rows.Scan(&raw, &hash); err != nil {
			return "", nil, err
		}
		hash = strings.ToLower(strings.TrimSpace(hash))
		if len(hash) == 64 {
			if _, err := hex.DecodeString(hash); err == nil {
				if id, seen := byHash[hash]; seen {
					pages[id] = append(pages[id], raw)
					continue
				}
				byHash[hash] = len(pages)
			}
		}
		pages = append(pages, []string{raw})
	}
	return start, pages, rows.Err()
}
