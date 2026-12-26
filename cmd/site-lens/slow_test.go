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
		recovered := false
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				fmt.Fprint(w, `<html><a href="/a">First</a><a href="/b">Second</a><a href="/c">Third</a></html>`)
			case "/a", "/b", "/c":
				hits++
				if recovered {
					fmt.Fprint(w, "<html>Recovered</html>")
					return
				}
				w.Header().Set("Retry-After", "45")
				w.WriteHeader(429)
			default:
				http.NotFound(w, r)
			}
		})
		start := time.Now()
		out := ordinaryCLI(t, "audit", "https://site.test/", "--out", "review", "--delay", "0")
		if hits != 4 || time.Since(start) < 90*time.Second || time.Since(start) > 200*time.Second || !strings.Contains(out, "429") || !strings.Contains(out, "crawl resume") {
			t.Error(hits, time.Since(start), out)
		}
		status := ordinaryCLI(t, "crawl", "status", "--run", "1")
		if !strings.Contains(status, "1 of 100 read, 1 saved, 2 asked us to come later, 1 waiting") {
			t.Error(status)
		}
		for file, words := range map[string][]string{"report.json": {`"read": 1`, `"attempted": 3`, `"failed_attempts": 2`, `"waiting": 1`}, "stakeholder.html": {"failed</span><strong>0", "read later</span><strong>2", "reviewed</span><strong>1"}} {
			b, err := os.ReadFile("review/" + file)
			for _, word := range words {
				if err != nil || !strings.Contains(string(b), word) {
					t.Error(err, word)
				}
			}
		}
		recovered = true
		interruptRun(t)
		out = ordinaryCLI(t, "crawl", "resume", "--run", "1")
		if hits != 5 || !strings.Contains(out, "2 read, 2 pages saved, 0 failed, 0 waiting. 2 asked us to come later.") {
			t.Error(out, hits)
		}
		checkAuditReport(t, "review/stakeholder.html", out, false)
	})
}

func TestInterruptSlowAudit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		stop := interruptRun(t)
		first := true
		hits := 0

		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				hits++
				fmt.Fprint(w, `<html><a href="/next">Next</a></html>`)
			case "/next":
				if first {
					first = false
					time.AfterFunc(2*time.Second, stop)
					w.Header().Set("Retry-After", "45")
					w.WriteHeader(429)
					return
				}
				fmt.Fprint(w, "<html>Next</html>")
			default:
				http.NotFound(w, r)
			}
		})
		start := time.Now()
		out := ordinaryCLI(t, "audit", "https://site.test/", "--delay", "0")
		if time.Since(start) > 3*time.Second || !strings.Contains(out, "crawl resume") {
			t.Fatal(out)
		}
		path := strings.Split(strings.TrimSpace(out), "\n")
		last := path[len(path)-1]
		checkAuditReport(t, last, out, true)
		interruptRun(t)
		out = ordinaryCLI(t, "crawl", "resume", "--run", "1")
		if hits != 1 || time.Since(start) < 45*time.Second || !strings.HasPrefix(out, "Resuming run 1 for https://site.test/") {
			t.Error(out, hits, time.Since(start))
		}
		checkAuditReport(t, last, out, false)
	})
}

func TestAuditRateLimitedRobots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		hits := 0
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/robots.txt" {
				t.Error("sent a page request", r.URL)
			}
			hits++
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(429)
		})
		start := time.Now()
		err := run([]string{"--db", "run.db", "audit", "https://site.test/", "--delay", "0"})
		if hits != 2 || time.Since(start) < 45*time.Second || err == nil || !strings.Contains(err.Error(), "Try again later") {
			t.Error(hits, time.Since(start), err)
		}
		status := ordinaryCLI(t, "crawl", "status", "--run", "1")
		if !strings.Contains(status, "0 of 100 read, 0 saved") {
			t.Error(status)
		}
	})
}
func TestDeferredAudit(t *testing.T) {
	for _, code := range []int{429, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				os.WriteFile("cfg", []byte(`{"crawl":{"retries":0}}`), 0600)
				hits := 0
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/":
						fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a></html>`)
					case "/a":
						w.Header().Set("Retry-After", "61")
						w.WriteHeader(code)
					case "/b":
						hits++
						fmt.Fprint(w, "<html>Read</html>")
					default:
						http.NotFound(w, r)
					}
				})
				out := ordinaryCLI(t, "--config", "cfg", "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
				if !strings.Contains(out, "Resume after 2000-01-01 00:01:01 UTC") || hits != 0 {
					t.Error(out, hits)
				}
				interruptRun(t)
				early := ordinaryCLI(t, "--config", "cfg", "crawl", "resume", "--run", "1")
				if !strings.Contains(early, "Resume after") || hits != 0 {
					t.Error(early, hits)
				}
				time.Sleep(62 * time.Second)
				interruptRun(t)
				out = ordinaryCLI(t, "--config", "cfg", "crawl", "resume", "--run", "1")
				if hits != 1 {
					t.Error(out)
				}
				checkAuditReport(t, "rep/stakeholder.html", out, false)
			})
		})
	}
}
func TestLastRefusals(t *testing.T) {
	for _, limit := range []string{"3", "100"} {
		t.Run(limit, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/":
						fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a>`)
						if limit == "3" {
							fmt.Fprint(w, `<a href="/c">C</a>`)
						}
					case "/a", "/b":
						w.WriteHeader(429)
					default:
						http.NotFound(w, r)
					}
				})
				out := ordinaryCLI(t, "audit", "https://site.test", "--max-urls", limit, "--no-sitemaps", "--delay", "0", "--out", "rep")
				if !strings.Contains(out, "site limited requests") || strings.Contains(out, "Resume with") {
					t.Error(out)
				}
				checkAuditReport(t, "rep/stakeholder.html", out, false)
			})
		})
	}
}
func TestShortRobotsRefusal(t *testing.T) {
	for _, flag := range []bool{true, false} {
		t.Run(fmt.Sprint(flag), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				hits := 0
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/robots.txt" {
						t.Fatal(r.URL)
					}
					hits++
					w.WriteHeader(429)
				})
				args := []string{"--db", "run.db", "audit", "http://127.0.0.1:9876", "--delay", "0"}
				if flag {
					args = append(args, "--no-sitemaps")
				}
				err := run(args)
				out := ordinaryCLI(t, "crawl", "status", "--run", "1")
				if hits != 2 || err == nil || !strings.Contains(err.Error(), "Try again later") || !strings.Contains(out, "1 failed, 0 waiting") {
					t.Error(hits, err, out)
				}
			})
		})
	}
}
func TestServiceWait(t *testing.T) {
	for _, where := range []string{"/robots.txt", "/a", "/map.xml"} {
		t.Run(where, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				t.Chdir(t.TempDir())
				interruptRun(t)
				var limited time.Time
				hits := 0
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					if !limited.IsZero() && time.Since(limited) < 4*time.Second {
						t.Errorf("too early %s %s", r.URL, time.Since(limited))
					}
					if r.URL.Path == where {
						hits++
						if hits == 1 || where == "/a" {
							limited = time.Now()
							w.Header().Set("Retry-After", "4")
							w.WriteHeader(503)
							return
						}
					}
					switch r.URL.Path {
					case "/robots.txt":
						fmt.Fprint(w, "User-agent: *\nAllow: /\nSitemap: https://site.test/map.xml\n")
					case "/map.xml":
						fmt.Fprint(w, "<urlset></urlset>")
					case "/":
						fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a></html>`)
					case "/a", "/b":
						fmt.Fprint(w, "<html>Page</html>")
					default:
						http.NotFound(w, r)
					}
				})
				out := ordinaryCLI(t, "audit", "https://site.test", "--delay", "0", "--out", "rep")
				raw, _ := os.ReadFile("rep/report.json")
				if hits == 0 || where == "/robots.txt" && hits != 2 || where == "/a" && (!strings.Contains(out, "Try again later") || strings.Contains(string(raw), "broken_internal_link")) {
					t.Error(hits, out)
				}
			})
		})
	}
}
func TestLeftOutByLimit(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a><a href="/c">C</a></html>`)
			return
		}
		http.NotFound(w, r)
	})
	os.WriteFile("cfg", []byte(`{"crawl":{"max_requests":10,"max_requests_per_origin":2,"retries":0}}`), 0600)
	out := ordinaryCLI(t, "--config", "cfg", "audit", "http://127.0.0.1:9876", "--no-sitemaps", "--out", "rep", "--delay", "0")
	status := ordinaryCLI(t, "crawl", "status", "--run", "1")
	page, _ := os.ReadFile("rep/stakeholder.html")
	for _, s := range []string{out, status, string(page)} {
		if !strings.Contains(s, "3 addresses left out because of the limit") || strings.Contains(s, "3 waiting") {
			t.Error("wrong limit count")
		}
	}
}

func TestLongWaitAtRequestLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		if err := os.WriteFile("cfg", []byte(`{"crawl":{"max_requests":3,"max_requests_per_origin":3,"retries":1}}`), 0600); err != nil {
			t.Fatal(err)
		}
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/robots.txt":
				http.NotFound(w, r)
			case "/":
				fmt.Fprint(w, `<html><a href="/a">A</a><a href="/b">B</a></html>`)
			case "/a":
				w.Header().Set("Retry-After", "61")
				w.WriteHeader(503)
			default:
				t.Error("over limit", r.URL)
			}
		})
		out := ordinaryCLI(t, "--config", "cfg", "audit", "http://127.0.0.1:9876", "--no-sitemaps", "--delay", "0", "--out", "rep")
		if strings.Contains(out, "Resume") || !strings.Contains(out, "1 address left out because of the limit") || !strings.Contains(out, "Try again later") || !strings.Contains(out, "0 waiting") {
			t.Error(out)
		}
		checkAuditReport(t, "rep/stakeholder.html", out, false)
	})
}

// An error after a refusal earns no further tries.
func TestAuditTriesARefusedAddressOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		hits := 0
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				fmt.Fprint(w, `<html><a href="/a">A</a></html>`)
			case "/a":
				hits++
				w.WriteHeader(map[bool]int{true: 429, false: 500}[hits == 1])
			default:
				http.NotFound(w, r)
			}
		})
		ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
		if hits != 2 {
			t.Error(hits)
		}
	})
}

// A site with many small sitemaps must not cost more requests than its sample.
func TestAuditReadsFewSitemapsAndNamesTheTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Chdir(t.TempDir())
		interruptRun(t)
		maps := 0
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/robots.txt":
				fmt.Fprint(w, "User-agent: *\nCrawl-delay: 10\nSitemap: https://site.test/sitemap.xml\n")
			case r.URL.Path == "/sitemap.xml":
				fmt.Fprint(w, "<sitemapindex>")
				for i := range 90 {
					fmt.Fprintf(w, "<sitemap><loc>https://site.test/map/%d.xml</loc></sitemap>", i)
				}
				fmt.Fprint(w, "</sitemapindex>")
			case strings.HasSuffix(r.URL.Path, ".xml"):
				maps++
				fmt.Fprint(w, "<urlset>")
				for i := range 5 {
					fmt.Fprintf(w, "<url><loc>https://site.test%s/%d</loc></url>", strings.TrimSuffix(r.URL.Path, ".xml"), i)
				}
				fmt.Fprint(w, "</urlset>")
			default:
				fmt.Fprint(w, "<html><title>Page</title><p>Text</p></html>")
			}
		})
		out := ordinaryCLI(t, "audit", "https://site.test", "--max-urls", "3", "--delay", "0", "--out", "rep")
		if maps > 20 || !strings.Contains(out, "That takes at least 16 minutes.") {
			t.Error(maps, out)
		}
	})
}

// Files named one by one count like files in an index. Repeated addresses do not.
func TestAuditSitemapSamples(t *testing.T) {
	for name, tc := range map[string]struct {
		direct, repeat bool
		maps           int
	}{"direct": {true, false, 20}, "repeated": {false, true, 40}} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			maps := 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				var i int
				fmt.Sscanf(r.URL.Path, "/map%d.xml", &i)
				switch {
				case r.URL.Path == "/robots.txt" && tc.direct:
					for i := range 40 {
						fmt.Fprintf(w, "Sitemap: https://site.test/map%d.xml\n", i)
					}
				case r.URL.Path == "/robots.txt":
					fmt.Fprint(w, "Sitemap: https://site.test/index.xml\n")
				case r.URL.Path == "/index.xml":
					fmt.Fprint(w, "<sitemapindex>")
					for i := range 40 {
						fmt.Fprintf(w, "<sitemap><loc>https://site.test/map%d.xml</loc></sitemap>", i)
					}
					fmt.Fprint(w, "</sitemapindex>")
				case strings.HasPrefix(r.URL.Path, "/map"):
					maps++
					if tc.repeat && i < 30 {
						i = 0
					}
					fmt.Fprintf(w, "<urlset><url><loc>https://site.test/p%d</loc></url></urlset>", i)
				default:
					fmt.Fprint(w, "<html><title>Page</title><p>Text</p></html>")
				}
			})
			out := ordinaryCLI(t, "audit", "https://site.test", "--max-urls", "3", "--delay", "0", "--out", "rep")
			if maps != tc.maps || !strings.Contains(out, "3 read") {
				t.Error(maps, out)
			}
		})
	}
}

func TestAuditForwardsToAnotherSite(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><title>Page</title><p>Text</p><a href="/plan.pdf?v=1">Plan</a><a href="/plain">Plain</a><a href="/gone">Gone</a>`)
		case "/plan.pdf":
			http.Redirect(w, r, "https://files.test/plan.pdf", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://site.test/plain", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
	out := ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	// The move to plain HTTP and the missing page are faults of the site.
	if !strings.Contains(out, "2 failed, 0 waiting. 1 on another site.") {
		t.Error(out)
	}
}
