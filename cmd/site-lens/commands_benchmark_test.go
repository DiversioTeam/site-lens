package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestBenchmarkCLIIsOfflineAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "crawl.db")
	panel := filepath.Join(dir, "panel.json")
	rec := filepath.Join(dir, "recorded.json")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<!doctype html><html lang="en"><body><main><p>Employee pricing starts at CAD 8 per month</p></main></body></html>`)
	}))
	defer server.Close()
	if err := run([]string{"--db", db, "crawl", "run", server.URL + "/", "--max-urls", "1", "--delay", "0"}); err != nil {
		t.Fatal(err)
	}
	server.Close()
	before := requests.Load()
	files := map[string]string{
		panel: fmt.Sprintf(`{"version":1,"questions":[{"id":"price","split":"holdout","locale":"en","query":"employee pricing","primary":"%s/","evidence":["CAD 8 per month"]}]}`, server.URL),
		rec:   fmt.Sprintf(`{"version":1,"source":"fixture","recorded_at":"2026-12-11T00:00:00Z","responses":[{"id":"price","query":"employee pricing","results":[{"url":"%s/","snippet":"CAD 8 per month"}]}]}`, server.URL),
	}
	for name, data := range files {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "markdown"} {
		if err := run([]string{"benchmark", "--run", "1", "--db", db, "--questions", panel, "--recorded", rec, "--format", format, "--read-only"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"--format", "html"}, {"--bad"}, {"--split", "development"}, {"--recorded"}, {"--recorded", panel}} {
		if err := run(append([]string{"benchmark", "--run", "1", "--db", db, "--questions", panel}, args...)); err == nil {
			t.Errorf("invalid args accepted: %v", args)
		}
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(original, after) || requests.Load() != before {
		t.Fatalf("benchmark modified the crawl or contacted the origin: %v", err)
	}
}
