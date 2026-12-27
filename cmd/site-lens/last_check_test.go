package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// The hops before the settled address belong to the start too.
func TestBlockedHopOnTheWayToTheSettledSite(t *testing.T) {
	for _, tc := range []struct{ seed, home, spelled string }{
		{"http://harbour.example/", "https://harbour.example", ""}, {"https://harbour.example/", "https://www.harbour.example", ""},
		{"https://harbour.example/", "https://www.harbour.example", "https://WWW.Harbour.example:443"}} {
		for _, closed := range []bool{false, true} {
			t.Chdir(t.TempDir())
			interruptRun(t)
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/robots.txt" && closed:
					fmt.Fprint(w, "User-agent: *\nAllow: /\n\nUser-agent: Googlebot\nDisallow: /gate\n")
				case r.URL.Path == "/robots.txt":
					fmt.Fprint(w, "User-agent: *\nAllow: /\n")
				case !strings.HasPrefix(strings.ToLower(r.URL.Scheme+"://"+r.URL.Host), tc.home):
					http.Redirect(w, r, cmp.Or(tc.spelled, tc.home)+"/gate?token=private-value", 301)
				case r.URL.Path == "/gate":
					http.Redirect(w, r, tc.spelled+"/home", 302)
				case r.URL.Path == "/home":
					html(w, 200, "<h1>Home</h1>")
				default:
					http.NotFound(w, r)
				}
			})
			if out, err := command(t, "audit", tc.seed, "--no-sitemaps", "--delay", "0", "--out", "review"); err != nil {
				t.Fatal(out, err)
			}
			data, err := os.ReadFile("review/report.json")
			if err != nil || strings.Contains(string(data), "search_crawler_blocked") != closed || strings.Contains(string(data), "private-value") {
				t.Error(tc.seed, closed, err)
			}
		}
	}
}

// Fixing one picture says nothing about the next one on the page.
func TestOwnerReportDoesNotResolveAnOpenProblem(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	page := `<img src="/a.png">`
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, page)
	})
	for range 2 {
		interruptRun(t)
		if out, err := command(t, "crawl", "run", "https://harbour.example/", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
		page = `<img src="/a.png" alt="Boats at low tide"><img src="/b.png">`
	}
	if out, err := command(t, "report", "generate", "--run", "2", "--compare", "1", "--out", "review"); err != nil {
		t.Fatal(out, err)
	}
	data, err := os.ReadFile("review/stakeholder.html")
	if err != nil || !strings.Contains(string(data), "What changed") || strings.Contains(string(data), "Resolved since the last review") {
		t.Error(err)
	}
}

// A new link that leaves HTTPS must stop a release, whatever else is broken.
func TestCheckFindsANewDowngrade(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	down := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			html(w, 200, `<a href="/shop">Shop</a>`)
		case r.URL.Path == "/shop" && down:
			http.Redirect(w, r, "http://harbour.example/shop", 302)
		case r.URL.Path == "/shop":
			html(w, 200, "<h1>Shop</h1>")
		default:
			http.NotFound(w, r)
		}
	})
	for range 2 {
		interruptRun(t)
		if out, err := command(t, "crawl", "run", "https://harbour.example/", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
		down = true
	}
	out, err := command(t, "query", "--run", "2", "--issue", "broken_internal_link")
	if err != nil || !strings.Contains(out, "1 total matched") {
		t.Error(out, err)
	}
	out, err = command(t, "compare", "--base", "1", "--target", "2", "--format", "json")
	if err != nil || !strings.Contains(out, `"broken_internal_link"`) {
		t.Error(out, err)
	}
}

// A person can save a note while the new report is on its way.
func TestEditDuringTheReportIsKept(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { html(w, 200, "") })
	if out, err := command(t, "crawl", "run", "https://harbour.example/", "--delay", "0", "--max-urls", "1"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := command(t, "report", "generate", "--run", "1", "--out", "review"); err != nil {
		t.Fatal(out, err)
	}
	raw, err := os.ReadFile("review/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m report.PackageManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	// The first look at the folder is over when the note arrives.
	if err := os.WriteFile("review/summary.md", []byte("my note"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := report.ReportData{RunKey: m.RunKey, Run: report.RunSummary{ID: m.RunID}}
	_, err = writePackage("run.db", data, "review", false)
	if note, _ := os.ReadFile("review/summary.md"); err == nil || string(note) != "my note" {
		t.Error(string(note), err)
	}
	if files, err := os.ReadDir("review"); err != nil || len(files) != 5 {
		t.Error(files, err)
	}
	if out, err := command(t, "report", "--read-only", "export-links", "--run", "1", "--out", "links.jsonl"); err != nil {
		t.Error(out, err)
	}
}

func TestImportedNumbersFit(t *testing.T) {
	parse := func(metrics string) error {
		_, err := analytics.ParseSnapshotJSON([]byte(`{"source":"ga4","period_start":"2026-08-01","period_end":"2026-08-31","metrics":`+metrics+`}`), "")
		return err
	}
	for metrics, fits := range map[string]bool{
		`{"sessions":0,"ai_referral_sessions":8}`: false, `{"sessions":0,"organic_sessions":0}`: true, `{"ai_referral_sessions":8}`: true,
		`{},"top_pages":[{"url":"https://a.test/","sessions":1,"ai_referral_sessions":20}],"x":{}`: false,
		`{},"top_pages":[{"url":"https://a.test/","ai_referral_sessions":20}],"x":{}`:              true,
		`{"key_events":2,"organic_key_events":10}`:                                                 false, `{"key_events":12,"organic_key_events":10}`: true,
	} {
		if err := parse(metrics); (err == nil) != fits {
			t.Error(metrics, err)
		}
	}
}

// A redirect or a document leaves no page. Its record must survive a crash too.
func TestResumeKeepsAnswersWithoutAPage(t *testing.T) {
	for limit, refused := range map[string]bool{"4": true, "40": false} {
		t.Chdir(t.TempDir())
		interruptRun(t)
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				html(w, 200, `<a href="/list.pdf">1</a><a href="/two">2</a>`)
			case "/list.pdf":
				w.Header().Set("Content-Type", "application/pdf")
				fmt.Fprint(w, "%PDF-1.7")
			case "/two":
				html(w, 200, "<h1>Two</h1>")
			default:
				http.NotFound(w, r)
			}
		})
		db, err := storage.Open("run.db")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/two' BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("c.json", []byte(`{"crawl":{"max_requests":`+limit+`,"delay":0}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := command(t, "--config", "c.json", "crawl", "run", "https://harbour.example/"); err == nil {
			t.Fatal("the write succeeded", out)
		}
		if _, err := db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
			t.Fatal(err)
		}
		db.Close()
		interruptRun(t)
		out, err := command(t, "--config", "c.json", "crawl", "resume", "--run", "1", "--read-again")
		if (err != nil) != refused || strings.Contains(out, "Speed:          -") {
			t.Error(limit, out, err)
		}
		if out, err := command(t, "query", "--run", "1", "--status", "all"); err != nil || !strings.Contains(out, "/list.pdf") {
			t.Error(limit, out, err)
		}
	}
}

// Numbers imported before the first crawl belong to the address that opens.
func TestFirstCrawlKeepsImportedNumbers(t *testing.T) {
	start := []string{"crawl", "run", "https://harbour.example/", "--delay", "0"}
	for name, crawls := range map[string][][]string{"once": {start}, "after a failure": {start, start}} {
		t.Chdir(t.TempDir())
		failures := len(crawls) - 1
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case failures > 0:
				w.WriteHeader(500)
			case r.URL.Host == "harbour.example":
				http.Redirect(w, r, "https://www.harbour.example/", 301)
			default:
				html(w, 200, "<h1>Boats</h1>")
			}
		})
		if err := os.WriteFile("july.json", []byte(`{"source":"gsc","period_start":"2026-07-01","period_end":"2026-07-31","metrics":{"clicks":42,"impressions":500}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{
			{"project", "init", "--slug", "harbour-example", "--url", "https://pier.example"},
			{"project", "init", "--slug", "tides", "--url", "https://harbour.example"},
			{"analytics", "import", "--site", "harbour.example", "--file", "july.json"},
		} {
			if out, err := command(t, args...); err != nil {
				t.Fatal(args, out, err)
			}
		}
		for _, args := range crawls {
			interruptRun(t)
			if out, err := command(t, args...); (err == nil) != (failures == 0) {
				t.Fatal(name, args, out, err)
			}
			failures = 0
		}
		db, err := storage.Open("run.db")
		if err != nil {
			t.Fatal(err)
		}
		run, err := db.GetRun(int64(len(crawls)))
		if err != nil {
			t.Fatal(err)
		}
		site, err := db.GetSite(run.SiteID)
		if err != nil || site.BaseDomain != "www.harbour.example" {
			t.Fatal(name, site, err)
		}
		if sites, err := db.ListSites(site.ProjectID); err != nil || len(sites) != 1 {
			t.Error(name, len(sites), err)
		}
		db.Close()
		for _, address := range []string{"harbour.example", "www.harbour.example"} {
			if out, err := command(t, "analytics", "summary", "--site", address); err != nil || !strings.Contains(out, "42 clicks") {
				t.Error(name, address, out, err)
			}
		}
	}
}

// Two addresses that both answer are two sites, in whatever order they are read.
func TestCrawledSiteKeepsItsName(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { html(w, 200, "<h1>Boats</h1>") })
	if out, err := command(t, "project", "init", "--slug", "tides", "--url", "https://harbour.example"); err != nil {
		t.Fatal(out, err)
	}
	for _, address := range []string{"https://www.harbour.example/", "https://harbour.example/"} {
		interruptRun(t)
		if out, err := command(t, "crawl", "run", address, "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
	}
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if sites, err := db.ListSites(1); err != nil || len(sites) != 2 {
		t.Error(len(sites), err)
	}
}

// A project with the right name can belong to another site.
func TestFirstAuditLeavesOtherProjectsAlone(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { html(w, 200, "<h1>Boats</h1>") })
	for _, args := range [][]string{
		{"project", "init", "--slug", "harbour-example", "--url", "https://pier.example"},
		{"crawl", "run", "https://harbour.example/", "--delay", "0"},
		{"crawl", "run", "https://harbour.example/", "--delay", "0"},
	} {
		interruptRun(t)
		if out, err := command(t, args...); err != nil {
			t.Fatal(args, out, err)
		}
	}
	if out, err := command(t, "crawl", "list", "--project", "harbour-example-2"); err != nil || strings.Count(out, "completed") != 2 {
		t.Error(out, err)
	}
	if out, err := command(t, "crawl", "list", "--project", "harbour-example"); err != nil || strings.Contains(out, "completed") {
		t.Error(out, err)
	}
}

// The folder of a scheduled crawl exists before its report does.
func TestReportKeepsFilesItDidNotWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/summary.md", []byte("my note"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := writePackage("", report.ReportData{RunKey: "x"}, dir, false)
	if note, _ := os.ReadFile(dir + "/summary.md"); err == nil || string(note) != "my note" {
		t.Error(string(note), err)
	}
	dir = t.TempDir()
	confirm := confirmFolder(dir, report.ReportData{RunKey: "x"})
	if err := confirm(); err != nil {
		t.Error("an empty folder", err)
	}
	if err := os.WriteFile(dir+"/manifest.json", []byte(`{"review":"pending"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if confirm() == nil {
		t.Error("a manifest that came later")
	}
}

// A closed address needs no request, but robots.txt does.
func TestResumeKeepsClosedAddresses(t *testing.T) {
	for _, first := range []string{"/closed", "/list.pdf", "/gone"} {
		kept := map[string]int{}
		for limit := 3; limit < 12; limit++ {
			t.Chdir(t.TempDir())
			interruptRun(t)
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/robots.txt":
					fmt.Fprint(w, "User-agent: *\nDisallow: /closed\n")
				case "/":
					html(w, 200, `<a href="`+first+`">1</a><a href="/closed">2</a><a href="/last">3</a>`)
				case "/list.pdf":
					w.Header().Set("Content-Type", "application/pdf")
				case "/last":
					html(w, 200, "<h1>Last</h1>")
				default:
					http.NotFound(w, r)
				}
			})
			db, err := storage.Open("run.db")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/last' BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("c.json", fmt.Appendf(nil, `{"crawl":{"max_requests":%d,"delay":0,"retries":0}}`, limit), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _ = command(t, "--config", "c.json", "crawl", "run", "https://harbour.example/")
			before, err := db.ListAttempts(1)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
				t.Fatal(err)
			}
			interruptRun(t)
			out, resumeErr := command(t, "--config", "c.json", "crawl", "resume", "--run", "1", "--read-again")
			after, err := db.ListAttempts(1)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range before {
				if !slices.ContainsFunc(after, func(b storage.URLAttempt) bool { return b.RawURL == a.RawURL && b.ErrorType == a.ErrorType }) {
					t.Error(first, limit, "lost", a.RawURL, a.ErrorType, resumeErr, out)
				}
			}
			kept[fmt.Sprint(resumeErr == nil)]++
			db.Close()
		}
		if kept["true"] == 0 {
			t.Error(first, kept)
		}
	}
}
