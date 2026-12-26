package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/DiversioTeam/site-lens/internal/report"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestVisibleBeforeNetwork(t *testing.T) {
	t.Chdir(t.TempDir())
	stderr, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = old; stderr.Close() }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		db, err := storage.OpenReadOnly("test.db")
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		if row, err := db.GetRun(1); err != nil || row == nil {
			t.Errorf("before %s: missing run %v", r.URL, err)
		}
		log, _ := os.ReadFile("log")
		if !strings.Contains(string(log), "Run 1 started") {
			t.Errorf("before %s: %s", r.URL, log)
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html>Test</html>")
	}))
	defer srv.Close()
	if err := run([]string{"--db", "test.db", "audit", srv.URL}); err != nil {
		t.Fatal(err)
	}
}

func TestPausedAuditReport(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("settings.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/more">More</a></html>`)
	}))
	defer server.Close()
	global := map[string]string{"db": "test.db", "config": "settings.json"}
	out, err := captureStdout(t, func() error {
		return cmdCrawlRun(map[string]string{"pause-after": "1", "delay": "0"}, []string{server.URL}, global, &auditOptions{out: "first"})
	})
	if err != nil || !strings.Contains(out, "site-lens --db test.db --config settings.json crawl resume --run 1") {
		t.Errorf("%s %v", out, err)
	}
	checkAuditReport(t, "first/stakeholder.html", out, true)
	out, err = captureStdout(t, func() error { return cmdCrawlResume(map[string]string{"run": "1"}, global) })
	if err != nil || !strings.Contains(out, "first/stakeholder.html") || !strings.HasPrefix(out, "Resuming run 1 for "+server.URL) {
		t.Errorf("%s %v", out, err)
	}
}

func checkAuditReport(t *testing.T, path, out string, paused bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(out, path) || strings.Contains(string(b), "Unfinished") != paused {
		t.Errorf("%s: %v, paused=%v\n%s", path, err, paused, out)
	}
}
func TestAuditSampleOrder(t *testing.T) {
	t.Chdir(t.TempDir())
	f, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old; f.Close() }()
	var mu sync.Mutex
	var pages []string
	maps := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nSitemap: http://%s/map.xml\n", r.Host)
		case "/map.xml":
			maps++
			fmt.Fprint(w, "<urlset>")
			for i := range 1100 {
				fmt.Fprintf(w, "<url><loc>http://%s/archive/%d</loc></url>", r.Host, i)
			}
			fmt.Fprint(w, "</urlset>")
		case "/llms.txt":
			http.NotFound(w, r)
		default:
			pages = append(pages, r.URL.Path)
			fmt.Fprint(w, `<html><a href="/archive/9">a</a><a href="/archive/8">b</a><a href="/archive/7">c</a><a href="/shop">d</a><a href="/help">e</a></html>`)
		}
	}))
	defer server.Close()
	for _, extra := range [][]string{nil, {"--no-sitemaps"}} {
		mu.Lock()
		pages = nil
		mu.Unlock()
		out, err := captureStdout(t, func() error {
			return run(append([]string{"--db", "sample.db", "audit", server.URL, "--max-urls", "5", "--delay", "0"}, extra...))
		})
		log, _ := os.ReadFile("log")
		if extra == nil && !strings.Contains(string(log), "Read the first 1000 sitemap entries. That is enough") {
			t.Error(string(log))
		}
		mu.Lock()
		if err != nil || fmt.Sprint(pages) != "[/ /archive/9 /archive/8 /shop /help]" || maps != 1 || extra == nil && !strings.Contains(out, "998 waiting") {
			t.Errorf("%v %v %v %s", err, pages, maps, out)
		}
		mu.Unlock()
	}
}

func TestAuditAdviceAndMarkup(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("settings.json", []byte(`{"crawl":{"max_requests":8,"max_requests_per_origin":5}}`), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nSitemap: https://elsewhere.test/map.xml\n")
			return
		}
		if r.URL.Path == "/llms.txt" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><div itemscope itemtype="https://schema.org/Article"></div>`)
		for i := range 10 {
			fmt.Fprintf(w, "<a href='/p%d'>Next</a>", i)
		}
	}))
	defer srv.Close()
	out, err := captureStdout(t, func() error {
		return run([]string{"--db", "test.db", "--config", "settings.json", "audit", srv.URL, "--out", "report", "--max-urls", "1"})
	})
	if err != nil || strings.Contains(out, "Try --max") || !strings.Contains(out, "another host") || !strings.Contains(out, "https://elsewhere.test/map.xml") {
		t.Error(err, out)
	}
	capped, err := captureStdout(t, func() error {
		return run([]string{"--db", "test.db", "--config", "settings.json", "audit", srv.URL, "--no-sitemaps", "--max-urls", "1"})
	})
	if err != nil || strings.Contains(capped, "Try --max") || !strings.Contains(capped, "max_requests_per_origin 5") || !strings.Contains(capped, "max_requests 8") || !strings.Contains(capped, "No score for the whole site") {
		t.Error(err, capped)
	}
	data, _ := os.ReadFile("report/report.json")
	if strings.Contains(string(data), `"code": "structured_data_missing"`) {
		t.Error("missed Schema.org")
	}
}

func TestWarnExistingDB(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("File permissions differ on Windows")
	}
	t.Chdir(t.TempDir())
	db, _, err := openDB(map[string]string{"db": "old.db"})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = os.Chmod("old.db", 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = old; f.Close() }()
	_, _ = captureStdout(t, func() error { return run([]string{"--db", "old.db", "crawl", "status", "--run", "1"}) })
	log, _ := os.ReadFile("log")
	st, _ := os.Stat("old.db")
	if strings.Count(string(log), "chmod 600") != 1 || st.Mode().Perm() != 0644 {
		t.Error(string(log), st)
	}
}

func TestFirstCommands(t *testing.T) {
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	_, body, _ := strings.Cut(string(data), "## 10-Second Quick Start")
	if !strings.Contains(body, "site-lens audit example.org") || !strings.HasPrefix(strings.Split(body, "```sh\n")[1], "site-lens demo\n") {
		t.Error("quick start")
	}
	out, err := captureStdout(t, func() error { return run([]string{"demo", "--out", "demo"}) })
	if err != nil || !strings.Contains(out, "private/stakeholder.html") {
		t.Error(err, out)
	}
	const agent = "OwnerReview/1.0 (test)"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != agent {
			t.Errorf("%s sent %q", r.URL, r.UserAgent())
		}
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nSitemap: http://%s/map.xml\n", r.Host)
		case "/map.xml":
			fmt.Fprint(w, "<urlset></urlset>")
		case "/":
			fmt.Fprint(w, "<html>Test</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, args := range [][]string{{"audit", srv.URL}, {"crawl", "run", srv.URL, "--discover-sitemaps"}} {
		if err := run(append(args, "--db", "run.db", "--user-agent", agent)); err != nil {
			t.Error(err)
		}
	}
}

func TestEmailAddresses(t *testing.T) {
	t.Chdir(t.TempDir())
	hits := 0
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><a href="/cdn-cgi/l/email-protection#123">Email</a><a href="https://site.test/cdn-cgi/l/email-protection/more">Contact</a><a href="mailto:a@site.test">Mail</a><a href="/cdn-cgi/other">Other</a></html>`)
		case "/cdn-cgi/other":
			hits++
			fmt.Fprint(w, "<html>Other</html>")
		case "/robots.txt", "/llms.txt":
			http.NotFound(w, r)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://site.test/", "--out", "review", "--delay", "0")
	b, _ := os.ReadFile("review/report.json")
	if hits != 1 || !strings.Contains(string(b), `"email_links": 3`) || !strings.Contains(string(b), `"failed_attempts": 0`) {
		t.Error("wrong mail or failure count", hits)
	}
}

// Somebody may move, delete or change the unfinished report before resuming.
// The finished one always appears, and never replaces what is not ours.
func TestResumeWithoutUnfinishedReport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/more">More</a></html>`)
	}))
	defer server.Close()
	for name, change := range map[string]func() error{
		"shared": func() error { return os.WriteFile("first/summary.json", []byte("{}"), 0600) },
		"edited": func() error { return os.WriteFile("first/summary.md", []byte("mine"), 0600) },
		"unrecorded": func() error {
			db, err := storage.Open("test.db")
			if err != nil {
				return err
			}
			defer db.Close()
			_, err = db.Conn().Exec("DELETE FROM report_packages")
			return err
		},
		"deleted": func() error { return os.RemoveAll("first") },
		"changed": func() error { return os.WriteFile("first/manifest.json", []byte("mine"), 0600) },
		"emptied": func() error { return errors.Join(os.RemoveAll("first"), os.Mkdir("first", 0700)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			global := map[string]string{"db": "test.db"}
			if _, err := captureStdout(t, func() error {
				return cmdCrawlRun(map[string]string{"pause-after": "1", "delay": "0"}, []string{server.URL}, global, &auditOptions{out: "first"})
			}); err != nil {
				t.Fatal(err)
			}
			if err := change(); err != nil {
				t.Fatal(err)
			}
			out, err := captureStdout(t, func() error { return cmdCrawlResume(map[string]string{"run": "1"}, global) })
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			path := lines[len(lines)-1]
			checkAuditReport(t, path, out, false)
			if name == "deleted" != strings.HasPrefix(path, "first/") {
				t.Error(path)
			}
			if b, _ := os.ReadFile("first/manifest.json"); name == "changed" && string(b) != "mine" {
				t.Errorf("replaced a changed file: %s", b)
			}
		})
	}
}
func TestWriteRecovery(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprint(resume), func(t *testing.T) {
			t.Chdir(t.TempDir())
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a></html>`)
				case "/a", "/b":
					fmt.Fprint(w, `<html><a href="/">Home</a></html>`)
				default:
					http.NotFound(w, r)
				}
			})
			args := []string{"crawl", "run", "https://site.test/", "--delay", "0"}
			if resume {
				ordinaryCLI(t, append(args, "--pause-after", "1")...)
				args = []string{"crawl", "resume", "--run", "1"}
			}
			db, err := storage.Open("run.db")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON saved_pages WHEN NEW.normalized_url LIKE '%/b' BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
				t.Fatal(err)
			}
			if err = run(append([]string{"--db", "run.db"}, args...)); err == nil {
				t.Fatal("write succeeded")
			}
			db.Conn().Exec("DROP TRIGGER refuse")
			row, _ := db.GetRun(1)
			if pages, _ := db.ListPages(1); row.State != "failed" || len(pages) != 2 {
				t.Fatal(row.State, len(pages))
			}
			for _, no := range [][]string{nil, {"--read-again=false"}, {"--read-again", "false"}} {
				interruptRun(t)
				if err := run(append([]string{"--db", "run.db", "crawl", "resume", "--run", "1"}, no...)); err == nil || !strings.Contains(err.Error(), "add --read-again") {
					t.Error("nobody agreed to read pages again", no, err)
				}
			}
			if pages, _ := db.ListPages(1); len(pages) != 2 {
				t.Error("saved pages are missing", len(pages))
			}
			ordinaryCLI(t, "crawl", "resume", "--run", "1", "--read-again")
			row, _ = db.GetRun(1)
			a, _ := db.ListAttempts(1)
			l, _ := db.ListLinks(1)
			if len(a) != 3 || len(l) != 4 || row.SavedPages != 3 || row.Attempted != 3 {
				t.Error(len(a), len(l), row)
			}
		})
	}
}
func TestPasteResume(t *testing.T) {
	for _, s := range []string{"audit", "--db", "crawl", "--config", "file.db"} {
		command := strings.Fields(resumeCommand(1, map[string]string{"db": s, "config": s}, nil))
		g, args, err := extractGlobalFlags(command[1:])
		if err != nil || g["db"] != s || g["config"] != s || args[0] != "crawl" {
			t.Error(command, err)
		}
	}
	for _, key := range []string{"db", "config"} {
		if _, _, err := extractGlobalFlags([]string{"--" + key + "=one\ntwo", "audit"}); err == nil {
			t.Error(key)
		}
	}
}
func TestQueuedInterrupts(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	ch := make(chan os.Signal, 2)
	ch <- os.Interrupt
	ch <- os.Interrupt
	code := 0
	handleInterrupt(ctx, ch, make(chan struct{}), cancel, func(n int) { code = n })
	if code != 130 {
		t.Error(code)
	}
}
func TestPartialSearchScore(t *testing.T) {
	t.Chdir(t.TempDir())
	hide := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><title>A useful title for the main page</title><a href="/two">B</a></html>`)
		case "/two":
			if hide {
				w.Header().Set("X-Robots-Tag", "noindex")
			}
			fmt.Fprint(w, `<html><title>B</title></html>`)
		default:
			http.NotFound(w, r)
		}
	})
	for _, dir := range []string{"before", "after"} {
		ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", dir)
		raw, err := os.ReadFile(dir + "/report.json")
		page, _ := os.ReadFile(dir + "/stakeholder.html")
		var d report.ReportData
		if err != nil || json.Unmarshal(raw, &d) != nil || d.Health.Overall == nil {
			t.Fatal(err, d.Health)
		}
		// Each reason under a score also has a row with its pages.
		for part, causes := range d.Health.Causes {
			for _, cause := range causes {
				if !strings.Contains(string(page), "<strong>"+cause+"</strong>") {
					t.Error(dir, part, cause)
				}
			}
		}
		hide = true
	}
	// A page that left search is no better page.
	ordinaryCLI(t, "report", "generate", "--run", "2", "--compare", "1", "--out", "both")
	raw, _ := os.ReadFile("both/report.json")
	var d report.ReportData
	if err := json.Unmarshal(raw, &d); err != nil || d.Diff == nil || d.Diff.SEOScoreDelta != nil || d.Diff.OverallScoreDelta != nil || d.Diff.AIGEOScoreDelta != nil {
		t.Error(err, d.Diff)
	}
}

// The terminal and the report for a manager name the same first request.
func TestTerminalAgreesWithReport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Robots-Tag", "noindex")
		fmt.Fprint(w, `<html><head><title>Hidden page</title></head><h1>Hidden</h1><p>Text</p></html>`)
	}))
	defer server.Close()
	t.Chdir(t.TempDir())
	out := ordinaryCLI(t, "audit", server.URL, "--delay", "0", "--out", "rep")
	page, err := os.ReadFile("rep/stakeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	first := strings.Split(strings.Split(out, "\n")[1], " — ")[0]
	if !strings.Contains(first, "hides this page from search") || !strings.Contains(strings.SplitAfter(string(page), "First request for the website team")[1][:200], first) {
		t.Errorf("%s\n%s", first, out)
	}
}
