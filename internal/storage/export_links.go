package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// LinkExportRow preserves edge identity across repeated anchor occurrences.
// A nil position means only the older, deduplicated edge is available.
type LinkExportRow struct {
	Version          int      `json:"version"`
	Type             string   `json:"type"`
	RunID            int64    `json:"run_id"`
	EdgeID           int64    `json:"edge_id"`
	Source           string   `json:"source_url"`
	Target           string   `json:"target_url"`
	Read             string   `json:"read_url,omitempty"` // where the crawl read an old HTTP link
	Internal         bool     `json:"is_internal"`
	Placement        string   `json:"placement"`
	Position         *int     `json:"position"`
	Anchor           string   `json:"anchor_text"`
	TargetStatus     *int     `json:"target_status"`
	StatusSource     string   `json:"status_source"`
	AttemptID        *int64   `json:"attempt_id,omitempty"`
	FinalURL         string   `json:"final_url,omitempty"`
	RedirectStatus   *int     `json:"redirect_status,omitempty"`
	ErrorType        string   `json:"error_type,omitempty"`
	WireStatus       *int     `json:"wire_status,omitempty"`
	Conditional      bool     `json:"conditional,omitempty"`
	RevalidatedFrom  int64    `json:"revalidated_from_run,omitempty"`
	InheritedHeaders []string `json:"inherited_headers,omitempty"`
}

// LinkExportSummary counts the observed rows in the same read transaction.
// Missing historical coverage stays null. Counts cannot prove completeness.
type LinkExportSummary struct {
	Version               int     `json:"version"`
	Type                  string  `json:"type"`
	RunID                 int64   `json:"run_id"`
	State                 string  `json:"state"`
	CompletionReason      *string `json:"completion_reason"`
	NormalizationVersion  *string `json:"normalization_version"`
	Attempts              int64   `json:"attempts"`
	SavedPages            int64   `json:"saved_pages"`
	Edges                 int64   `json:"unique_edges"`
	Rows                  int64   `json:"link_rows"`
	EdgesWithoutPositions int64   `json:"edges_without_positions"`
	EdgesWithoutStatus    int64   `json:"edges_without_http_status"`
}

// The attempt subquery uses the (run_id,normalized_url) index and chooses
// the same final attempt as issue hydration. Only these constant fragments
// depend on the presence of additive tables in a historical snapshot.
func exportLinkQuery(occurrences, history, asWritten bool) string {
	read := "lens_read(l.source_url,l.target_url)"
	if asWritten {
		read = "l.target_url"
	}
	anchors, join, order := "NULL, COALESCE(l.anchor_text,'')", "", "l.id"
	if occurrences {
		anchors = "o.position, COALESCE(o.anchor_text,l.anchor_text,'')"
		join = " LEFT JOIN link_occurrences o ON o.link_id=l.id"
		order += ",o.position"
	}
	hops := "'',''"
	if history {
		hops = "COALESCE(h.final_url,''), COALESCE(h.hops_json,'')"
		join += " LEFT JOIN attempt_history h ON h.attempt_id=a.id"
	}
	return `SELECT l.id,l.source_url,l.target_url,` + read + `,l.is_internal,l.placement,` + anchors + `,
		a.id,a.status_code,COALESCE(a.error_type,''),p.status_code,l.target_status,` + hops + `
		FROM links l
		LEFT JOIN url_attempts a ON a.id=(SELECT max(t.id) FROM url_attempts t
			WHERE t.run_id=l.run_id AND t.normalized_url=` + read + `)
		LEFT JOIN saved_pages p ON p.run_id=l.run_id AND p.normalized_url=` + read +
		join + " WHERE l.run_id=? ORDER BY " + order
}

func scanExportLink(rows *sql.Rows, id int64) (LinkExportRow, error) {
	r := LinkExportRow{Version: 1, Type: "link", RunID: id}
	var raw string
	var page, edge *int
	if err := rows.Scan(&r.EdgeID, &r.Source, &r.Target, &r.Read, &r.Internal, &r.Placement, &r.Position, &r.Anchor,
		&r.AttemptID, &r.TargetStatus, &r.ErrorType, &page, &edge, &r.FinalURL, &raw); err != nil {
		return r, err
	}
	if r.Position != nil && *r.Position < 1 {
		return r, fmt.Errorf("invalid anchor position for link %d", r.EdgeID)
	}
	asked := seo.AttemptStatus(r.ErrorType).IsNetworkError()
	switch {
	case r.AttemptID != nil:
		// A failed latest fetch with no HTTP response supersedes old successes.
		r.StatusSource = "latest_attempt"
		a := URLAttempt{StatusCode: r.TargetStatus}
		if raw != "" && (json.Unmarshal([]byte(raw), &a.Hops) != nil || validateHops(a.Hops) != nil) {
			return r, fmt.Errorf("invalid history for attempt %d", *r.AttemptID)
		}
		if code := a.RedirectStatus(); code != 0 {
			r.RedirectStatus = &code
		}
		if len(a.Hops) > 0 {
			last := a.Hops[len(a.Hops)-1]
			asked = asked || a.Hops[0].StatusCode > 0
			if last.StatusCode > 0 {
				r.WireStatus = &last.StatusCode
			}
			r.Conditional = last.Conditional
			if last.RevalidatedFrom > 0 {
				if !last.Conditional || last.StatusCode != 304 || last.Termination != "revalidated" || last.Truncated || r.TargetStatus == nil || *r.TargetStatus != 200 {
					return r, fmt.Errorf("inconsistent revalidation for attempt %d", *r.AttemptID)
				}
				r.RevalidatedFrom = last.RevalidatedFrom
				r.InheritedHeaders = last.InheritedHeaders
			}
		}
	case page != nil:
		r.TargetStatus, r.StatusSource = page, "saved_page"
	case edge != nil:
		r.TargetStatus, r.StatusSource = edge, "stored_link"
	default:
		r.StatusSource = "unobserved"
	}
	if r.TargetStatus != nil && (*r.TargetStatus < 100 || *r.TargetStatus > 599) {
		return r, fmt.Errorf("invalid HTTP status for link %d", r.EdgeID)
	}
	r.Source = normalize.RedactURL(r.Source)
	// robots.txt or a limit can stop the crawl before it asks for the address.
	if r.Read == r.Target || r.TargetStatus == nil && !asked || r.StatusSource == "unobserved" || r.StatusSource == "stored_link" {
		r.Read = ""
	}
	r.Target = normalize.RedactURL(r.Target)
	r.Read = normalize.RedactURL(r.Read)
	r.FinalURL = normalize.RedactURL(r.FinalURL)
	r.Anchor = normalize.Redact(r.Anchor)
	r.ErrorType = normalize.Redact(r.ErrorType)
	r.Placement = normalize.Redact(r.Placement)
	return r, nil
}

// StreamLinks visits rows in edge and occurrence order. No map of targets,
// materialized run snapshot, or per-URL disposition document is required.
// Return a terminal summary only after every row was consumed successfully.
// Set asWritten if the crawl did not read old HTTP links at their HTTPS address.
func (db *DB) StreamLinks(ctx context.Context, id int64, asWritten bool, visit func(LinkExportRow) error) (LinkExportSummary, error) {
	var empty LinkExportSummary
	if id < 1 || visit == nil {
		return empty, errors.New("link export requires a positive run ID and a visitor")
	}
	tx, err := db.conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	s := LinkExportSummary{Version: 1, Type: "summary", RunID: id}
	var occurrences, history, coverage bool
	err = tx.QueryRowContext(ctx, `SELECT state,
		(SELECT count(*) FROM url_attempts WHERE run_id=runs.id),
		(SELECT count(*) FROM saved_pages WHERE run_id=runs.id),
		EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='link_occurrences'),
		EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='attempt_history'),
		EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='crawl_coverage')
		FROM runs WHERE id=?`, id).Scan(&s.State, &s.Attempts, &s.SavedPages, &occurrences, &history, &coverage)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, fmt.Errorf("unknown run %d", id)
	}
	if err != nil {
		return empty, err
	}
	if coverage {
		err = tx.QueryRowContext(ctx, "SELECT completion_reason,normalization_version FROM crawl_coverage WHERE run_id=?", id).Scan(&s.CompletionReason, &s.NormalizationVersion)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
	}
	rows, err := tx.QueryContext(ctx, exportLinkQuery(occurrences, history, asWritten), id)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		r, err := scanExportLink(rows, id)
		if err != nil {
			return empty, err
		}
		if s.Rows == 0 || last != r.EdgeID {
			last = r.EdgeID
			s.Edges++
			if r.Position == nil {
				s.EdgesWithoutPositions++
			}
			if r.TargetStatus == nil {
				s.EdgesWithoutStatus++
			}
		}
		if err := visit(r); err != nil {
			return empty, err
		}
		s.Rows++
	}
	if err := rows.Err(); err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return s, nil
}
