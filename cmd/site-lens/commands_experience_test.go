package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestExperienceOfflineReplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "experience.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.CreateProject("fixture", "Local fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.CreateSite(p.ID, "https://example.test/", "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := db.CreateRun(s.ID, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SetRunState(r.ID, "completed"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "experience.json")
	raw := `{"version":1,"collected_at":"2026-09-30T12:00:00Z",
		"field":[{"url":"https://example.test/","source":"rum","scope":"url","availability":"available","sample_count":300,"period_start":"2026-09-01","period_end":"2026-09-27","form_factor":"mobile","lcp_p75_ms":3200,"inp_p75_ms":140,"cls_p75":0}],
		"axe":[{"url":"https://example.test/","state":"initial","version":"4.14.1","passed_rules":10,"findings":[{"rule":"label","component":"0123456789abcdef01234567","nodes":1,"impact":"serious","result":"needs_review","criteria":["4.1.2"]}]}],
		"manual":[{"url":"https://example.test/","state":"modal-open","check":"focus","result":"fail"}]}`
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := []string{"--db", path, "experience", "import", "--run", "1", "--file", file}
	if err := run(append(cmd, "--read-only")); err == nil {
		t.Fatal("read-only import should fail")
	}
	for range 2 {
		if err := run(cmd); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, []byte(strings.Replace(raw, "0123456789abcdef01234567", "#username", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(cmd); err == nil {
		t.Fatal("accepted raw DOM selector")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "markdown", "html"} {
		if err := run([]string{"--db", path, "experience", "summary", "--run", "1", "--format", format, "--read-only"}); err != nil {
			t.Fatal(err)
		}
	}
	read, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	sets, err := read.Experience(1)
	if err != nil || len(sets) != 1 {
		t.Fatalf("duplicate imports: %v %+v", err, sets)
	}
	for _, replay := range []bool{false, true} {
		r, err := adapter.LoadReportData(read, 1, adapter.ReportLoadOptions{EvaluateInMemory: replay})
		if err != nil {
			t.Fatal(err)
		}
		e := r.Experience
		if e == nil || e.Field[0].Result != "above_target" || e.Scans[0].NeedsReview != 1 || e.Manual[0].Result != "fail" {
			t.Fatalf("experience lost: %+v", e)
		}
		out, err := json.Marshal(r)
		if err != nil || !strings.Contains(string(out), `"experience"`) {
			t.Fatal("missing replay output")
		}
		other, err := adapter.LoadReportData(read, 2, adapter.ReportLoadOptions{})
		if err != nil || other.Experience != nil || !reflect.DeepEqual(other.Health, r.Health) {
			t.Fatalf("cross-run leak or changed health: %v %+v", err, other)
		}
	}
}
