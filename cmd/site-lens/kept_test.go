package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func threePages(t *testing.T) {
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" || r.URL.Path == "/llms.txt" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><title>`+strings.Repeat("a", 65)+`</title><a href="/a">A</a><a href="/b">B</a></html>`)
	})
}

// Resume may go back to an earlier point, but only after all its checks.
func TestRejectedResumeKeepsPages(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON saved_pages WHEN NEW.normalized_url LIKE '%/b' BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
		t.Fatal(err)
	}
	saved := func(want int) {
		t.Helper()
		if pages, err := db.ListPages(1); err != nil || len(pages) != want {
			t.Fatal(len(pages), err)
		}
	}
	if err := os.WriteFile("small.json", []byte(`{"crawl":{"max_requests":5,"delay":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", "run.db", "--config", "small.json", "crawl", "run", "https://site.test/"}); err == nil {
		t.Fatal("the write succeeded")
	}
	saved(2)
	if err := run([]string{"--db", "run.db", "crawl", "resume", "--run", "1"}); err == nil || !strings.Contains(err.Error(), "different crawl settings") {
		t.Fatal(err)
	}
	saved(2)
}

func TestReportFoldersBelongToOneRun(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	if err := os.WriteFile("c.json", []byte(`{"data_dir":"data","crawl":{"delay":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ordinaryCLI(t, "--config", "c.json", "crawl", "run", "https://site.test/", "--project", "demo")
	}
	ordinaryCLI(t, "--config", "c.json", "report", "generate", "--run", "1")
	first, _ := filepath.Glob("data/projects/demo/reports/2*")
	if len(first) != 1 {
		t.Fatal(first)
	}
	// Run 1 keeps its folder, run 2 and a folder of notes do not share it.
	ordinaryCLI(t, "--config", "c.json", "report", "generate", "--run", "1")
	ordinaryCLI(t, "--config", "c.json", "report", "generate", "--run", "2")
	if all, _ := filepath.Glob("data/projects/demo/reports/2*"); len(all) != 2 {
		t.Fatal(all)
	}
	if b, err := os.ReadFile(filepath.Join(first[0], "manifest.json")); err != nil || !strings.Contains(string(b), `"run_id": 1`) {
		t.Fatal(string(b), err)
	}
	if err := os.Mkdir("mine", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("mine/summary.md", []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", "run.db", "report", "generate", "--run", "1", "--out", "mine"}); err == nil {
		t.Fatal("took a folder of notes")
	}
	done := make(chan error, 2)
	for _, id := range []string{"1", "2"} {
		go func() {
			done <- run([]string{"--db", "run.db", "report", "generate", "--read-only", "--run", id, "--out", "both"})
		}()
	}
	if a, b := <-done, <-done; (a == nil) == (b == nil) {
		t.Fatal("one folder needs one owner", a, b)
	}
}

func TestOutputPathsNearTheDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"new/x.db", "new/x.db-wal", "new/x.db-shm", "new/x.db-journal", "./new/../new/x.db"} {
		if protectOutput("new/x.db", path) == nil {
			t.Error(path)
		}
	}
	if err := protectOutput("new/x.db", "new/report"); err != nil {
		t.Error(err)
	}
}

func TestAuditChecksTheFolderFirst(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	t.Chdir(t.TempDir())
	asked := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { asked = true })
	if err := os.Mkdir("locked", 0500); err != nil {
		t.Fatal(err)
	}
	err := run([]string{"--db", "run.db", "audit", "https://site.test/", "--out", "locked/report"})
	if err == nil || !strings.Contains(err.Error(), "--out") || asked {
		t.Fatal(err, asked)
	}
	if left, _ := filepath.Glob("site-lens-report-*"); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestIncompleteOutputIsAnError(t *testing.T) {
	old := os.Stdout
	defer func() { os.Stdout = old }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	os.Stdout = w
	defer w.Close()
	if printAll("{}") == nil {
		t.Error("nobody received the output")
	}
}

// Two spellings were two pages once. A new check must not mix them up.
func TestOldAddressesStayApart(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	ordinaryCLI(t, "crawl", "run", "https://site.test/", "--delay", "0")
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"UPDATE crawl_coverage SET normalization_version='url-v3'",
		"UPDATE saved_pages SET normalized_url='https://site.test/a?v=%41',raw_url='https://site.test/a?v=%41' WHERE normalized_url LIKE '%/a'",
		"UPDATE saved_pages SET normalized_url='https://site.test/a?v=A',raw_url='https://site.test/a?v=A' WHERE normalized_url LIKE '%/b'",
	} {
		if _, err := db.Conn().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if out := ordinaryCLI(t, "crawl", "issues", "--run", "1", "--url", "site.test/a?v=%41"); !strings.Contains(out, "url=https://site.test/a?v=%41") {
		t.Error(out)
	}
	if err := run([]string{"--db", "run.db", "crawl", "issues", "--run", "1", "--url", "https://site.test/a?v=%61"}); err == nil {
		t.Error("guessed an address")
	}
}

// A tail without a new page still holds requests that the site has answered.
func TestSpentRequestsWaitForTheResume(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON saved_pages WHEN NEW.normalized_url LIKE '%/a' BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", "run.db", "crawl", "run", "https://site.test/", "--delay", "0"}); err == nil || !strings.Contains(err.Error(), "stopped early") {
		t.Fatal(err)
	}
	if ok, err := db.Recoverable(1); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestReportFolderIsNoLink(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	ordinaryCLI(t, "crawl", "run", "https://site.test/", "--delay", "0")
	if err := os.Mkdir("empty", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("empty", "link"); err != nil {
		t.Skip(err)
	}
	for _, out := range []string{"link", "link/"} {
		if err := run([]string{"--db", "run.db", "report", "generate", "--run", "1", "--out", out}); err == nil {
			t.Error("wrote through a link")
		}
	}
	if st, err := os.Lstat("link"); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link is gone", err)
	}
	if left, err := os.ReadDir("empty"); err != nil || len(left) != 0 {
		t.Error(left, err)
	}
	undo, err := claimReportFolder("empty", report.ReportData{RunKey: "x"})
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if _, err := os.Stat("empty"); err != nil {
		t.Error("removed a folder that was there before", err)
	}
}

// A run that was killed has no coverage yet, only its settings.
func TestAddressOfAnUnfinishedRun(t *testing.T) {
	t.Chdir(t.TempDir())
	threePages(t)
	ordinaryCLI(t, "crawl", "run", "https://site.test/", "--delay", "0")
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Conn().Exec("DELETE FROM crawl_coverage"); err != nil {
		t.Fatal(err)
	}
	ordinaryCLI(t, "crawl", "issues", "--run", "1", "--url", "HTTPS://site.test:443/a#top")
}

// Broken addresses are results too. A resume may not drop them when the limit
// leaves no room to ask again, and it may never go past that limit.
func TestResumeKeepsBrokenAddressesAndTheLimit(t *testing.T) {
	for _, c := range []struct {
		trigger, refusal string
		redirect         string
	}{
		{"BEFORE INSERT ON crawl_recovery WHEN NEW.attempted > 1", "cannot continue", ""},
		{"BEFORE INSERT ON crawl_recovery WHEN NEW.attempted > 1", "cannot continue", "http://[broken"},
		{"BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/dead2'", "cannot continue", ""},
	} {
		t.Run(c.trigger, func(t *testing.T) {
			t.Chdir(t.TempDir())
			hits := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				hits++
				if c.redirect != "" && r.URL.Path != "/" && r.URL.Path != "/robots.txt" {
					w.Header().Set("Location", c.redirect)
					w.WriteHeader(302)
					return
				}
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, `<title>Home</title><a href="/dead1">1</a><a href="/dead2">2</a>`)
			})
			db, err := storage.Open("run.db")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Conn().Exec("CREATE TRIGGER refuse " + c.trigger + " BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("c.json", []byte(`{"crawl":{"max_requests":4,"delay":0}}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"--db", "run.db", "--config", "c.json", "crawl", "run", "https://site.test/"}); err == nil {
				t.Fatal("the write succeeded")
			}
			if _, err := db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
				t.Fatal(err)
			}
			before, _ := db.ListAttempts(1)
			if err := run([]string{"--db", "run.db", "--config", "c.json", "crawl", "resume", "--run", "1", "--read-again"}); err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Error(err)
			}
			if after, err := db.ListAttempts(1); err != nil || len(after) != len(before) || len(after) < 2 || hits > 4 {
				t.Error(len(before), len(after), hits, err)
			}
		})
	}
}
