package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPauseWithEncodedSignInLinks(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><a href="/a?%74oken=first-part?last-part">A</a><a href="/b?key=other-part">B</a></html>`)
	}))
	defer srv.Close()
	out, err := captureStdout(t, func() error {
		return run([]string{"--db", "run.db", "crawl", "run", srv.URL, "--delay", "0", "--pause-after", "1"})
	})
	if err != nil || !strings.Contains(out, "2 addresses with sign-in parameters") {
		t.Error(err, out)
	}
	ordinaryCLI(t, "crawl", "resume", "--run", "1")
	b, err := os.ReadFile("run.db")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"first-part", "last-part", "other-part"} {
		if strings.Contains(string(b), value) {
			t.Error("stored part of a sign-in value")
		}
	}
}
