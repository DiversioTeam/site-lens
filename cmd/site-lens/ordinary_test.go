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
			if r.URL.Query().Get("id") == "14" { // Too deep to read.
				fmt.Fprint(w, strings.Repeat("<div>", 3000))
			}
			fmt.Fprint(w, "<html>Page</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if out := ordinaryCLI(t, "crawl", "run", srv.URL+"/", "--delay", "0"); !strings.Contains(out, "30 of 5000 read, 30 saved, 2 failed") {
		t.Error("missing ordinary pages")
	}
	if out := ordinaryCLI(t, "query", "--run", "1", "--status", "broken"); !strings.Contains(out, "article.php?id=13") || !strings.Contains(out, "article.php?id=14") {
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
		want := notice
		if name == "stakeholder.html" {
			want = "too many similar pages"
		}
		if err != nil || !strings.Contains(string(b), want) {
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

func TestPauseWithSignInLinks(t *testing.T) {
	for _, chunk := range []string{"2", "6", "7"} {
		t.Run(chunk, func(t *testing.T) {
			t.Chdir(t.TempDir())
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/robots.txt" || r.URL.Path == "/llms.txt" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, "<html>")
				if r.URL.Path == "/" {
					for _, path := range []string{"/a", "/b", "/c", "/d", "/e", "/products?code=SKU-1001", "/forum/viewtopic.php?t=5&sid=0123456789abcdef"} {
						fmt.Fprintf(w, `<a href="%s">Go</a>`, path)
					}
				}
				if r.URL.Path == "/e" {
					fmt.Fprint(w, `<a href="/products?code=SKU-1001">Again</a>`)
				}
			}))
			defer srv.Close()
			out := ordinaryCLI(t, "crawl", "run", srv.URL, "--delay", "0", "--pause-after", chunk)
			if !strings.Contains(out, "Crawl paused") {
				t.Fatal(out)
			}
			for _, file := range []string{"run.db", "run.db-wal"} {
				data, err := os.ReadFile(file)
				if err != nil && !(file == "run.db-wal" && os.IsNotExist(err)) {
					t.Fatal(err)
				}
				for _, secret := range []string{"SKU-1001", "0123456789abcdef"} {
					if strings.Contains(string(data), secret) {
						t.Fatal("saved a sign-in value")
					}
				}
			}
			resumed := ordinaryCLI(t, "crawl", "resume", "--run", "1")
			want := "2 addresses with sign-in parameters were left out. Start a new crawl to read them."
			if chunk == "7" {
				want = "1 address with sign-in parameters was left out. Start a new crawl to read it."
			}
			if !strings.Contains(out, want) || !strings.Contains(resumed, want) || !strings.Contains(resumed, "(budget)") || !strings.Contains(resumed, "0 waiting") {
				t.Fatal("missing sign-in warning or incorrect completion")
			}
		})
	}
}

func TestRobotsHTMLAfterPause(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><html><title>App</title>")
		if r.URL.Path == "/" {
			fmt.Fprint(w, `<a href="/a">A</a><a href="/b">B</a><a href="/c">C</a>`)
		}
	}))
	defer srv.Close()
	ordinaryCLI(t, "crawl", "run", srv.URL, "--delay", "0")
	ordinaryCLI(t, "crawl", "run", srv.URL, "--delay", "0", "--pause-after", "3")
	ordinaryCLI(t, "crawl", "resume", "--run", "2")
	for _, id := range []string{"1", "2"} {
		ordinaryCLI(t, "report", "generate", "--run", id, "--out", "review"+id)
		b, err := os.ReadFile("review" + id + "/summary.md")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, "OAI-SearchBot") || strings.Contains(line, "HTML document markup") {
				t.Log(line)
			}
		}
		if !strings.Contains(string(b), "HTML document markup in /robots.txt") || !strings.Contains(string(b), "**OAI-SearchBot** (search) unknown") {
			t.Errorf("run %s lost the HTML warning or claimed access", id)
		}
	}
}

func TestCompareAuditAndCrawl(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html><title>Home</title></html>")
	}))
	defer srv.Close()
	ordinaryCLI(t, "audit", srv.URL, "--delay", "0")
	ordinaryCLI(t, "crawl", "run", srv.URL+"/", "--delay", "0")
	ordinaryCLI(t, "crawl", "run", srv.URL, "--delay", "0")
	for _, ids := range [][2]string{{"1", "3"}, {"2", "3"}, {"1", "2"}} {
		out := ordinaryCLI(t, "compare", "--base", ids[0], "--target", ids[1])
		if strings.Contains(out, "Comparison unavailable") || strings.Contains(out, "found their pages in different ways") != (ids[0] == "1") {
			t.Error(ids)
		}
	}
}
