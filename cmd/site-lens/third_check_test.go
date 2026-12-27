package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A change is a repair only if the new state works and somebody read it.
func TestComparisonJudgesTheReplacement(t *testing.T) {
	const site = "https://harbour.example"
	canonical := func(address string) string { return `<link rel="canonical" href="` + address + `">` }
	for _, tc := range []struct{ name, before, after, code, want string }{
		{"title is a template", "", "<title>{{ page.title }}</title>", "missing_title", "still_failing"},
		{"title works", "", "<title>Opening hours of the harbour</title>", "missing_title", "fixed"},
		{"preferred page is gone", "", canonical(site + "/gone"), "canonical_missing", "still_failing"},
		{"preferred page returns here", "", canonical(site + "/back"), "canonical_missing", "still_failing"},
		{"preferred page is closed to search", "", canonical(site + "/hidden"), "canonical_missing", "unobserved"},
		{"no address after a dead one", canonical(site + "/gone"), canonical("http://["), "canonical_target_broken", "unobserved"},
		{"preferred page was not read", "", canonical(site + "/closed"), "canonical_missing", "unobserved"},
		{"preferred page works", "", canonical(site + "/page"), "canonical_missing", "fixed"},
		{"preferred page is a copy of itself", canonical(site + "/other"), canonical(site + "/page?x=1"), "canonical_points_to_different_url", "fixed"},
		{"description is a template", `<img src="/a.png">`, `<img src="/a.png" alt="{{ image.alt }}">`, "missing_image_alt", "unobserved"},
		{"description works", `<img src="/a.png">`, `<img src="/a.png" alt="Boats at low tide">`, "missing_image_alt", "fixed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			interruptRun(t)
			now := tc.before
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				switch r.URL.Path {
				case "/":
					html(w, 200, `<a href="/page">P</a><a href="/page?x=1">C</a><a href="/other">O</a><a href="/gone">G</a><a href="/closed">C</a><a href="/back">B</a><a href="/hidden">H</a>`)
				case "/back":
					http.Redirect(w, r, "/page", 301)
				case "/hidden":
					html(w, 200, `<meta name="robots" content="noindex"><h1>Hidden</h1>`)
				case "/page":
					note := r.URL.RawQuery
					if strings.Contains(tc.name, "copy") {
						note = ""
					}
					fmt.Fprintf(w, "<html>%s<h1>Times</h1><p>%s %s</p></html>", now, strings.Repeat("The gate opens at high water. ", 8), note)
				case "/other":
					html(w, 200, "<h1>Other</h1>")
				case "/robots.txt":
					fmt.Fprint(w, "User-agent: *\nDisallow: /closed")
				default:
					http.NotFound(w, r)
				}
			})
			for range 2 {
				interruptRun(t)
				if out, err := command(t, "crawl", "run", site+"/", "--delay", "0"); err != nil {
					t.Fatal(out, err)
				}
				now = tc.after
			}
			out, err := command(t, "compare", "--base", "1", "--target", "2", "--format", "json")
			if err != nil {
				t.Fatal(out, err)
			}
			var diff struct {
				Changes []struct {
					Code   string `json:"issue_code"`
					URL    string `json:"url"`
					Change string `json:"change"`
				} `json:"finding_changes"`
			}
			if err := json.Unmarshal([]byte(out), &diff); err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, c := range diff.Changes {
				if c.Code == tc.code && c.URL == site+"/page" {
					got = c.Change
				}
			}
			if got != tc.want {
				t.Errorf("%s is %q, want %q", tc.code, got, tc.want)
			}
		})
	}
}

// One address fails, one leaves the site and one is cut short. Each list has to
// put them in the same place.
func TestListsAgreeOnFailures(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/plain">P</a><a href="/port">O</a><a href="/large">L</a><a href="/secure">S</a><a href="/torn">B</a><a href="/later">T</a>`)
		case "/plain":
			http.Redirect(w, r, "http://harbour.example/x", 302)
		case "/port":
			http.Redirect(w, r, "https://harbour.example:8443/x", 302)
		case "/torn":
			w.Header().Set("Content-Encoding", "gzip")
			html(w, 200, "<p>not packed</p>")
		case "/large":
			html(w, 200, strings.Repeat("<p>long</p>", 1<<20))
		case "/later":
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(429)
		default:
			http.NotFound(w, r)
		}
	})
	out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--out", "review")
	if err != nil || !strings.Contains(out, "3 failed") || !strings.Contains(out, "1 on another site") {
		t.Error(out, err)
	}
	broken, err := command(t, "query", "--run", "1", "--status", "broken")
	if err != nil || !strings.Contains(broken, "3 total matched") || !strings.Contains(broken, "/plain") || !strings.Contains(broken, "/torn") || !strings.Contains(broken, "/secure") {
		t.Error(broken, err)
	}
	if out, err := command(t, "query", "--run", "1", "--status", "blocked"); err != nil || !strings.Contains(out, "2 total matched") || !strings.Contains(out, "harbour.example/port") || !strings.Contains(out, "harbour.example/later") {
		t.Error(out, err)
	}
	for status, path := range map[string]string{"file_too_large": "/large", "rate_limited": "/later"} {
		out, err := command(t, "query", "--run", "1", "--status", status)
		if err != nil || !strings.Contains(out, "1 total matched") || !strings.Contains(out, "harbour.example"+path) {
			t.Error(status, out, err)
		}
	}
	page, err := os.ReadFile("review/stakeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(string(page), " ")
	if !regexp.MustCompile(`Addresses that failed\s+3\s`).MatchString(text) || !regexp.MustCompile(`Broken addresses\W+2 of`).MatchString(text) {
		t.Error("the owner report counts otherwise", regexp.MustCompile(`(Broken addresses|Addresses that failed).{0,60}`).FindAllString(text, -1))
	}
}

// The project name is free. An audit finds the project by its site.
func TestAuditFindsTheProjectOfTheSite(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
		} else if r.URL.Host == "harbour.example" {
			http.Redirect(w, r, "https://www.harbour.example/", 301)
		} else {
			html(w, 200, "")
		}
	})
	for _, args := range [][]string{
		{"project", "init", "--slug", "tides", "--url", "https://www.harbour.example"},
		{"audit", "harbour.example", "--no-sitemaps", "--delay", "0"},
		{"analytics", "summary", "--site", "harbour.example", "--format", "markdown"},
	} {
		if out, err := command(t, args...); err != nil {
			t.Fatal(args, out, err)
		}
	}
	if out, err := command(t, "project", "list"); err != nil || strings.Contains(out, "harbour-example") {
		t.Error(out, err)
	}
	// Another project has the name that the address would get.
	for _, args := range [][]string{
		{"project", "init", "--slug", "www-harbour-example", "--url", "https://quay.example"},
		{"project", "init", "--slug", "harbour-example", "--url", "https://pier.example"},
		{"audit", "harbour.example", "--no-sitemaps", "--delay", "0"},
	} {
		interruptRun(t)
		if out, err := command(t, args...); err != nil {
			t.Fatal(args, out, err)
		}
	}
	if out, err := command(t, "crawl", "list", "--project", "tides"); err != nil || strings.Count(out, "completed") != 2 {
		t.Error(out, err)
	}
}

// A private value in the middle of a chain does not hide a blocked robot.
func TestPrivateHopStillNamesTheBlockedRobot(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Chdir(t.TempDir())
		interruptRun(t)
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/robots.txt":
				fmt.Fprint(w, "User-agent: *\nAllow: /\n\nUser-agent: Googlebot\nDisallow: /gate\n")
			case "/":
				if refresh {
					html(w, 200, `<meta http-equiv="refresh" content="0; url=/gate?token=private-value">`)
				} else {
					http.Redirect(w, r, "/gate?token=private-value", 302)
				}
			case "/gate":
				http.Redirect(w, r, "/home", 302)
			case "/home":
				html(w, 200, "<h1>Home</h1>")
			default:
				http.NotFound(w, r)
			}
		})
		out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--out", "review")
		if err != nil {
			t.Fatal(out, err)
		}
		data, err := os.ReadFile("review/report.json")
		if err != nil || !strings.Contains(string(data), "search_crawler_blocked") || strings.Contains(string(data), "private-value") {
			t.Error(refresh, err, out)
		}
	}
}

// Somebody can also edit the manifest, or take away the right to read a file.
func TestReportNeedsProofBeforeItReplacesFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, "")
	})
	if out, err := command(t, "crawl", "run", "https://harbour.example/", "--delay", "0"); err != nil {
		t.Fatal(out, err)
	}
	manifest := filepath.Join("review", "manifest.json")
	change := func(old, now string) func() error {
		return func() error {
			b, err := os.ReadFile(manifest)
			if err != nil {
				return err
			}
			return os.WriteFile(manifest, regexp.MustCompile(old).ReplaceAll(b, []byte(now)), 0o600)
		}
	}
	for name, edit := range map[string]func() error{
		"same":                func() error { return nil },
		"note in manifest":    change(`"report_date": "`, `"report_date": "checked `),
		"missing checksum":    change(`(?m)^\s*"technical.html": "[0-9a-f]{64}",?\n`, ""),
		"no checksums at all": change(`(?s)"sha256": \{.*?\},`, ""),
		"unreadable file": func() error {
			if os.Geteuid() == 0 {
				return os.WriteFile("review/summary.md", []byte("mine"), 0o600)
			}
			return os.Chmod("review/summary.md", 0)
		},
	} {
		if err := os.RemoveAll("review"); err != nil {
			t.Fatal(err)
		}
		if out, err := command(t, "report", "generate", "--run", "1", "--out", "review"); err != nil {
			t.Fatal(name, out, err)
		}
		if err := edit(); err != nil {
			t.Fatal(name, err)
		}
		before, _ := os.ReadFile(manifest)
		_, err := command(t, "report", "generate", "--run", "1", "--out", "review")
		if (err == nil) != (name == "same") {
			t.Error(name, err)
		}
		if after, _ := os.ReadFile(manifest); name != "same" && string(after) != string(before) {
			t.Error(name, "was replaced")
		}
	}
}

// A pipe or file that takes nothing makes the command fail.
func TestScheduleReportsLostOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("plan.json", []byte(`{"version":1,"id":"tides","url":"https://harbour.example/","every_minutes":60,"start_at":"2026-01-01T00:00:00Z","missed":"latest","retain":1,"max_urls":3,"max_requests":10,"max_depth":1,"max_bytes":1048576,"max_duration_seconds":60,"delay_seconds":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	closed, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	stdout := os.Stdout
	os.Stdout = closed
	defer func() { os.Stdout = stdout; outputErr = nil }()
	args := []string{"schedule", "--file", "plan.json", "--dir", "state", "--once", "--dry-run"}
	if err = run(args); err == nil {
		t.Error("the lost notice went unnoticed")
	}
	// Nobody reads the notices any more.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	reader.Close()
	os.Stdout = writer
	if err = run(args); err == nil {
		t.Error("the closed pipe went unnoticed")
	}
}
