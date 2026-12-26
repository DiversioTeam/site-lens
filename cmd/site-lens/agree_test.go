package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every command and report must give the same numbers for one crawl.
func TestCountsAgree(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/large">L</a><a href="/gone">G</a><a href="/away">A</a><a href="/closed">C</a>`)
		case "/large":
			html(w, 200, strings.Repeat("<p>long</p>", 1<<20))
		case "/away":
			http.Redirect(w, r, "https://elsewhere.example/", 302)
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /closed"))
		default:
			http.NotFound(w, r)
		}
	})
	out, err := command(t, "audit", "https://harbour.example/", "--no-sitemaps", "--delay", "0", "--out", "review")
	if err != nil {
		t.Fatal(out, err)
	}
	status, err := command(t, "crawl", "status", "--run", "1")
	if err != nil {
		t.Fatal(err)
	}
	list, err := command(t, "crawl", "list")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("review/report.json")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("review/stakeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	for text, words := range map[string][]string{
		out:          {"1 failed, 0 waiting", "1 on another site", "1 cut short by the limits", "1 not allowed"},
		status:       {"Failed: 1\n", "1 failed, 1 not allowed, 1 on another site, 1 cut short by a limit"},
		string(data): {`"failed": 1`, `"elsewhere": 1`, `"limited": 1`, `"not_allowed": 1`},
		string(page): {"that failed</span><strong>1<", "limit cut short</span><strong>1<", "asked us to skip</span><strong>1<"},
	} {
		for _, word := range words {
			if !strings.Contains(text, word) {
				t.Errorf("no %q in %.900s", word, text)
			}
		}
	}
	if !regexp.MustCompile(`1 +completed +5 +1 +1 `).MatchString(list) {
		t.Error(list)
	}
}

// Version 0.3.0 could give each form of an address a project of its own.
func TestForwardJoinsTheOtherProject(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	forwards := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/":
			http.NotFound(w, r)
		case forwards && r.URL.Host == "harbour.example":
			http.Redirect(w, r, "https://www.harbour.example/", 301)
		default:
			html(w, 200, "")
		}
	})
	for _, name := range []string{"harbour", "www-harbour"} {
		host := strings.Replace(name, "-", ".", 1)
		if out, err := command(t, "crawl", "run", "https://"+host+".example/", "--project", name+"-example", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
		interruptRun(t)
	}
	forwards = true
	if out, err := command(t, "audit", "harbour.example", "--no-sitemaps", "--delay", "0"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := command(t, "analytics", "summary", "--site", "www.harbour.example"); err != nil && strings.Contains(err.Error(), "multiple sites") {
		t.Error(out, err)
	}
	db, err := sql.Open("sqlite", "run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var sites, joined int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM sites),(SELECT count(*) FROM runs a JOIN runs b ON a.site_id=b.site_id WHERE a.id=2 AND b.id=3)").Scan(&sites, &joined); err != nil || sites != 2 || joined != 1 {
		t.Error(sites, joined, err)
	}
}

// An older version saved some keys. Nothing may show them now, and the shown
// address of a page must still find it.
func TestSavedKeysOfAnOlderVersionStayHidden(t *testing.T) {
	t.Chdir(t.TempDir())
	interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/a?page=KEYPLACE">A</a><a href="/b?page=KEYPLACE">B</a>`)
		case "/map.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml"><url><loc>https://harbour.example/a?page=KEYPLACE</loc><xhtml:link rel="alternate" hreflang="de" href="https://harbour.example/c?page=KEYPLACE"/></url></urlset>`)
		case "/b":
			http.Redirect(w, r, "/c?page=KEYPLACE", 301)
		default:
			html(w, 200, "")
		}
	})
	if out, err := command(t, "crawl", "run", "https://harbour.example/", "--sitemap", "https://harbour.example/map.xml", "--delay", "0"); err != nil {
		t.Fatal(out, err)
	}
	db, err := sql.Open("sqlite", "run.db")
	if err != nil {
		t.Fatal(err)
	}
	const saved = "page%26token%3Dprivate-value"
	for table, columns := range map[string][]string{
		"saved_pages": {"raw_url", "normalized_url"}, "url_attempts": {"raw_url", "normalized_url", "redirect_chain_json"},
		"attempt_history": {"final_url", "hops_json"}, "crawl_coverage": {"dispositions_json"}, "issues": {"url"}, "run_discovery": {"evidence_json"},
	} {
		for _, column := range columns {
			if _, err := db.Exec("UPDATE "+table+" SET "+column+"=replace("+column+",'page=KEYPLACE',?)", saved); err != nil {
				t.Fatal(table, column, err)
			}
		}
	}
	if _, err := db.Exec("UPDATE crawl_coverage SET normalization_version='url-v3'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var all strings.Builder
	for _, args := range [][]string{
		{"query", "--run", "1", "--status", "all", "--format", "json"}, {"query", "--run", "1", "--format", "json"}, {"query", "--run", "1", "--inventory", "--format", "json"}, {"crawl", "issues", "--run", "1"},
		{"report", "generate", "--run", "1", "--out", "review"}, {"report", "export", "--run", "1", "--out", "export"},
	} {
		out, err := command(t, args...)
		if err != nil {
			t.Fatal(args, out, err)
		}
		all.WriteString(out)
	}
	shown := regexp.MustCompile(`https://harbour\.example/a\?[^"\\\s]*`).FindString(all.String())
	out, err := command(t, "crawl", "issues", "--run", "1", "--url", shown)
	if err != nil || !strings.Contains(shown, "redacted-") {
		t.Error(shown, out, err)
	}
	all.WriteString(out)
	for _, dir := range []string{"review", "export"} {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) == 0 {
			t.Fatal(dir, err)
		}
		for _, f := range files {
			b, err := os.ReadFile(dir + "/" + f.Name())
			if err != nil {
				t.Fatal(err)
			}
			all.Write(b)
		}
	}
	if s := all.String(); strings.Contains(s, "private-value") {
		i := strings.Index(s, "private-value")
		t.Errorf("%.300s", s[max(0, i-200):])
	}
}
