package storage

import (
	"cmp"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"

	"modernc.org/sqlite"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Match the display spelling even for old captures with unredacted URLs.
// SQLite's built-in lower only handles ASCII.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("lens_destination", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		raw, _ := args[0].(string)
		key, _ := normalize.Normalize(normalize.RedactURL(raw))
		return key, nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("lens_url", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		raw, _ := args[0].(string)
		return normalize.RedactURL(raw), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("lens_read", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		source, _ := args[0].(string)
		target, _ := args[1].(string)
		return cmp.Or(normalize.SecureKey(source, target), target), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("lens_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		raw, _ := args[0].(string)
		return strings.ToLower(raw), nil
	})
}

// failsColumn tells for one attempt whether it counts as failed.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("lens_fails", 4, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		status, _ := args[0].(string)
		code, _ := args[1].(int64)
		address, _ := args[2].(string)
		raw, _ := args[3].(string)
		var hops []seo.ResponseHop
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &hops); err != nil {
				return nil, fmt.Errorf("decode redirects: %w", err)
			}
		}
		return seo.Fails(seo.AttemptStatus(status), int(code), address, hops), nil
	})
}

// QueryIssues keeps insertion order. Count matches before limiting the IDs
// so the window never needs to hold the full evidence for each issue.
func (db *DB) QueryIssues(id int64, code, category, severity, contains string, limit int) ([]seo.DetectedIssue, int, error) {
	return db.readIssues(`WITH matches AS (
 SELECT id AS selected, count(*) OVER () AS total FROM issues
 WHERE run_id=? AND (?='' OR issue_code=?) AND (?='' OR lower(category)=?)
 AND (?='' OR lower(severity)=?) AND (?='' OR instr(lens_lower(lens_url(url)),?)>0)
 ORDER BY id LIMIT ?)
 `+issueColumns+`, total FROM issues JOIN matches ON selected=id ORDER BY id`,
		id, code, code, category, category, severity, severity, contains, contains, limit)
}

func (db *DB) HasIssues(id int64) (bool, error) {
	var ok bool
	err := db.conn.QueryRow("SELECT EXISTS(SELECT 1 FROM issues WHERE run_id=?)", id).Scan(&ok)
	return ok, err
}

// Select the last inserted attempt per displayed URL before testing status.
// Also expose successful redirect destinations without duplicating direct attempts.
func (db *DB) QueryAttempts(id int64, status, contains string, limit int) ([]URLAttempt, int, error) {
	fields, join, err := db.historyColumns()
	if err != nil {
		return nil, 0, err
	}
	hops := "'[]'"
	historyJoin := ""
	if join != "" && (status == "3xx" || len(status) == 3 && status[0] == '3' || status == "broken" || status == "error" || status == "blocked") {
		hops = "h.hops_json"
		historyJoin = join
	}
	// Keep a direct attempt in preference to an indirect observation.
	destinations := ""
	if join != "" && (status == "all" || strings.HasPrefix(status, "2")) {
		destinations = `, terminal AS (
 SELECT max(id) latest_id,lens_destination(h.final_url) address,1 indirect
 FROM url_attempts JOIN attempt_history h ON h.attempt_id=id
 WHERE run_id=?1 AND status_code BETWEEN 200 AND 299 AND coalesce(error_type,'') IN ('','success')
 AND h.final_url!='' AND h.final_url!=normalized_url AND NULLIF(h.hops_json,'')->>'$[#-1].status_code'=status_code
 GROUP BY address)
 `
		destinations += `, observed AS (SELECT * FROM latest UNION ALL SELECT * FROM terminal t
 WHERE address!='' AND NOT EXISTS(SELECT 1 FROM latest l WHERE l.address=t.address))`
	} else {
		destinations = ", observed AS (SELECT * FROM latest)"
	}
	const columns = `SELECT run_id,
 CASE WHEN indirect THEN address ELSE raw_url END,
 CASE WHEN indirect THEN address ELSE normalized_url END,` + attemptDetails +
		`CASE WHEN indirect THEN '' ELSE COALESCE(redirect_chain_json,'') END,`
	if join != "" {
		fields = `COALESCE(h.final_url,''), CASE WHEN indirect THEN
 json_array(json_set(json_extract(h.hops_json,'$[#-1]'),'$.sequence',1,'$.parent',0,'$.try',1))
 ELSE COALESCE(h.hops_json,'') END`
	}
	query := `WITH latest AS (
 SELECT max(id) AS latest_id, lens_url(normalized_url) AS address,0 indirect
 FROM url_attempts WHERE run_id=? GROUP BY address
 )` + destinations + `, matches AS (
 SELECT latest_id AS selected, address,indirect, count(*) OVER () AS total
 FROM observed JOIN url_attempts ON latest_id=id ` + historyJoin + `
 WHERE (?='' OR instr(lens_lower(address),?)>0) AND CASE
 WHEN ?4='all' THEN 1
 WHEN ?4 IN ('rate_limited','blocked') AND status_code=429 THEN 1
 WHEN ?4='file_too_large' THEN ifnull(error_type,'')='file_too_large'
 WHEN ?4='3xx' AND (json_array_length(NULLIF(redirect_chain_json,''))>0 OR (status_code BETWEEN 300 AND 399 AND status_code!=304)) THEN 1
 WHEN ?4 LIKE '3__' AND EXISTS(
 SELECT 1 FROM json_each(` + hops + `) j
 WHERE j.value->>'status_code' BETWEEN 300 AND 399 AND
 (CAST(j.value->>'status_code' AS TEXT)=?4 OR
 (?4='3xx' AND j.value->>'status_code'!=304 AND j.value->>'try'= ` + hops + `->>'$[#-1].try'))) THEN 1
 WHEN ?4 IN ('broken','error') AND lens_fails(error_type,status_code,raw_url,` + hops + `) THEN 1
 WHEN error_type='out_of_scope' AND ?4 IN ('broken','error','blocked') THEN lens_fails(error_type,status_code,raw_url,` + hops + `)=(?4!='blocked')
 WHEN error_type IN ('budget_exceeded','robots_unavailable','robots_denied','filtered_out','out_of_scope','rate_limited')
 THEN ?4 IN ('blocked',error_type) OR status_code/100 BETWEEN 4 AND 5 AND ?4 IN (CAST(status_code AS TEXT),(status_code/100)||'xx')
 WHEN ?4 IN ('broken','error') AND status_code IN (401,403,429) THEN 0
 WHEN ?4 IN ('broken','error') THEN status_code IS NULL OR status_code>=400 OR error_type IN ('redirect_loop','redirect_limit','invalid_redirect','extraction_failed')
 WHEN status_code IS NULL THEN ?4 IN ('network','0')
 WHEN ?4 IN ('2xx','3xx','4xx','5xx') THEN (status_code/100)||'xx'=?4
 ELSE CAST(status_code AS TEXT)=?4 END
 ORDER BY address LIMIT ?5)
 ` + columns + fields + `,total FROM matches JOIN url_attempts ON selected=id ` + join + ` ORDER BY address`
	return db.readAttempts(query, id, contains, contains, status, limit)
}

// ReportRuns omits saved queues and settings. Callers load full data only
// for runs they need to compare or summarize.
func (db *DB) ReportRuns(siteID int64) ([]*Run, error) {
	rows, err := db.conn.Query("SELECT id,state,created_at FROM runs WHERE site_id=? ORDER BY created_at DESC,id DESC", siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []*Run
	for rows.Next() {
		r := new(Run)
		if err := rows.Scan(&r.ID, &r.State, &r.CreatedAt); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
