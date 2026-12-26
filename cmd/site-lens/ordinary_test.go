package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func ordinaryCLI(t *testing.T, args ...string) string {
	t.Helper()
	out, err := captureStdout(t, func() error { return run(append([]string{"--db", "run.db"}, args...)) })
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	t.Log(out)
	return out
}

func TestOrdinaryQueries(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><a href="/about">About</a>`)
			for i := 1; i <= 20; i++ {
				fmt.Fprintf(w, `<a href="/article.php?id=%d">Article</a>`, i)
			}
			for i := 1; i <= 10; i++ {
				fmt.Fprintf(w, `<a href="/blog?page=%d">Blog</a>`, i)
			}
		case "/article.php", "/blog", "/about":
			if r.URL.Query().Get("id") == "13" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, "<html>Page</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if out := ordinaryCLI(t, "crawl", "run", srv.URL+"/", "--delay", "0"); !strings.Contains(out, "32 of 5000 read, 31 saved") {
		t.Error("missing ordinary pages")
	}
	if out := ordinaryCLI(t, "query", "--run", "1", "--status", "broken"); !strings.Contains(out, "article.php?id=13") {
		t.Error("missing broken article")
	}
	if err := os.WriteFile("limits.json", []byte(`{"crawl":{"growth":{"max_query_variants":5}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	const notice = "20 addresses left out by the limit on query variants (crawl.growth.max_query_variants)"
	for _, args := range [][]string{{"--config", "limits.json", "crawl", "run", srv.URL, "--delay", "0"}, {"crawl", "status", "--run", "2"}, {"--config", "limits.json", "audit", srv.URL, "--delay", "0", "--out", "review"}} {
		out := ordinaryCLI(t, args...)
		if !strings.Contains(out, notice) || strings.Contains(out, "exhausted") {
			t.Error("missing limit warning")
		}
	}
	for _, name := range []string{"summary.md", "technical.html", "stakeholder.html", "report.json"} {
		b, err := os.ReadFile("review/" + name)
		if err != nil || !strings.Contains(string(b), notice) {
			t.Errorf("%s: missing warning (%v)", name, err)
		}
	}
}

func TestDefaultPathAndCalendarLimits(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" || r.URL.Path == "/llms.txt" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html>")
		if r.URL.Path == "/" {
			for i := 1; i <= 14; i++ {
				fmt.Fprintf(w, `<a href="/x;sid=%d">Session</a><a href="/events/2026-02-%02d">Day</a><a href="/events?date=2026-02-%02d">Date</a>`, i, i, i)
			}
		}
	}))
	defer srv.Close()
	out := ordinaryCLI(t, "crawl", "run", srv.URL, "--delay", "0")
	for _, want := range []string{"(budget)", "9 addresses left out by the limit on session IDs in paths (crawl.growth.max_session_paths)", "4 addresses left out by the limit on calendar pages (crawl.growth.max_calendar_pages)"} {
		if !strings.Contains(out, want) {
			t.Error(want)
		}
	}
}
