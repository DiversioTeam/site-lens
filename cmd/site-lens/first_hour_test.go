package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestVisibleBeforeNetwork(t *testing.T) {
	t.Chdir(t.TempDir())
	stderr, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = old; stderr.Close() }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		db, err := storage.OpenReadOnly("test.db")
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		if row, err := db.GetRun(1); err != nil || row == nil {
			t.Errorf("before %s: missing run %v", r.URL, err)
		}
		log, _ := os.ReadFile("log")
		if !strings.Contains(string(log), "Run 1 started") {
			t.Errorf("before %s: %s", r.URL, log)
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html>Test</html>")
	}))
	defer srv.Close()
	if err := run([]string{"--db", "test.db", "audit", srv.URL}); err != nil {
		t.Fatal(err)
	}
}

func TestPausedAuditReport(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("settings.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/more">More</a></html>`)
	}))
	defer server.Close()
	global := map[string]string{"db": "test.db", "config": "settings.json"}
	out, err := captureStdout(t, func() error {
		return cmdCrawlRun(map[string]string{"pause-after": "1", "delay": "0"}, []string{server.URL}, global, &auditOptions{out: "first"})
	})
	if err != nil || !strings.Contains(out, "site-lens --db test.db --config settings.json crawl resume --run 1") {
		t.Errorf("%s %v", out, err)
	}
	out, err = captureStdout(t, func() error { return cmdCrawlResume(map[string]string{"run": "1"}, global) })
	if err != nil || !strings.Contains(out, "first/stakeholder.html") || strings.Count(out, "\n") != 5 {
		t.Errorf("%s %v", out, err)
	}
}
