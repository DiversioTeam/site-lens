package storage

import (
	"path/filepath"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestReadOnlyLegacyAndMigratedRequestEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	project, err := db.CreateProject("test", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://example.org"
	site, err := db.CreateSite(project.ID, origin, "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	a := URLAttempt{RunID: run.ID, RawURL: origin, NormalizedURL: origin, AttemptNumber: 1}
	if err = db.InsertAttempts([]URLAttempt{a}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.conn.Exec("DROP TABLE attempt_history; DROP TABLE crawl_coverage"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		rows, err := db.ListAttempts(run.ID)
		if err != nil || len(rows) != 1 || rows[0].FinalURL != "" || rows[0].Hops != nil {
			t.Fatalf("invented history: %+v, %v", rows, err)
		}
		c, err := db.RunCoverage(run.ID)
		if err != nil || c.CompletionReason != "" || c.Dispositions != nil {
			t.Fatalf("invented coverage: %+v %v", c, err)
		}
	}
	check()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check()
	a.FinalURL = origin
	a.Hops = []seo.ResponseHop{{Sequence: 1, Parent: 5, Try: 1, RequestURL: origin, Termination: "success", StatusCode: 200}}
	if err = db.InsertAttempts([]URLAttempt{a}); err == nil {
		t.Fatal("invalid parent accepted")
	}
	check()
	a.Hops[0].Parent = 0
	if err = db.InsertAttempts([]URLAttempt{a}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListAttempts(run.ID)
	if err != nil || len(rows) != 2 || len(rows[1].Hops) != 1 || rows[0].FinalURL != "" {
		t.Fatalf("bad history: %+v %v", rows, err)
	}
}

func TestPageAccessUsesLatestDeniedHop(t *testing.T) {
	db, id := setupExtractionJSONRun(t)
	defer db.Close()
	const seed = "https://site.test/"
	a := URLAttempt{RunID: id, RawURL: seed, NormalizedURL: seed, AttemptNumber: 1, StatusCode: new(200), FinalURL: seed + "old"}
	b := URLAttempt{RunID: id, RawURL: seed, NormalizedURL: seed, AttemptNumber: 2, FinalURL: seed, ErrorType: string(seo.AttemptRobotsDenied), Hops: []seo.ResponseHop{
		{Sequence: 1, Try: 1, RequestURL: seed, StatusCode: 301, Termination: "redirect"},
		{Sequence: 2, Parent: 1, Try: 1, RequestURL: seed + "shop", Termination: string(seo.AttemptRobotsDenied)},
	}}
	if err := db.InsertAttempts([]URLAttempt{a, b}); err != nil {
		t.Fatal(err)
	}
	got, pages, err := db.PageAccessURLs(id, seed)
	if err != nil || got != seed+"shop" || len(pages) != 0 {
		t.Fatal(got, pages, err)
	}
}
