package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
)

func TestRedirectedCountdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		log, err := os.Create("messages")
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stderr
		os.Stderr = log
		defer func() { os.Stderr = old; log.Close() }()
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Retry-After", "45"); w.WriteHeader(429) })
		_ = run([]string{"--db", "run.db", "audit", "https://site.test/", "--delay", "0"})
		raw, _ := os.ReadFile("messages")
		if n := strings.Count(string(raw), "2 of 2"); n != 1 {
			t.Error(n, "log lines for one wait")
		}
	})
}
