package adapter

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// The fixtures include two distinct schema 3 shapes in the source history.
// Never use a personal database.
func TestPortabilityHistoricalReports(t *testing.T) {
	stages := []string{"records", "add3", "add3-analytics", "add4", "add5", "add6", "add7"}
	for last, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			conn, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetMaxOpenConns(1)
			for _, name := range append([]string{"schema1"}, stages[:last+1]...) {
				sql, err := os.ReadFile(filepath.Join("..", "..", "testdata", "portability", name+".sql"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(string(sql)); err != nil {
					t.Fatalf("fixture %s: %v", name, err)
				}
			}
			backup := filepath.Join(t.TempDir(), "backup.db")
			if _, err := conn.Exec("VACUUM INTO ?", backup); err != nil {
				t.Fatal(err)
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			want := portabilityReport(t, path, last)
			for range 2 {
				db, err := storage.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				var count int
				if err := db.Conn().QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('page_validators','link_occurrences','crawl_checkpoints')").Scan(&count); err != nil || count != 3 {
					t.Fatalf("schema upgrade %d %v", count, err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				if got := portabilityReport(t, path, last); !reflect.DeepEqual(got, want) {
					t.Fatalf("upgrade changed report %v, want %v", got, want)
				}
			}
			if got := portabilityReport(t, backup, last); !reflect.DeepEqual(got, want) {
				t.Fatalf("backup changed report %v, want %v", got, want)
			}
		})
	}
}

func portabilityReport(t *testing.T, path string, stage int) map[string]string {
	t.Helper()
	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err := db.Conn().QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("database integrity %s %v", integrity, err)
	}
	pages, err := db.ListPages(1)
	if err != nil || len(pages) != 2 || !reflect.DeepEqual(pages[0].H2, []string{"Legacy single heading"}) || !reflect.DeepEqual(pages[1].H2, []string{"Preparation", "Verification"}) {
		t.Fatalf("heading evidence changed %+v %v", pages, err)
	}
	if (pages[0].Indexing != nil) != (stage >= 4) {
		t.Fatal("indexing availability changed")
	}
	passages, err := db.ListPassages(1)
	wantPassages, wantRestrictions := 0, 0
	if stage >= 3 {
		wantRestrictions = 1
	}
	if stage >= 5 {
		wantPassages = 2
	}
	if err != nil || len(passages) != wantPassages {
		t.Fatalf("passage availability %d %v", len(passages), err)
	}
	d, err := LoadReportData(db, 1, ReportLoadOptions{IncludeSiteHistory: true, IncludeAnalytics: true, GeneratedAtOverride: "2025-06-16T18:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Run.ID != 1 || d.Run.CreatedAt != "2025-06-15 11:00:00" || d.Coverage.SavedHTMLPages != 2 || d.Provenance.RuleVersion != "extraction-issues-v11" || d.Coverage.NoSnippetPages != wantRestrictions {
		t.Fatalf("wrong historical report %+v, %+v %+v", d.Run, d.Coverage, d.Provenance)
	}
	if (d.Experience != nil) != (stage == 6) || (d.Rendering != nil) != (stage == 6) {
		t.Fatal("browser or experience evidence changed")
	}
	if stage == 6 && (len(d.Experience.Manual) != 1 || d.Rendering.Unknown != 1) {
		t.Fatal("partial observations became successes")
	}
	data, err := report.RenderJSON(d)
	if err != nil {
		t.Fatal(err)
	}
	stakeholder, err := report.RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	technical, err := report.RenderTechnicalHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for name, body := range map[string]string{"json": string(data), "summary": report.RenderMarkdown(d), "stakeholder": stakeholder, "technical": technical} {
		if body == "" {
			t.Fatalf("missing %s", name)
		}
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	}
	return hashes
}

func TestPortabilityDecodesVersionOneReport(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "portability", "report-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var old report.ReportData
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	if old.Provenance.GeneratorVersion != "site-lens-report-v1" || old.Provenance.SchemaVersion != "3" || old.Health.Overall == nil || *old.Health.Overall != 97 || len(old.Trend) != 1 ||
		len(old.IssueGroups) != 1 || old.IssueGroups[0].Code != "missing_title" || old.Rendering != nil || old.Experience != nil || old.Graph != nil {
		t.Fatal("version one evidence changed or acquired invented observations")
	}
}
