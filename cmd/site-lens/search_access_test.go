package main

import (
	"encoding/json"
	"fmt"
	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestSearchAccess(t *testing.T) {
	t.Chdir(t.TempDir())
	hits := 0
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			hits++
			fmt.Fprint(w, "User-agent: Googlebot\nUser-agent: Bingbot\nDisallow: /\nUser-agent: GPTBot\nUser-agent: OAI-SearchBot\nDisallow: /p\n")
		case "/":
			fmt.Fprint(w, "<html>")
			for i := range 12 {
				fmt.Fprintf(w, "<a href='/p%d'>link</a>", i)
			}
		case "/llms.txt":
			http.NotFound(w, r)
		case "/p11":
			// A second address for /p0 must not increase the blocked count.
			fmt.Fprint(w, "<html>Page /p0"+strings.Repeat(" and more words", 10)+"</html>")
		default:
			fmt.Fprintf(w, "<html>Page %s%s</html>", r.URL.Path, strings.Repeat(" and more words", 10))
		}
	})
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	html, _ := os.ReadFile("rep/stakeholder.html")
	raw, _ := os.ReadFile("rep/report.json")
	var d report.ReportData
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if hits != 1 || strings.Count(string(html), "blocked on 11 of 12 pages") < 2 {
		t.Error(hits, "wrong path counts")
	}
	found := false
	for _, g := range d.IssueGroups {
		if g.Code == "search_crawler_blocked" && g.Severity == "error" && strings.Contains(g.Examples[0].Details, "12 of 12") {
			found = true
		}
		if g.Code == "ai_training_crawler_blocked" {
			t.Error("training choice")
		}
	}
	if !found || d.Health.SEO == nil || *d.Health.SEO >= 100 {
		t.Error("missing search penalty")
	}
}
func TestSearchDates(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><a href="/h">H</a><a href="/m">M</a><a href="/old">old</a></html>`)
		case "/h":
			w.Header().Set("X-Robots-Tag", "unavailable_after: June 25, 2099 15:00:00 PST, noindex")
			fmt.Fprint(w, "<html>Page</html>")
		case "/m":
			fmt.Fprint(w, `<html><meta name=robots content="unavailable_after: June 25, 2099 15:00:00 PST, noindex">`)
		case "/old":
			fmt.Fprint(w, `<html><meta name=robots content="unavailable_after: June 25, 1990 15:00:00 PST">`)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	raw, _ := os.ReadFile("rep/report.json")
	var d report.ReportData
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if d.Coverage.NoindexPages != 3 {
		t.Error(d.Coverage.NoindexPages)
	}
	for _, g := range d.IssueGroups {
		if g.Code == "canonical_missing" && g.Count != 1 {
			t.Error(g.Count)
		}
	}
}

func savedAccess(t *testing.T) report.RunSnapshot {
	t.Helper()
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := adapter.LoadRunSnapshot(db, 1, false)
	if err != nil || s.SiteAIReadiness == nil {
		t.Fatal("missing site check", err)
	}
	return s
}

func TestSearchNoPages(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, "User-agent: *\nDisallow: /\n")
	})
	_, err := captureStdout(t, func() error {
		return run([]string{"--db", "run.db", "crawl", "run", "https://site.test/start", "--delay", "0"})
	})
	if err == nil || !strings.Contains(err.Error(), "saved no page") {
		t.Fatal(err)
	}
	t.Log(err)
	s := savedAccess(t)
	found := 0
	for _, item := range s.Issues {
		if item.Code == "ai_training_crawler_blocked" {
			t.Error("legacy training finding")
		}
		if item.Code == "search_crawler_blocked" {
			found++
			t.Log(item.Severity, item.Code, item.Details)
			if item.Severity != "error" || !strings.Contains(item.Details, "/start") {
				t.Error(item)
			}
		}
	}
	if found != 1 {
		t.Error("web search findings", found)
	}
}

func TestSearchRedirectAndQuery(t *testing.T) {
	for _, tc := range []struct {
		name, dest string
		resume     bool
	}{
		{"redirect", "/guide", false}, {"redirect after resume", "/guide", true},
		{"private query", "/guide?token=private-answer", false}, {"lost query", "/guide?token=private-answer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/robots.txt":
					fmt.Fprintf(w, "User-agent: Googlebot\nUser-agent: OAI-SearchBot\nDisallow: %s$\n", tc.dest)
				case "/start":
					http.Redirect(w, r, tc.dest, 302)
				case "/guide":
					if r.URL.RequestURI() != tc.dest {
						t.Error("wrong request target")
					}
					fmt.Fprint(w, `<html><a href="/other">Next</a></html>`)
				case "/other":
					fmt.Fprint(w, "<html>Other</html>")
				default:
					http.NotFound(w, r)
				}
			})
			args := []string{"crawl", "run", "https://site.test/start", "--delay", "0"}
			if tc.resume {
				args = append(args, "--pause-after", "1")
			}
			ordinaryCLI(t, args...)
			if tc.resume {
				ordinaryCLI(t, "crawl", "resume", "--run", "1")
			}
			s := savedAccess(t)
			raw, err := os.ReadFile("run.db")
			if err != nil || strings.Contains(string(raw), "private-answer") {
				t.Fatal("could not verify query privacy", err)
			}
			lost := tc.resume && strings.Contains(tc.dest, "?")
			checked := 0
			for _, p := range s.SiteAIReadiness.Crawlers {
				if p.UserAgent != "Googlebot" && p.UserAgent != "OAI-SearchBot" {
					continue
				}
				checked++
				if p.Pages != 2 || !strings.HasPrefix(p.Target, "/guide") || p.Unknown != lost || p.Allowed {
					t.Error(p)
				}
				if lost {
					if p.UnknownPages != 1 || p.Blocked() || p.AccessSummary() != "unknown" {
						t.Error(p)
					}
				} else if p.BlockedPages != 1 || !p.StartBlocked {
					t.Error(p)
				}
			}
			found := false
			for _, i := range s.Issues {
				if i.Code == "search_crawler_blocked" {
					t.Log(i.Severity, i.Code, i.Details)
					found = true
					if i.Severity != "error" {
						t.Error("starting page should raise an error")
					}
				}
			}
			if checked != 2 || found == lost {
				t.Error("crawler or finding mismatch", checked, found)
			}
		})
	}
}

func TestDeniedRedirectWithoutPage(t *testing.T) {
	for destination, target := range map[string]string{"/shop": "/shop", "/shop?token=open-value": "/shop?[redacted]"} {
		t.Run(target, func(t *testing.T) { deniedRedirect(t, destination, target) })
	}
}

func deniedRedirect(t *testing.T, destination, target string) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /shop\n")
		case "/start":
			http.Redirect(w, r, destination, 302)
		case "/shop":
			t.Error("requested a denied address")
		default:
			http.NotFound(w, r)
		}
	})
	if err := run([]string{"--db", "run.db", "crawl", "run", "https://site.test/start", "--delay", "0"}); err == nil {
		t.Fatal("expected no saved page")
	}
	s := savedAccess(t)
	for _, p := range s.SiteAIReadiness.Crawlers {
		if !p.StartBlocked || p.Unknown || !strings.HasPrefix(p.Target, target) || strings.Contains(p.Target, "open-value") || p.Pages != 0 {
			t.Error(p)
		}
	}
}

// A canonical address is stored without its private values. Such a stored
// form must never be requested, and must not keep the real link from being read.
func TestPrivateCanonicalIsNotRequested(t *testing.T) {
	t.Chdir(t.TempDir())
	var asked []string
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><head><link rel="canonical" href="/plan?token=open-value"></head><body><a href="/plan?token=open-value">Plan</a>`)
		case "/plan":
			asked = append(asked, r.URL.Query().Get("token"))
			if r.URL.Query().Get("token") != "open-value" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, "<html>Plan</html>")
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	raw, _ := os.ReadFile("rep/report.json")
	if fmt.Sprint(asked) != "[open-value]" || strings.Contains(string(raw), "canonical_target_broken") {
		t.Fatal(asked)
	}
}

// Regional pages share their text but are separate pages. Their access counts must agree with the report.
func TestSearchAccessKeepsSeparatePages(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		text := strings.Repeat("the same words ", 10)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: Googlebot\nDisallow: /us\n")
		case "/":
			fmt.Fprint(w, "<html><title>Home</title><a href='/uk'>UK</a><a href='/us'>US</a></html>")
		case "/uk", "/us":
			fmt.Fprintf(w, "<html><title>Shop %s</title><body>%s</body></html>", r.URL.Path, text)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	html, _ := os.ReadFile("rep/stakeholder.html")
	if !strings.Contains(string(html), "We reviewed 3 pages.") || !strings.Contains(string(html), "blocked on 1 of 3 pages") {
		t.Error("a blocked regional page is missing")
	}
}

func TestForwardingDestinations(t *testing.T) {
	audit := func(pages map[string]string) string {
		t.Chdir(t.TempDir())
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			body, ok := pages[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, body)
		})
		ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
		html, _ := os.ReadFile("rep/summary.md")
		return string(html)
	}
	refresh := `<html><meta http-equiv="refresh" content="0;url=%s">`
	// The only destination is closed to everyone.
	got := audit(map[string]string{"/": fmt.Sprintf(refresh, "/b"), "/robots.txt": "User-agent: *\nDisallow: /b\n"})
	if strings.Contains(got, "allowed") && !strings.Contains(got, "blocked") {
		t.Error(got)
	}
	// The preferred address sends visitors back, so nobody should link to it.
	got = audit(map[string]string{"/": `<html><a href="/a">A</a>`, "/a": `<html><link rel="canonical" href="/b">Page`, "/b": fmt.Sprintf(refresh, "/a")})
	if strings.Contains(got, "internal_link_to_noncanonical_url") || !strings.Contains(got, "canonical_target_re") {
		t.Error(got)
	}
}

func TestCrawlListWithoutAProject(t *testing.T) {
	t.Chdir(t.TempDir())
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if got := ordinaryCLI(t, "crawl", "list"); !strings.Contains(got, "No runs found.\nStart one with: site-lens audit <url>") {
		t.Error(got)
	}
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `<html><p>Text`) })
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	if got := ordinaryCLI(t, "crawl", "list"); !strings.Contains(got, "Site: site.test") || !strings.Contains(got, "completed") {
		t.Error(got)
	}
}
