package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestAnalyticsObservationCommands(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.CreateProject("sample", "Sample", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(p.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	invoke := func(sub string, args ...string) error {
		return run(append([]string{"--db", path, "analytics", sub, "--site", "example.com"}, args...))
	}
	manifest := filepath.Join(dir, "manifest.json")
	response := filepath.Join(dir, "response.json")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i, s := range []string{"overall", "overall", "generativeAi"} {
		write(manifest, fmt.Sprintf(`{"version":1,"source":"gsc","property_id":"sc-domain:example.com","scope":"%s","type":"web","grain":"page","timezone":"America/Los_Angeles","period_start":"2026-09-0%d","period_end":"2026-09-0%d","completeness":"partial","revision":1,"retrieved_at":"2026-10-01T00:00:00Z"}`, s, i+1, i+1))
		write(response, fmt.Sprintf(`{"rows":[{"keys":["https://example.com/pricing?token=private-value"],"clicks":%d,"impressions":30}]}`, i))
		for range 2 {
			if err := invoke("import-observations", "--file", manifest, "--data", response); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := invoke("observations", "--read-only", "--source", "gsc", "--scope", "overall", "--history"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("compare", "--base", "1", "--target", "2", "--read-only"); err != nil {
		t.Fatal(err)
	}
	if err := invoke("compare", "--base", "1", "--target", "3"); err == nil {
		t.Fatal("compared incompatible scopes")
	}
	for _, sub := range []string{"fetch", "import", "import-observations"} {
		if err := invoke(sub, "--read-only", "--file", manifest); err == nil {
			t.Errorf("%s ignored --read-only", sub)
		}
	}
	if err := invoke("fetch", "--file", manifest); err == nil {
		t.Fatal("implicit credentials accepted")
	}
	write(manifest, `{"version":1,"source":"web","property_id":"https://other.example/","scope":"visits","type":"aggregate","grain":"property","timezone":"UTC","period_start":"2026-09-01","period_end":"2026-09-07","completeness":"partial","revision":1,"retrieved_at":"2026-10-01T00:00:00Z","rows":[{"sessions":50}]}`)
	if err := invoke("import-observations", "--file", manifest); err == nil {
		t.Fatal("wrong property accepted")
	}
	db, err = storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	history, err := db.ListObservations(site.ID, "", "", true)
	if err != nil || len(history) != 3 {
		t.Fatalf("history: %v %+v", err, history)
	}
	for _, rec := range history {
		if strings.Contains(rec.Rows[0].Page, "private-value") {
			t.Fatal("stored private URL")
		}
	}
	legacy, err := db.ListAnalyticsSnapshots(site.ID)
	if err != nil || len(legacy) != 0 {
		t.Fatal("scoped results leaked into unscoped legacy summaries")
	}
}

func TestObservationLookupRejectsAmbiguousDomain(t *testing.T) {
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, slug := range []string{"primary", "alternate"} {
		p, err := db.CreateProject(slug, slug, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.CreateSite(p.ID, "https://example.com/", "example.com", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := lookupSiteByRef(db, "Example.com"); err == nil || !strings.Contains(err.Error(), "numeric site ID") {
		t.Fatalf("ambiguous lookup returned %v", err)
	}
	if s, err := lookupSiteByRef(db, "2"); err != nil || s.ID != 2 {
		t.Fatalf("numeric lookup: %+v %v", s, err)
	}
}
