package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstAudit(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: http://%s/map.xml\n", r.Host)
		case "/map.xml":
			fmt.Fprintf(w, "<urlset><url><loc>http://%s/other</loc></url></urlset>", r.Host)
		case "/", "/other":
			fmt.Fprint(w, "<html><body>Welcome</body></html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	args := []string{"--db", "run.db", "audit", srv.URL, "--max-urls", "1", "--out", "first"}
	out, err := captureStdout(t, func() error { return run(args) })
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
	if strings.Count(out, "\n") != 5 {
		t.Errorf("expected five lines")
	}
	for _, want := range []string{"1 page read", "1 waiting", "No score", "--max-urls 2", "1 page (", srv.URL, "first/stakeholder.html"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, name := range []string{"report.json", "summary.md", "manifest.json", "technical.html", "stakeholder.html"} {
		if _, err := os.Stat(filepath.Join("first", name)); err != nil {
			t.Error(err)
		}
	}
	if err := run(args); err == nil {
		t.Fatal("reused folder")
	}
	out, err = captureStdout(t, func() error { return run(args[:4]) })
	if err != nil || !strings.Contains(out, "2 pages read") || !strings.Contains(out, "site-lens-report-127.0.0.1-") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestCrawlProgressAndStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a></html>`)
	}))
	defer srv.Close()
	db := filepath.Join(t.TempDir(), "test.db")
	for _, args := range [][]string{{"run", srv.URL, "--max-urls", "1", "--delay", "0"}, {"status", "--run", "1"}} {
		out, err := captureStdout(t, func() error { return run(append([]string{"--db", db, "crawl"}, args...)) })
		if err != nil || !strings.Contains(out, "1 of 1 read, 1 saved, 2 waiting") || strings.Contains(out, "Scheduled:") || strings.Contains(out, "Live stats:") {
			t.Errorf("%v: %s", err, out)
		}
	}
}
