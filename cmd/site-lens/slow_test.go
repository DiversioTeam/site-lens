package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSlowAudit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		hits := 0
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				fmt.Fprint(w, `<html><a href="/a">First</a><a href="/b">Second</a><a href="/c">Third</a></html>`)
			case "/a", "/b", "/c":
				hits++
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(429)
			default:
				http.NotFound(w, r)
			}
		})
		start := time.Now()
		out := ordinaryCLI(t, "audit", "https://site.test/", "--out", "review", "--delay", "0")
		if hits != 8 || time.Since(start) < 270*time.Second || !strings.Contains(out, "429") || !strings.Contains(out, "crawl resume") {
			t.Error(hits, time.Since(start), out)
		}
		status := ordinaryCLI(t, "crawl", "status", "--run", "1")
		if !strings.Contains(status, "1 of 100 read, 1 saved, 2 failed, 1 waiting") {
			t.Error(status)
		}
		for file, words := range map[string][]string{"report.json": {`"read": 1`, `"attempted": 3`, `"failed_attempts": 2`, `"waiting": 1`}, "stakeholder.html": {"failed</span><strong>2", "saved</span><strong>1"}} {
			b, err := os.ReadFile("review/" + file)
			for _, word := range words {
				if err != nil || !strings.Contains(string(b), word) {
					t.Error(err, word)
				}
			}
		}
	})
}
