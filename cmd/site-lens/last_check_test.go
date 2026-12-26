package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// The hops before the settled address belong to the start too.
func TestBlockedHopOnTheWayToTheSettledSite(t *testing.T) {
	for _, tc := range []struct{ seed, home string }{{"http://harbour.example/", "https://harbour.example"}, {"https://harbour.example/", "https://www.harbour.example"}} {
		for _, closed := range []bool{false, true} {
			t.Chdir(t.TempDir())
			interruptRun(t)
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/robots.txt" && closed:
					fmt.Fprint(w, "User-agent: *\nAllow: /\n\nUser-agent: Googlebot\nDisallow: /gate\n")
				case r.URL.Path == "/robots.txt":
					fmt.Fprint(w, "User-agent: *\nAllow: /\n")
				case !strings.HasPrefix(r.URL.String(), tc.home):
					http.Redirect(w, r, tc.home+"/gate?token=private-value", 301)
				case r.URL.Path == "/gate":
					http.Redirect(w, r, "/home", 302)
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
		`{"key_events":2,"organic_key_events":10}`: false, `{"key_events":12,"organic_key_events":10}`: true,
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
		out, err := command(t, "--config", "c.json", "crawl", "resume", "--run", "1")
		if (err != nil) != refused || strings.Contains(out, "Speed:          -") {
			t.Error(limit, out, err)
		}
		if out, err := command(t, "query", "--run", "1", "--status", "all"); err != nil || !strings.Contains(out, "/list.pdf") {
			t.Error(limit, out, err)
		}
	}
}
