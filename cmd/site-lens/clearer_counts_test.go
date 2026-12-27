package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestFinishedRunSaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		args         []string
		busy, old    bool
		want         string
	}{
		{name: "page limit", args: []string{"--max-urls", "3"}, want: "It reached --max-urls 3. To read more, start a new crawl with a higher number"},
		{name: "request limit", config: `{"crawl":{"max_requests":4,"max_requests_per_origin":4}}`, want: "limit on requests"},
		{name: "byte limit", config: `{"crawl":{"max_bytes":1100}}`, want: "raise max_requests, max_requests_per_origin, max_bytes or max_duration_seconds"},
		{name: "old run at its page limit", args: []string{"--max-urls", "3"}, old: true, want: "It reached --max-urls 3"},
		{name: "old run that stopped early", config: `{"crawl":{"max_bytes":1100}}`, old: true, want: "Some addresses were not read. Start a new crawl"},
		{name: "everything read", want: "There is nothing left to read"},
		{name: "busy site", busy: true, want: "The site limited requests. Start a new crawl later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					var links strings.Builder
					for i := range 8 {
						fmt.Fprintf(&links, `<a href="/p%d">Page %d</a>`, i, i)
					}
					switch {
					case r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/p"):
						if tc.busy && r.URL.Path == "/p3" {
							w.WriteHeader(429)
							return
						}
						html(w, 200, links.String())
					default:
						w.WriteHeader(404)
					}
				})
				global := []string{}
				if tc.config != "" {
					if err := os.WriteFile("c.json", []byte(tc.config), 0o600); err != nil {
						t.Fatal(err)
					}
					global = []string{"--config", "c.json"}
				}
				if out, err := command(t, append(append(global, "crawl", "run", "https://tide.test/", "--delay", "0"), tc.args...)...); err != nil {
					t.Fatal(err, out)
				}
				if tc.old { // Early versions did not save why a run ended.
					db, err := storage.Open("run.db")
					if err != nil {
						t.Fatal(err)
					}
					if _, err := db.Conn().Exec("DELETE FROM crawl_coverage"); err != nil {
						t.Fatal(err)
					}
					db.Close()
				}
				_, err := command(t, append(global, "crawl", "resume", "--run", "1")...)
				if err == nil || !strings.Contains(err.Error(), "run 1 is finished and cannot continue. ") || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v", err)
				}
			})
		})
	}
}

// An address that asks us to come later is no failure, in every list.
func TestBusyAddressIsNoError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				html(w, 200, `<a href="/busy">Busy</a><a href="/gone">Gone</a>`)
			case "/busy":
				w.WriteHeader(429)
			default:
				w.WriteHeader(404)
			}
		})
		if out, err := command(t, "crawl", "run", "https://tide.test/", "--delay", "0"); err != nil {
			t.Fatal(err, out)
		}
		for status, want := range map[string][2]bool{"error": {false, true}, "broken": {false, true}, "rate_limited": {true, false}, "429": {true, false}, "4xx": {true, true}} {
			out := ordinaryCLI(t, "query", "--run", "1", "--status", status, "--read-only")
			if got := [2]bool{strings.Contains(out, "/busy"), strings.Contains(out, "/gone")}; got != want {
				t.Errorf("%s: busy and gone listed %v, want %v", status, got, want)
			}
		}
	})
}
