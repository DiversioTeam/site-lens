package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func command(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return captureStdout(t, func() error { return run(append([]string{"--db", "run.db"}, args...)) })
}

func html(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(code)
	fmt.Fprint(w, "<html><title>Tide tables for the harbour</title>"+body+"</html>")
}

// The first request for the starting page is an attempt like any other. It
// counts once, is saved and respects the configured retries.
func TestStartingPageIsAskedOnce(t *testing.T) {
	for _, tc := range []struct{ code, retries, want int }{
		{200, 3, 1}, {404, 3, 1}, {500, 0, 1}, {503, 0, 1}, {429, 0, 1}, {503, 3, 2}, {429, 3, 2}, {500, 2, 3},
	} {
		t.Run(fmt.Sprint(tc.code, " retries ", tc.retries), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				hits := 0
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/" {
						http.NotFound(w, r)
						return
					}
					hits++
					if tc.code == 429 || tc.code == 503 {
						w.Header().Set("Retry-After", "2")
					}
					html(w, tc.code, "")
				})
				if err := os.WriteFile("cfg.json", fmt.Appendf(nil, `{"crawl":{"retries":%d}}`, tc.retries), 0o600); err != nil {
					t.Fatal(err)
				}
				_, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--config", "cfg.json")
				if (err == nil) != (tc.code == 200) || hits != tc.want {
					t.Errorf("%d requests, want %d (%v)", hits, tc.want, err)
				}
				for _, status := range []string{fmt.Sprint(tc.code), fmt.Sprintf("%dxx", tc.code/100)} {
					if out, err := command(t, "query", "--run", "1", "--status", status); err != nil || !strings.Contains(out, "1 total matched") {
						t.Error(status, out, err)
					}
				}
			})
		})
	}
}

func TestLongWaitIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		var late []time.Duration
		start := time.Now()
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				html(w, 200, `<a href="/a">A</a><a href="/b">B</a>`)
			case "/a":
				w.Header().Set("Retry-After", "7200")
				w.WriteHeader(503)
			case "/b":
				late = append(late, time.Since(start))
				html(w, 200, "")
			default:
				http.NotFound(w, r)
			}
		})
		if out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0"); err != nil || !strings.Contains(out, "Resume after 2000-01-01 02:00:0") {
			t.Fatal(out, err)
		}
		time.Sleep(61 * time.Minute)
		interruptRun(t)
		if _, err := command(t, "crawl", "resume", "--run", "1"); len(late) != 0 {
			t.Fatal("asked before the time that the server named", late, err)
		}
		time.Sleep(time.Hour)
		interruptRun(t)
		if out, err := command(t, "crawl", "resume", "--run", "1"); err != nil || len(late) != 1 {
			t.Fatal(out, late, err)
		}
	})
}

func TestOneSiteForBothNames(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/":
			http.NotFound(w, r)
		case r.URL.Host == "harbour.example":
			http.Redirect(w, r, "https://www.harbour.example/", 301)
		default:
			html(w, 200, "")
		}
	})
	for _, address := range []string{"harbour.example", "https://www.harbour.example", "harbour.example"} {
		if out, err := command(t, "audit", address, "--no-sitemaps", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
		interruptRun(t)
	}
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	projects, err := db.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatal(projects, err)
	}
	sites, err := db.ListSites(projects[0].ID)
	if err != nil || len(sites) != 1 || sites[0].BaseDomain != "www.harbour.example" {
		t.Fatal(sites, err)
	}
	for _, name := range []string{"harbour.example", "WWW.harbour.example"} {
		if site, err := lookupSiteByRef(db, name); err != nil || site.ID != sites[0].ID {
			t.Error(name, site, err)
		}
	}
	if _, err := lookupSiteByRef(db, "other.example"); err == nil {
		t.Error("unknown site found")
	}
}

func TestEveryCommandCountsFailuresAlike(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /closed")
		case "/":
			html(w, 200, `<a href="/away">A</a><a href="/closed">B</a><a href="/gone">C</a>`)
		case "/away":
			http.Redirect(w, r, "https://elsewhere.example/", 302)
		default:
			http.NotFound(w, r)
		}
	})
	out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0")
	if err != nil || !strings.Contains(out, "1 read, 1 page saved, 1 failed, 0 waiting. 1 on another site. 1 not allowed") {
		t.Fatal(out, err)
	}
	if out, err = command(t, "crawl", "status", "--run", "1"); err != nil || !strings.Contains(out, "Failed: 1\n") || !strings.Contains(out, "1 failed, 1 not allowed, 1 on another site") {
		t.Error(out, err)
	}
	if out, err = command(t, "crawl", "list"); err != nil || !slices.ContainsFunc(strings.Split(out, "\n"), func(l string) bool {
		f := strings.Fields(l)
		return len(f) > 4 && f[0] == "1" && f[4] == "1"
	}) {
		t.Error(out, err)
	}
}

func TestOwnLimitIsNoFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/long">A</a>`)
		case "/long":
			html(w, 200, strings.Repeat("tide ", 2000))
		default:
			http.NotFound(w, r)
		}
	})
	if err := os.WriteFile("cfg.json", []byte(`{"crawl":{"max_bytes":5000}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--config", "cfg.json")
	if err != nil || !strings.Contains(out, " 0 failed,") || !strings.Contains(out, "1 cut short by the limits of this crawl.") {
		t.Fatal(out, err)
	}
}

func TestSearchAccessAtTheEndOfTheChain(t *testing.T) {
	for _, circle := range []bool{false, true} {
		t.Chdir(t.TempDir())
		interruptRun(t)
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/robots.txt":
				fmt.Fprint(w, "User-agent: Googlebot\nDisallow: /harbour")
			case "/":
				html(w, 200, `<meta http-equiv="refresh" content="0;url=/bridge">`)
			case "/bridge":
				http.Redirect(w, r, map[bool]string{false: "/harbour", true: "/"}[circle], 302)
			case "/harbour":
				html(w, 200, "<h1>Tides</h1>")
			default:
				http.NotFound(w, r)
			}
		})
		out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--out", "review")
		if err != nil {
			t.Fatal(out, err)
		}
		text, err := os.ReadFile("review/summary.md")
		if err != nil || strings.Contains(string(text), "`search_crawler_blocked`") == circle {
			t.Error(circle, string(text), err)
		}
	}
}

func TestStartingAddressAdvice(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	query := ""
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Host == "circle.example" && r.URL.Path == "/robots.txt":
			http.Redirect(w, r, "/robots.txt", 301)
		case r.URL.Path == "/robots.txt":
			http.NotFound(w, r)
		case r.URL.Path == "/llms.txt":
			http.NotFound(w, r)
		default:
			query = r.URL.RawQuery
			html(w, 200, "")
		}
	})
	if _, err := command(t, "audit", "https://circle.example/", "--no-sitemaps", "--delay", "0"); err == nil || !strings.Contains(err.Error(), "robots.txt forwards in circles") {
		t.Error(err)
	}
	interruptRun(t)
	if _, err := command(t, "audit", "http://192.168.7.7/", "--no-sitemaps", "--delay", "0"); err == nil || !strings.Contains(err.Error(), "private network") {
		t.Error(err)
	}
	interruptRun(t)
	if _, err := command(t, "audit", "https://harbour.example/p?view=two words&b=a+b%20c", "--no-sitemaps", "--delay", "0"); err != nil || query != "view=two%20words&b=a+b%20c" {
		t.Error(query, err)
	}
}

func TestDamagedDatabaseIsNamed(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := os.ReadFile("run.db")
	if err != nil || len(raw) < 6000 {
		t.Fatal(len(raw), err)
	}
	for text, body := range map[string][]byte{"damaged or incomplete": raw[:5000], "not a Site Lens database": []byte("tide tables")} {
		if err := os.WriteFile("run.db", body, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := command(t, "crawl", "list"); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("want %q, got %v", text, err)
		}
	}
}

func TestRunsOfOtherWriters(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, "")
	})
	for range 3 {
		interruptRun(t)
		if out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
	}
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`UPDATE saved_pages SET indexing_json=json_set(indexing_json,'$.of_a_newer_release',1) WHERE run_id=2`,
		`UPDATE runs SET state='queued' WHERE id=3`, // Killed while it read the sitemaps.
		`INSERT OR REPLACE INTO run_owners SELECT 3,host,2147483647 FROM run_owners WHERE run_id=1`,
	} {
		if _, err := db.Conn().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := command(t, "report", "generate", "--run", "1", "--format", "markdown"); err != nil || !strings.Contains(out, "leaves out runs of a newer version of Site Lens (1)") {
		t.Error(out, err)
	}
	// A new crawl compares itself with the latest run that can be read.
	interruptRun(t)
	if out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--out", "latest"); err != nil {
		t.Error(out, err)
	}
	if out, err := command(t, "report", "generate", "--run", "4", "--format", "json"); err != nil || !strings.Contains(out, "leaves out runs of a newer version of Site Lens (1)") || !strings.Contains(out, `"base_run_id": 1,`) {
		t.Error(out[:min(3000, len(out))], err)
	}
	if out, err := command(t, "report", "generate", "--run", "4", "--compare", "2", "--format", "json"); err == nil || !strings.Contains(err.Error(), "Update Site Lens") {
		t.Error(out, err)
	}
	if out, err := command(t, "report", "generate", "--run", "2", "--format", "markdown"); err == nil || !strings.Contains(err.Error(), "Update Site Lens") {
		t.Error(out, err)
	}
	if run, err := db.GetRun(3); err != nil || run.State != "stopped" {
		t.Error(run, err)
	}
}

// Whatever the first request brought is the answer. Asking again can lose it.
func TestStartIsAskedOnce(t *testing.T) {
	for name, c := range map[string]struct {
		address string
		answer  func(http.ResponseWriter)
		status  string
	}{
		"key":      {"https://site.test/?token=DEMO", func(w http.ResponseWriter) { fmt.Fprint(w, "<title>Once</title>") }, "200"},
		"later":    {"https://site.test/", func(w http.ResponseWriter) { w.Header().Set("Retry-After", "7200"); w.WriteHeader(503) }, "503"},
		"encoding": {"https://site.test/", func(w http.ResponseWriter) { w.Header().Set("Content-Encoding", "br"); fmt.Fprint(w, "x") }, "connection_error"},
		"redirect": {"https://site.test/", func(w http.ResponseWriter) { w.Header().Set("Location", "://bad"); w.WriteHeader(302) }, "302"},
		"large":    {"https://site.test/", func(w http.ResponseWriter) { fmt.Fprint(w, "<title>Large</title>", strings.Repeat("x", 11<<20)) }, "200"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			hits := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/html")
				if hits++; hits > 1 {
					w.WriteHeader(410)
					return
				}
				c.answer(w)
			})
			if err := os.WriteFile("c.json", []byte(`{"crawl":{"retries":0,"delay":0}}`), 0600); err != nil {
				t.Fatal(err)
			}
			_, _ = captureStdout(t, func() error {
				return run([]string{"--db", "run.db", "--config", "c.json", "crawl", "run", c.address})
			})
			out, err := captureStdout(t, func() error { return run([]string{"--db", "run.db", "query", "--run", "1", "--status", "all"}) })
			if err != nil || hits != 1 || !strings.Contains(out, c.status) || strings.Contains(out, "410") || strings.Contains(out, "DEMO") {
				t.Error(hits, out, err)
			}
		})
	}
}
