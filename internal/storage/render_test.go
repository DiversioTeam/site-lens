package storage

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func renderSource(t *testing.T, db *DB, runID int64, urls ...string) {
	t.Helper()
	for _, url := range urls {
		_, err := db.InsertPages([]SavedPage{{RunID: runID, RawURL: url, NormalizedURL: url, Title: "Original title", ContentType: "text/html", StatusCode: 200, IsInternal: true}})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func observedRender(url string) seo.RenderObservation {
	return seo.RenderObservation{
		URL: url, Version: 1, Status: "observed", Reason: "enhanced",
		// Historical pins must survive replay after the live worker changes.
		Browser: "129.0.6668.58", Playwright: "1.48.0",
		Before:   seo.RenderSignals{Title: strings.Repeat("a", 64)},
		After:    &seo.RenderSignals{Title: strings.Repeat("a", 64), Text: strings.Repeat("b", 64), TextBytes: 48, Links: strings.Repeat("c", 64), LinkCount: 1},
		Changes:  []string{"main_text", "links"},
		Requests: 3, Blocked: 1, Failed: 1, ResourceBytes: 50,
		Axe: &seo.AxeScan{
			URL: url, State: "initial", Version: "4.11.0", PassedRules: 23,
			Findings: []seo.AxeFinding{{Rule: "label", Component: strings.Repeat("a", 24), Impact: "critical", Result: "violation", Criteria: []string{"4.1.2"}, Nodes: 1}},
		},
	}
}

func TestRenderImmutableAndReadOnlyReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "render.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("render", "Render", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com/", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	observed := observedRender("https://example.com/a")
	uncertain := observedRender("https://example.com/b")
	uncertain.Status, uncertain.Reason = "unknown", "hydration_error"
	uncertain.Diagnostics = []string{"hydration_error", "navigation_blocked", "resource_limit"}
	missing := seo.RenderObservation{URL: "https://example.com/c", Version: 1, Status: "unknown", Reason: "worker_unavailable"}
	renderSource(t, db, run.ID, observed.URL, uncertain.URL, missing.URL)
	for _, o := range []seo.RenderObservation{missing, uncertain, observed} {
		if err := db.SaveRender(run.ID, o); err != nil {
			t.Fatal(err)
		}
	}
	changed := observed
	changed.Reason = "empty_shell"
	if err := db.SaveRender(run.ID, changed); err == nil {
		t.Fatal("duplicate overwrote a prior observation")
	}
	if err := db.SaveRender(other.ID, observed); err == nil {
		t.Fatal("accepted another run's source page")
	}
	if got, err := db.ListRenders(other.ID); err != nil || len(got) != 0 {
		t.Fatalf("other run: %+v (%v)", got, err)
	}
	renderSource(t, db, other.ID, observed.URL)
	if err := db.SaveRender(other.ID, changed); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, reader := range []*DB{db, ro} {
		got, err := reader.ListRenders(run.ID)
		if err != nil || !reflect.DeepEqual(got, []seo.RenderObservation{observed, uncertain, missing}) {
			t.Fatalf("original observations changed: %+v, %v", got, err)
		}
		pages, err := reader.ListPages(run.ID)
		if err != nil || len(pages) != 3 || pages[0].Title != "Original title" || pages[0].JsRendered {
			t.Fatalf("source evidence mutated: %+v (%v)", pages, err)
		}
	}
	if err := ro.SaveRender(run.ID, changed); err == nil {
		t.Fatal("read-only insert succeeded")
	}
}

func TestRenderLegacyAndMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec("DROP TABLE render_observations"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ro.ListRenders(1); err != nil || got != nil {
		t.Fatalf("legacy = %+v, %v", got, err)
	}
	var count int
	if err := ro.Conn().QueryRow("SELECT count(*) FROM sqlite_master WHERE name='render_observations'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("read-only migrated a legacy schema: %d, %v", count, err)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	if err := upgraded.Conn().QueryRow("SELECT count(*) FROM render_observations").Scan(&count); err != nil || count != 0 {
		t.Fatalf("migration invented evidence: %d, %v", count, err)
	}
	if _, err := upgraded.Conn().Exec("ALTER TABLE render_observations RENAME COLUMN observation_json TO unexpected"); err != nil {
		t.Fatal(err)
	}
	if _, err := upgraded.ListRenders(1); err == nil {
		t.Fatal("bad schema silently treated as legacy")
	}
}

func TestRenderValidationOnWritesAndReads(t *testing.T) {
	db, id := setupExtractionJSONRun(t)
	defer db.Close()
	const url = "https://example.com/guide"
	renderSource(t, db, id, url)
	for _, tc := range []struct {
		name   string
		mutate func(*seo.RenderObservation)
	}{
		{"status", func(o *seo.RenderObservation) { o.Status = "guessed" }},
		{"observed missing DOM", func(o *seo.RenderObservation) { o.After = nil }},
		{"negative source count", func(o *seo.RenderObservation) { o.Before.Blocks = -1 }},
		{"negative DOM count", func(o *seo.RenderObservation) { o.After.TextBytes = -1 }},
		{"bad digest", func(o *seo.RenderObservation) { o.After.Title = strings.Repeat("z", 64) }},
		{"raw title", func(o *seo.RenderObservation) { o.Before.Title = "full page title" }},
		{"invalid counters", func(o *seo.RenderObservation) { o.Blocked = o.Requests }},
		{"negative bytes", func(o *seo.RenderObservation) { o.ResourceBytes = -1 }},
		{"diagnostic text", func(o *seo.RenderObservation) { o.Diagnostics = []string{"full error body"} }},
		{"version", func(o *seo.RenderObservation) { o.Version = 2 }},
		{"raw browser", func(o *seo.RenderObservation) { o.Browser = "arbitrary browser data" }},
		{"wrong axe subject", func(o *seo.RenderObservation) { o.Axe.URL += "/other" }},
		{"raw axe component", func(o *seo.RenderObservation) { o.Axe.Findings[0].Component = "<div>" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := observedRender(url)
			tc.mutate(&o)
			if err := db.SaveRender(id, o); err == nil {
				t.Fatal("invalid render accepted")
			}
			raw, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Conn().Exec("INSERT INTO render_observations(run_id,url,observation_json) VALUES (?,?,?)", id, url, string(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ListRenders(id); err == nil {
				t.Fatal("invalid stored observation trusted")
			}
			if _, err := db.Conn().Exec("DELETE FROM render_observations WHERE run_id=?", id); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, invalid := range []string{"https://user:secret@example.com/guide", "https://example.com/guide?token=private", "file:///guide"} {
		if err := validRender(observedRender(invalid)); err == nil {
			t.Fatal("invalid URL accepted")
		}
	}
	for _, test := range []struct{ raw, reason string }{
		{`{"version":2,"new_schema":true}`, "unsupported render observation version 2"},
		{`{"version":1,"unknown":true}`, "invalid v1 render observation fields"},
		{`{"version":1,"status":"unknown","reason":"timeout","url":"https://example.com/other"}`, "inconsistent render observation identity"},
	} {
		if _, err := db.Conn().Exec("INSERT OR REPLACE INTO render_observations(run_id,url,observation_json) VALUES (?,?,?)", id, url, test.raw); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ListRenders(id); err == nil || !strings.Contains(err.Error(), test.reason) {
			t.Fatalf("wanted %q, got %v", test.reason, err)
		}
	}
}

// Version 0.3.0 did not know every name of a key.
func TestOldEvidenceShowsNoKeys(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("old", "Old", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com/", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "https://example.com/a?auth[token]=private-value"
	raw, err := json.Marshal(observedRender(secret))
	if err != nil {
		t.Fatal(err)
	}
	renderSource(t, db, run.ID, secret)
	set, err := json.Marshal(seo.ObservationSet{
		ObservationWindow: seo.ObservationWindow{ObservationSeries: seo.ObservationSeries{InspectionURL: secret, Filters: map[string]string{"page": secret}}},
		Rows:              []seo.Observation{{ObservationKey: seo.ObservationKey{Page: secret, Query: "from " + secret, SessionSource: secret}, Inspection: &seo.IndexObservation{UserCanonical: secret, GoogleCanonical: secret, CoverageState: "See " + secret}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec("INSERT INTO render_observations(run_id,url,observation_json) VALUES(?,?,?)", run.ID, secret, string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec("INSERT INTO observation_sets(site_id,source,scope,period_end,identity,revision,payload_json) VALUES(?,'gsc','overall','2026-08-31','x',1,?)", site.ID, set); err != nil {
		t.Fatal(err)
	}
	renders, err := db.ListRenders(run.ID)
	if err != nil || len(renders) != 1 || strings.Contains(renders[0].URL, "private-value") {
		t.Error(renders, err)
	}
	sets, err := db.ListObservations(site.ID, "", "", false)
	if shown, _ := json.Marshal(sets); err != nil || len(sets) != 1 || bytes.Contains(shown, []byte("private-value")) {
		t.Fatal(string(shown), err)
	}
	one, err := db.GetObservations(site.ID, sets[0].ID)
	if shown, _ := json.Marshal(one); err != nil || bytes.Contains(shown, []byte("private-value")) {
		t.Error(string(shown), err)
	}
}
