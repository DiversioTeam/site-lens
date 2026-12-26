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
	t.Chdir(t.TempDir())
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
	if err := run([]string{"--db", name, "audit", srv.URL, "--out", dest}); err == nil || !strings.Contains(err.Error(), "fixture failure") || !strings.Contains(err.Error(), "report generate") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "stakeholder.html")); err != nil {
		t.Error("lost completed files after database error", err)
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
		if text, err := call("resume", "--run", "1"); err != nil || !strings.Contains(text, "(budget)") || !strings.Contains(text, "1 saved, 0 waiting") || !strings.Contains(text, "1 address left out") {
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

// Use the same in-memory site for the lookup, policy checks and page requests.
func fixtureSite(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original; pageTransport = nil })
	http.DefaultTransport = seedFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "" {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		w := httptest.NewRecorder()
		handler(w, r)
		resp := w.Result()
		resp.Request = r
		return resp, nil
	})
	pageTransport = http.DefaultTransport
}

func TestRevalidateMovedSeed(t *testing.T) {
	t.Chdir(t.TempDir())
	conditional, downloads, moved := 0, 0, true
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Host == "example.test" && !moved {
			fmt.Fprint(w, "<html><title>New home</title></html>")
			return
		}
		if r.URL.Host == "example.test" {
			http.Redirect(w, r, "http://www.example.test/", 301)
			return
		}
		w.Header().Set("ETag", `"page"`)
		if r.Header.Get("If-None-Match") == `"page"` {
			conditional++
			w.WriteHeader(304)
			return
		}
		downloads++
		fmt.Fprint(w, "<html><title>Home</title></html>")
	})
	ordinaryCLI(t, "crawl", "run", "http://example.test", "--capture-validators", "--delay", "0")
	for _, seed := range []string{"http://example.test", "http://www.example.test/"} {
		out, err := captureStdout(t, func() error {
			return run([]string{"--db", "run.db", "crawl", "run", seed, "--revalidate", "1", "--delay", "0"})
		})
		t.Log(out, err)
		if seed == "http://example.test" {
			if err != nil || !strings.Contains(out, "Conditional GET source: run 1") || conditional != 1 || !strings.Contains(out, "1 saved") {
				t.Error("original address must revalidate the saved page")
			}
		} else if err != nil || conditional != 2 {
			t.Error("settled address must share history", err)
		}
	}
	if downloads != 2 { // The address that forwards has to be asked again.
		t.Error("a validation downloaded the page", downloads)
	}
	// Without redirects, the earlier destination is no answer.
	if err := os.WriteFile("still.json", []byte(`{"crawl":{"follow_redirects":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error {
		return run([]string{"--db", "run.db", "--config", "still.json", "crawl", "run", "http://example.test", "--revalidate", "1", "--delay", "0"})
	})
	if strings.Contains(out, "forwards to") || conditional != 2 {
		t.Error("followed a redirect against the settings", out, err)
	}
	moved = false // A site can stop forwarding.
	if err := run([]string{"--db", "run.db", "crawl", "run", "http://example.test", "--revalidate", "1", "--delay", "0"}); err == nil || !strings.Contains(err.Error(), "same site") {
		t.Error("trusted an old redirect", err)
	}
}

func TestLateWWWRedirect(t *testing.T) {
	t.Chdir(t.TempDir())
	hits := 0
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		hits++
		if hits <= 2 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		http.Redirect(w, r, "http://www.example.test/home", 301)
	})
	_, err := captureStdout(t, func() error {
		return run([]string{"--db", "run.db", "crawl", "run", "http://example.test/", "--delay", "0"})
	})
	t.Log(err)
	if err == nil || !strings.Contains(err.Error(), "http://www.example.test/home") || hits != 3 {
		t.Error("missing partner address", hits)
	}
}

func TestDeclaredSitemapMove(t *testing.T) {
	for _, host := range []string{"example.test", "other.test"} {
		t.Run(host, func(t *testing.T) {
			t.Chdir(t.TempDir())
			reads := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Host == "other.test" {
					t.Fatal("contacted an unrelated site")
				}
				switch r.URL.Path {
				case "/robots.txt":
					if r.URL.Host == "www.example.test" {
						fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: http://%s/sitemap.xml\n", host)
					} else {
						http.NotFound(w, r)
					}
				case "/":
					if r.URL.Host == "example.test" {
						http.Redirect(w, r, "http://www.example.test/", 301)
						return
					}
					fmt.Fprint(w, "<html>Home</html>")
				case "/sitemap.xml":
					reads++
					if r.URL.Host != "www.example.test" {
						t.Fatal("sitemap did not move with the seed")
					}
					fmt.Fprint(w, "<urlset><url><loc>http://www.example.test/listed</loc></url></urlset>")
				case "/listed":
					fmt.Fprint(w, "<html>Listed</html>")
				default:
					http.NotFound(w, r)
				}
			})
			out := ordinaryCLI(t, "audit", "http://example.test", "--delay", "0")
			if host == "example.test" {
				if reads != 1 || !strings.Contains(out, "2 pages saved") || strings.Contains(out, "No score") {
					t.Error("missed the declared sitemap")
				}
			} else if reads != 0 || !strings.Contains(out, "No score") {
				t.Error("followed an unrelated site")
			}
		})
	}
}

func TestRevalidateSettledOrigin(t *testing.T) {
	for _, host := range []string{"example.test", "www.example.test"} {
		t.Run(host, func(t *testing.T) {
			t.Chdir(t.TempDir())
			conditional := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				if r.URL.Scheme == "http" {
					http.Redirect(w, r, "https://"+host+"/", 301)
					return
				}
				w.Header().Set("ETag", `"page"`)
				if r.Header.Get("If-None-Match") != "" {
					conditional++
					w.WriteHeader(304)
					return
				}
				fmt.Fprint(w, "<html>Page</html>")
			})
			ordinaryCLI(t, "crawl", "run", "https://"+host+"/", "--capture-validators", "--delay", "0")
			for _, seed := range []string{"http://example.test/", "https://other.test/"} {
				err := run([]string{"--db", "run.db", "crawl", "run", seed, "--revalidate", "1", "--delay", "0"})
				if (err == nil) != (seed == "http://example.test/") || conditional != 1 {
					t.Errorf("%s: %v, %d conditional", seed, err, conditional)
				}
			}
			if err := run([]string{"--db", "run.db", "crawl", "run", "http://example.test/", "--project", "other", "--revalidate", "1", "--delay", "0"}); err == nil || conditional != 1 {
				t.Error("cross-project reuse")
			}
			ordinaryCLI(t, "crawl", "run", "https://"+host+"/", "--revalidate", "2", "--delay", "0")
		})
	}
}

func TestUnknownHostAudit(t *testing.T) {
	t.Chdir(t.TempDir())
	old, prev := http.DefaultTransport, pageTransport
	defer func() { http.DefaultTransport, pageTransport = old, prev }()
	http.DefaultTransport = seedFixture(func(*http.Request) (*http.Response, error) {
		return nil, &net.DNSError{IsNotFound: true, Err: "no such host"}
	})
	pageTransport = http.DefaultTransport
	f, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = stderr; f.Close() }()
	err = run([]string{"--db", "audit.db", "audit", "https://missing.test/", "--delay", "0"})
	log, _ := os.ReadFile("log")
	if err == nil || err.Error() != "There is no site by that name. Check the spelling, or try www.missing.test." || strings.Contains(string(log), "Check the sitemap") {
		t.Error(err, string(log))
	}
}
