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
	args := []string{"--db", "run.db", "audit", srv.URL, "--max-urls", "1", "--out", "first/"}
	out, err := captureStdout(t, func() error { return run(args) })
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
	if strings.Count(out, "\n") != 5 {
		t.Errorf("expected five lines")
	}
	for _, want := range []string{"1 page saved", "1 waiting", "No score", "--max-urls 2", "1 of 1 page (", srv.URL, "first/stakeholder.html"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, name := range []string{"report.json", "summary.md", "manifest.json", "technical.html", "stakeholder.html"} {
		if _, err := os.Stat(filepath.Join("first", name)); err != nil {
			t.Error(err)
		}
	}
	// Known before the first request, so it is said before the first request.
	if err := run(args); err == nil || !strings.Contains(err.Error(), "already exists. Choose a new folder with --out") {
		t.Fatal(err)
	}
	out, err = captureStdout(t, func() error { return run(args[:4]) })
	if err != nil || !strings.Contains(out, "2 pages saved") || !strings.Contains(out, "site-lens-report-127.0.0.1-") {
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

func TestReportsRefuseEmptyRun(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	cli := func(args ...string) error { return run(append([]string{"--db", "run.db"}, args...)) }
	if err := cli("crawl", "run", srv.URL); err == nil || !strings.Contains(err.Error(), "204") {
		t.Fatalf("crawl: %v", err)
	}
	for _, args := range [][]string{
		{"generate", "--format", "markdown", "--read-only"},
		{"generate", "--out", "bundle"},
		{"export", "--out", "summary"},
		{"export-links", "--out", "links.jsonl"},
	} {
		out, err := captureStdout(t, func() error { return cli(append([]string{"report", args[0], "--run", "1"}, args[1:]...)...) })
		if err == nil || !strings.Contains(err.Error(), "no pages") || !strings.Contains(err.Error(), "204") || out != "" {
			t.Errorf("%s: err=%v, output bytes=%d", args, err, len(out))
		}
	}
}

func TestReadmeTitleCheck(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(readme), "cat > title.json <<'JSON'\n")
	contract, _, end := strings.Cut(body, "\nJSON\n")
	if !ok || !end {
		t.Fatal("README title contract missing")
	}
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	if err := os.Mkdir(site, 0700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()
	contract = strings.ReplaceAll(contract, "http://127.0.0.1:18761", srv.URL)
	path := filepath.Join(dir, "title.json")
	if err := os.WriteFile(path, []byte(contract), 0600); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) error {
		return run(append([]string{"--db", filepath.Join(dir, "title.db")}, args...))
	}
	for n := 1; n <= 3; n++ {
		page := "<title>Shop</title><h1>Shop</h1>"
		if n == 3 {
			page = "<h1>Shop</h1>"
		}
		if err := os.WriteFile(filepath.Join(site, "index.html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
		if err := cli("crawl", "run", srv.URL+"/", "--max-urls", "1"); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			continue
		}
		out, err := captureStdout(t, func() error {
			return cli("check", "--base", "1", "--target", fmt.Sprint(n), "--contract", path, "--format", "markdown")
		})
		if n == 2 && err != nil || n == 3 && (err != checkExit(2) || !strings.Contains(out, "missing_title")) {
			t.Fatalf("run %d: %v %s", n, err, out)
		}
	}
}
func TestAuditLimitAndName(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := (auditOptions{host: strings.Repeat("a", 240)}).directory(); err != nil {
		t.Error(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/b">B</a></html>`)
	}))
	defer srv.Close()
	if err := os.WriteFile("config.json", []byte(`{"crawl":{"max_urls":1,"delay":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return run([]string{"--db", "run.db", "--config", "config.json", "audit", srv.URL}) })
	if err != nil || !strings.Contains(out, "1 waiting") || !strings.Contains(out, "Run 1") {
		t.Error(out, err)
	}
}

func TestBudgetProgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a><a href="/c">C</a>`)
	}))
	defer server.Close()
	for _, max := range []int{1, 2} {
		dir := t.TempDir()
		cfg := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`{"crawl":{"max_requests":%d,"delay":0,"retries":0}}`, max)), 0600); err != nil {
			t.Fatal(err)
		}
		call := func(args ...string) (string, error) {
			return captureStdout(t, func() error {
				return run(append([]string{"--config", cfg, "--db", filepath.Join(dir, "local.db")}, args...))
			})
		}
		out, err := call("audit", server.URL, "--out", filepath.Join(dir, "report"))
		if max == 1 {
			if err == nil || !strings.Contains(err.Error(), "limit") {
				t.Error(err)
			}
			continue
		}
		if err != nil || !strings.Contains(out, "3 addresses left out because of the limit") {
			t.Error(out, err)
		}
		if text, err := call("crawl", "status", "--run", "1"); err != nil || !strings.Contains(text, "3 addresses left out because of the limit") {
			t.Error(text, err)
		}
		if text, err := call("report", "generate", "--run", "1", "--format", "json"); err != nil || !strings.Contains(text, `"left_out": 3`) {
			t.Error("missing JSON count", err)
		}
	}
}

func TestRevisionRedirectResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nDisallow: /private")
			return
		}
		http.Redirect(w, r, "/private", 302)
	}))
	defer srv.Close()
	for _, path := range []string{"/", "/private"} {
		err := run([]string{"--db", filepath.Join(t.TempDir(), "crawl.db"), "crawl", "run", srv.URL + path, "--revision", "candidate", "--delay", "0"})
		if (err == nil) != (path == "/") {
			t.Error(path, err)
		}
	}
}

func TestAuditDelay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>ok</html>") }))
	defer srv.Close()
	dir := t.TempDir()
	if err := run([]string{"--db", filepath.Join(dir, "run.db"), "audit", srv.URL, "--delay", "0", "--out", filepath.Join(dir, "report")}); err != nil {
		t.Error(err)
	}
}
