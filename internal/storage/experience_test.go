package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func experienceFixture(t *testing.T) (*DB, int64) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, err := db.CreateProject("sample", "Sample", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(p.ID, "http://example.test/", "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{"seed_url":"https://example.test:443/guide/"}`)
	if err != nil {
		t.Fatal(err)
	}
	return db, run.ID
}

func validExperienceFixture() seo.ExperienceEvidence {
	const page = "https://example.test/guide/"
	m := seo.LabMetrics{LCP: new(2200.0), TBT: new(150.0), CLS: new(0.0)}
	return seo.ExperienceEvidence{
		Version: 1, CollectedAt: "2026-11-30T12:00:00Z",
		Field:  []seo.FieldObservation{{URL: "https://example.test/", Scope: "origin", FallbackFor: page, Source: "rum", FormFactor: "desktop", Start: "2026-11-01", End: "2026-11-28", Availability: "partial", LCP: new(2010.0)}},
		Lab:    []seo.LabObservation{{URL: page, Template: "guide", FormFactor: "mobile", Engine: "13.8.0", Browser: "160.0.8195.19", Budgets: m, Runs: []seo.LabMetrics{m, m, m}, Diagnostics: []string{"images", "scripts"}, Resources: []seo.LabResource{{URL: "https://example.test/chart.svg", Kind: "image", MaxBytes: 1024}}}},
		Axe:    []seo.AxeScan{{URL: page, State: "initial", Version: "4.14.1", Findings: []seo.AxeFinding{{Rule: "label", Component: "0123456789abcdef01234567", Result: "needs_review", Impact: "serious", Nodes: 1, Criteria: []string{"4.1.2"}}}}},
		Manual: []seo.ManualCheck{{URL: page, State: "modal-open", Check: "focus", Result: "fail"}},
	}
}

func experienceJSON(t *testing.T, e seo.ExperienceEvidence) []byte {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExperienceWriteAndReplayAreCanonicalAndIdempotent(t *testing.T) {
	db, id := experienceFixture(t)
	e := validExperienceFixture()
	e.Field[0].URL = "HTTPS://EXAMPLE.TEST:443"
	e.Field[0].FallbackFor += "?token=private-value"
	e.Lab[0].Resources[0].URL += "?sig=private-value"
	e.Lab[0].Diagnostics = []string{"scripts", "images", "scripts"}
	e.Axe[0].URL += "?key=private-value"
	e.Manual[0].URL += "?code=private-value"
	input := experienceJSON(t, e)
	for range 2 {
		if err := db.SaveExperience(id, e); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(input, experienceJSON(t, e)) {
		t.Fatal("write validation mutated caller input")
	}
	got, err := db.Experience(id)
	if err != nil || len(got) != 1 {
		t.Fatalf("read: %v %+v", err, got)
	}
	if got[0].Field[0].URL != "https://example.test/" || !reflect.DeepEqual(got[0].Lab[0].Diagnostics, []string{"images", "scripts"}) {
		t.Fatalf("normalized observations: %+v", got)
	}
	var digest string
	var raw []byte
	if err := db.conn.QueryRow("SELECT digest,evidence_json FROM experience_evidence WHERE run_id=?", id).Scan(&digest, &raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("private-value")) || bytes.Count(raw, []byte("redacted-")) != 4 || digest != fmt.Sprintf("%x", sha256.Sum256(raw)) || !bytes.Equal(raw, experienceJSON(t, got[0])) {
		t.Fatal("payload did not use the normalized, redacted identity")
	}
	if err := db.SaveExperience(id, got[0]); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	again, err := ro.Experience(id)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("replay mutated evidence: %v", err)
	}
}

func TestExperienceRejectsBadTypedEvidenceOnWriteAndReplay(t *testing.T) {
	db, id := experienceFixture(t)
	const wrong = "https://outside.test/page"
	for _, tc := range []struct {
		name   string
		change func(*seo.ExperienceEvidence)
	}{
		{"version", func(e *seo.ExperienceEvidence) { e.Version = 2 }},
		{"timestamp", func(e *seo.ExperienceEvidence) { e.CollectedAt = "unknown" }},
		{"origin", func(e *seo.ExperienceEvidence) { e.Field[0].URL = wrong }},
		{"fallback", func(e *seo.ExperienceEvidence) { e.Field[0].FallbackFor = wrong }},
		{"field sample", func(e *seo.ExperienceEvidence) { e.Field[0].Availability = "available" }},
		{"from initial site instead of seed", func(e *seo.ExperienceEvidence) { e.Lab[0].URL = "http://example.test/" }},
		{"resource", func(e *seo.ExperienceEvidence) { e.Lab[0].Resources[0].URL = wrong }},
		{"missing budget", func(e *seo.ExperienceEvidence) { e.Lab[0].Budgets.LCP = nil }},
		{"missing trial value", func(e *seo.ExperienceEvidence) { e.Lab[0].Runs[2].TBT = nil }},
		{"missing trials", func(e *seo.ExperienceEvidence) { e.Lab[0].Runs = nil }},
		{"unknown resource type", func(e *seo.ExperienceEvidence) { e.Lab[0].Resources[0].Kind = "credentials" }},
		{"axe", func(e *seo.ExperienceEvidence) { e.Axe[0].URL = wrong }},
		{"raw selector", func(e *seo.ExperienceEvidence) { e.Axe[0].Findings[0].Component = "#email" }},
		{"manual", func(e *seo.ExperienceEvidence) { e.Manual[0].URL = wrong }},
		{"review", func(e *seo.ExperienceEvidence) { e.Manual[0].Result = "unknown" }},
		{"too many observations", func(e *seo.ExperienceEvidence) { e.Manual = make([]seo.ManualCheck, 10001) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := validExperienceFixture()
			tc.change(&e)
			if err := db.SaveExperience(id, e); err == nil {
				t.Fatal("invalid direct write accepted")
			}
			raw := experienceJSON(t, e)
			// Even a matching digest must not bypass the typed validator.
			if _, err := db.conn.Exec("INSERT INTO experience_evidence(run_id,digest,evidence_json) VALUES(?,?,?)", id, experienceDigest(raw), string(raw)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := db.conn.Exec("DELETE FROM experience_evidence WHERE run_id=?", id); err != nil {
					t.Error(err)
				}
			})
			if got, err := db.Experience(id); err == nil || got != nil {
				t.Fatalf("malformed replay accepted: %v", err)
			}
		})
	}
	if err := db.SaveExperience(id+1, validExperienceFixture()); err == nil {
		t.Fatal("orphan write accepted")
	}
}

func TestExperienceRejectsDigestMismatchAndForgedNormalizedRows(t *testing.T) {
	db, id := experienceFixture(t)
	e := validExperienceFixture()
	if err := db.SaveExperience(id, e); err != nil {
		t.Fatal(err)
	}
	raw := string(experienceJSON(t, e))
	if _, err := db.conn.Exec("UPDATE experience_evidence SET evidence_json=? WHERE run_id=?", strings.Replace(raw, "fail", "pass", 1), id); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExperience(id, e); err == nil {
		t.Fatal("idempotent import silently accepted different stored bytes")
	}
	if _, err := db.Experience(id); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("expected digest error, got %v", err)
	}
	for _, bad := range []string{
		strings.Replace(raw, `"version":1`, `"version":2,"version":1`, 1),
		strings.Replace(raw, `"version":1`, `"version":1,"unknown":true`, 1),
		`{"version":1,"lab":[null]}`,
	} {
		if _, err := db.conn.Exec("UPDATE experience_evidence SET digest=?,evidence_json=? WHERE run_id=?", experienceDigest([]byte(bad)), bad, id); err != nil {
			t.Fatal(err)
		}
		if got, err := db.Experience(id); err == nil || got != nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("untrusted row accepted or printed: %v", err)
		}
	}
	// An earlier version did not know every name of a key.
	old := strings.Replace(raw, "/guide/", "/guide/?auth[token]=private-value", 1)
	if _, err := db.conn.Exec("UPDATE experience_evidence SET digest=?,evidence_json=? WHERE run_id=?", experienceDigest([]byte(old)), old, id); err != nil {
		t.Fatal(err)
	}
	got, err := db.Experience(id)
	if err != nil || len(got) != 1 || strings.Contains(string(experienceJSON(t, got[0])), "private-value") {
		t.Fatal(got, err)
	}
}

func TestExperienceLegacyFallbackAndMissingTable(t *testing.T) {
	db, id := experienceFixture(t)
	if _, err := db.conn.Exec(`UPDATE runs SET config_json='{}' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	e := seo.ExperienceEvidence{Version: 1, CollectedAt: "2026-11-30T12:00:00Z", Manual: []seo.ManualCheck{{URL: "http://example.test/", State: "initial", Check: "keyboard", Result: "needs_review"}}}
	if err := db.SaveExperience(id, e); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(`UPDATE runs SET config_json='{"seed_url":"https://example.test/"}' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Experience(id); err == nil {
		t.Fatal("existing data escaped run origin check")
	}
	if _, err := db.conn.Exec("DROP TABLE experience_evidence"); err != nil {
		t.Fatal(err)
	}
	legacy, err := OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if got, err := legacy.Experience(id); err != nil || got != nil {
		t.Fatalf("legacy replay = %+v, %v", got, err)
	}
}
