package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestSaveRetriedSeed(t *testing.T) {
	for _, move := range []bool{true, false} {
		t.Run(fmt.Sprintf("move=%t", move), func(t *testing.T) {
			t.Chdir(t.TempDir())
			hits := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				if r.URL.Host == "example.test" {
					hits++
					if hits == 1 {
						w.Header().Set("Retry-After", "2")
						w.WriteHeader(429)
						return
					}
					if move {
						http.Redirect(w, r, "http://www.example.test/", 301)
						return
					}
				}
				fmt.Fprint(w, "<html><title>Welcome</title></html>")
			})
			out := ordinaryCLI(t, "crawl", "run", "http://example.test", "--delay", "0")
			if hits != 2 || !strings.Contains(out, "1 saved") || strings.Contains(out, "forwards to http://www.example.test/") != move {
				t.Error(hits)
			}
		})
	}
}
