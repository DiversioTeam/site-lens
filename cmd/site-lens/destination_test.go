package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRedirectDestinationEvidence(t *testing.T) {
	for _, first := range []string{"a", "b"} {
		t.Run(first, func(t *testing.T) {
			var baseline atomic.Bool
			baseline.Store(true)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				switch r.URL.Path {
				case "/robots.txt":
					w.WriteHeader(404)
				case "/":
					order := first + "a"
					if first == "a" {
						order = "ab"
					}
					fmt.Fprintf(w, "<title>Home</title><a href='/%c'>one</a><a href='/%c'>two</a>", order[0], order[1])
				case "/a":
					http.Redirect(w, r, "/b", 301)
				case "/b":
					if baseline.Load() {
						fmt.Fprint(w, "<title>Guide</title>")
					}
					fmt.Fprint(w, "<h1>Guide</h1>")
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			db := filepath.Join(dir, "run.db")
			call := func(args ...string) (string, error) {
				return captureStdout(t, func() error { return run(append([]string{"--db", db}, args...)) })
			}
			for _, rev := range []string{"base", "target"} {
				baseline.Store(rev == "base")
				if _, err := call("crawl", "run", server.URL, "--revision", rev, "--delay", "0"); err != nil {
					t.Fatal(err)
				}
			}
			contract := filepath.Join(dir, "check.json")
			if err := os.WriteFile(contract, []byte(fmt.Sprintf(`{"version":1,"environment":"production","base_origin":%q,"target_origin":%q,"source_revision":"target","minimum_coverage_percent":100,"routes":[{"path":"/b","family":"guide","owner":"web","visibility":"public"}]}`, server.URL, server.URL)), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := call("check", "--base", "1", "--target", "2", "--contract", contract); err != checkExit(2) || !strings.Contains(out, "missing_title") {
				t.Error(err, out)
			}
			if out, err := call("compare", "--base", "1", "--target", "2", "--format", "json"); err != nil || !strings.Contains(out, "missing_title") {
				t.Error(err, out)
			}
			if out, err := call("query", "--run", "2", "--url-contains", "/b", "--status", "200"); err != nil || !strings.Contains(out, "1 total matched") {
				t.Error(err, out)
			}
		})
	}
}
