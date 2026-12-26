package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

type seedFixture func(*http.Request) (*http.Response, error)

func (f seedFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGuardMoveInputs(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"crawl":{"max_requests":4,"delay":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	inventory := filepath.Join(dir, "routes.json")
	if err := os.WriteFile(inventory, []byte(`{"version":1,"routes":[{"url":"https://example.test/old"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	prev := http.DefaultTransport
	defer func() { http.DefaultTransport = prev }()
	http.DefaultTransport = seedFixture(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<title>Page</title>"))}
		if r.URL.Path == "/robots.txt" {
			resp.StatusCode = 404
		} else if r.URL.Host == "example.test" {
			resp.StatusCode = 301
			resp.Header.Set("Location", "https://www.example.test/")
		}
		return resp, nil
	})
	args := []string{"--db", filepath.Join(dir, "test.db"), "--config", cfg, "crawl", "run", "https://example.test/", "--inventory"}
	if err := run(append(args, inventory)); err == nil || !strings.Contains(err.Error(), "the inventory uses") {
		t.Error(err)
	}
}

func TestGuardAuditCleanup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>ok</html>") }))
	defer srv.Close()
	dir := t.TempDir()
	name := filepath.Join(dir, "run.db")
	dest := filepath.Join(dir, "out")
	db, err := storage.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Conn().Exec("CREATE TRIGGER refuse_report BEFORE INSERT ON report_packages BEGIN SELECT RAISE(ABORT,'fixture failure'); END")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", name, "audit", srv.URL, "--out", dest}); err == nil || !strings.Contains(err.Error(), "fixture failure") {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("failed audit left its directory", err)
	}
}

func TestMovedSiteResumeWithSpentRequests(t *testing.T) {
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	http.DefaultTransport = seedFixture(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(`<title>Home</title><a href="/next">Next</a>`))}
		if r.URL.Path == "/robots.txt" {
			resp.StatusCode = 403
		} else if r.URL.Host == "example.test" {
			resp.StatusCode = 301
			resp.Header.Set("Location", "https://www.example.test/")
		}
		return resp, nil
	})
	for _, robots := range []bool{true, false} {
		dir := t.TempDir()
		config := filepath.Join(dir, "config.json")
		requests := 2
		if robots {
			requests = 4
		}
		if err := os.WriteFile(config, []byte(fmt.Sprintf(`{"crawl":{"delay":0,"max_requests":%d,"respect_robots":%t}}`, requests, robots)), 0600); err != nil {
			t.Fatal(err)
		}
		call := func(args ...string) (string, error) {
			return captureStdout(t, func() error {
				return run(append([]string{"--db", filepath.Join(dir, "run.db"), "--config", config, "crawl"}, args...))
			})
		}
		if text, err := call("run", "https://example.test/", "--pause-after", "1"); err != nil || !strings.Contains(text, "Crawl paused") {
			t.Fatal(err, text)
		}
		if text, err := call("resume", "--run", "1"); err != nil || !strings.Contains(text, "(budget)") || !strings.Contains(text, "1 saved, 1 waiting") {
			t.Fatal(err, text)
		}
	}
}

func TestGuardExplicitSitemapMove(t *testing.T) {
	originalResolver := net.DefaultResolver
	defer func() { net.DefaultResolver = originalResolver }()
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, fmt.Errorf("no DNS in fixture") }}
	for _, host := range []string{"www.example.test", "elsewhere.test"} {
		t.Run(host, func(t *testing.T) {
			dir := t.TempDir()
			original := http.DefaultTransport
			defer func() { http.DefaultTransport = original }()
			want := "example.test"
			if host == "www.example.test" {
				want = host
			}
			var mapHost string
			http.DefaultTransport = seedFixture(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "elsewhere.test" {
					t.Fatal("contacted an unrelated site")
				}
				resp := &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {"text/html"}}}
				body := "<title>Page</title>"
				switch r.URL.Path {
				case "/robots.txt":
					resp.StatusCode = 404
				case "/map.xml":
					mapHost = r.URL.Host
					body = "<urlset><url><loc>https://" + want + "/listed</loc></url></urlset>"
					resp.Header.Set("Content-Type", "application/xml")
				case "/":
					if r.URL.Host == "example.test" {
						resp.StatusCode = 301
						resp.Header.Set("Location", "https://"+host+"/")
					}
				}
				resp.Body = io.NopCloser(strings.NewReader(body))
				return resp, nil
			})
			limit := 3
			if host == want {
				limit = 5
			}
			cfg := filepath.Join(dir, "config.json")
			if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`{"crawl":{"max_requests":%d,"retries":0}}`, limit)), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := captureStdout(t, func() error {
				return run([]string{"--db", filepath.Join(dir, "run.db"), "--config", cfg, "crawl", "run", "https://example.test/", "--delay", "0", "--sitemap", "https://example.test/map.xml"})
			})
			if mapHost != want || !strings.Contains(out, "2 waiting") || (host == want && err != nil) {
				t.Errorf("sitemap at %s, want %s and both addresses queued: %v %s", mapHost, want, err, out)
			}
		})
	}
}
