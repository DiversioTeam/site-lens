package crawl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestPolicyScopeAndConnection(t *testing.T) {
	for _, raw := range []string{"file:///path", "https://name:password@example.test/", "http://10.0.0.1", "http://169.254.0.1", "http://[fc00::1]", "http://[::ffff:192.168.1.1]", "http://100.64.1.2", "http://example.test:99999"} {
		p := newRequestPolicy(seo.RuntimeConfig{})
		if err := p.checkURL(raw, true); !errors.Is(err, ErrOutOfScope) {
			t.Errorf("unexpected scope result for %q: %v", raw, err)
		}
	}
	p := newRequestPolicy(seo.RuntimeConfig{SeedURL: "http://example.test:80"})
	for _, raw := range []string{"https://www.example.test", "http://example.test:81", "http://127.0.0.1", "http://localhost/"} {
		if err := p.checkURL(raw, false); !errors.Is(err, ErrOutOfScope) {
			t.Errorf("unexpected scope result for %q: %v", raw, err)
		}
	}
	for _, raw := range []string{"http://example.test/a", "https://example.test:443/b"} {
		if err := p.checkURL(raw, false); err != nil {
			t.Errorf("expected same origin or upgrade for %q: %v", raw, err)
		}
	}
	if !publicDestination(netip.MustParseAddr("2001:4860:4860::8888")) {
		t.Fatal("public IPv6 unexpectedly denied")
	}
	// LookupNetIP handles literals without network access. No preview approval
	// in the dial context means the connection cannot reach a loopback server.
	if conn, err := policyDial(context.Background(), "tcp", "127.0.0.1:1"); !errors.Is(err, ErrOutOfScope) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("dial guard returned %v", err)
	}
}

func TestPolicyScopeCoversSitemapsAndRedirects(t *testing.T) {
	var denied, robots atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { denied.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			robots.Add(1)
			fmt.Fprint(w, "User-agent: SiteLens\nDisallow: /private\nDisallow: /llms.txt\n")
		case "/index.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/nested.xml</loc></sitemap><sitemap><loc>/ok.xml</loc></sitemap></sitemapindex>`, other.URL)
		case "/ok.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/external</loc></url><url><loc>/allowed</loc></url></urlset>`, other.URL)
		case "/offsite":
			http.Redirect(w, r, other.URL+"/secret", http.StatusFound)
		case "/redirect":
			http.Redirect(w, r, "/private", http.StatusFound)
		default:
			denied.Add(1)
		}
	}))
	defer server.Close()
	for _, external := range []bool{false, true} {
		s := NewScheduler(seo.RuntimeConfig{CrawlExternal: external, RespectRobots: true}, nil)
		if err := s.AddSitemap(server.URL + "/index.xml"); err != nil {
			t.Fatal(err)
		}
		if got := s.PendingURLs(); !reflect.DeepEqual(got, []string{server.URL + "/allowed"}) {
			t.Fatalf("admitted URLs: %v", got)
		}
		for _, path := range []string{"/nested.xml", "/external"} {
			if s.SkippedURLs()[other.URL+path] != "scope" {
				t.Errorf("missing scope evidence for %q", path)
			}
		}
		if err := s.AddSitemap(other.URL + "/offsite.xml"); !errors.Is(err, ErrOutOfScope) {
			t.Fatalf("unapproved explicit sitemap: %v", err)
		}
		for path, want := range map[string]error{"/offsite": ErrOutOfScope, "/redirect": errRobotsDenied, "/private": errRobotsDenied} {
			if err := s.AddSitemap(server.URL + path); !errors.Is(err, want) {
				t.Errorf("sitemap %s: %v, want %v", path, err, want)
			}
			client := http.Client{Transport: s.PageTransport(nil)}
			if response, err := client.Get(server.URL + path); !errors.Is(err, want) {
				if response != nil {
					response.Body.Close()
				}
				t.Errorf("page %s: %v, want %v", path, err, want)
			}
		}
		check, err := s.CheckSiteAIReadiness(context.Background(), server.URL)
		if err != nil || check.LLMSTxtStatus != 0 {
			t.Fatalf("blocked guide %+v %v", check, err)
		}
	}
	if denied.Load() != 0 || robots.Load() != 2 {
		t.Fatalf("forbidden hits %d, robots hits %d", denied.Load(), robots.Load())
	}
}

func TestPolicyBudgetIncludesAuxiliaryRedirectsAndRetries(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/robots.txt":
			http.NotFound(w, r)
		case "/index":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/final":
			fmt.Fprint(w, "<urlset/>")
		case "/retry":
			w.WriteHeader(503)
		default:
			fmt.Fprint(w, "unexpected")
		}
	}))
	defer server.Close()
	for _, cfg := range []seo.RuntimeConfig{
		{MaxRequests: 3, RespectRobots: true},
		{MaxRequestsPerOrigin: 3, RespectRobots: true},
	} {
		hits.Store(0)
		s := NewScheduler(cfg, nil)
		if err := s.AddSeed(server.URL+"/page", 0); err != nil {
			t.Fatal(err)
		}
		if err := s.AddSitemap(server.URL + "/index"); err != nil {
			t.Fatal(err)
		}
		raw, norm, _, err := s.Next(context.Background())
		if !errors.Is(err, ErrRequestBudget) || raw == "" || raw != norm {
			t.Fatalf("budget result %q %q %v", raw, norm, err)
		}
		check, err := s.CheckSiteAIReadiness(context.Background(), server.URL)
		if err != nil || check.LLMSTxtStatus != 0 {
			t.Fatalf("guide after budget %+v %v", check, err)
		}
		if hits.Load() != 3 {
			t.Errorf("expected exactly three requests, got %d", hits.Load())
		}
	}
	hits.Store(0)
	s := NewScheduler(seo.RuntimeConfig{MaxRequests: 1, SeedURL: server.URL}, nil)
	client := http.Client{Transport: s.PageTransport(nil)}
	resp, err := client.Get(server.URL + "/retry")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := client.Get(server.URL + "/retry"); !errors.Is(err, ErrRequestBudget) {
		t.Fatalf("repeat request got %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("expected one attempt, got %d", hits.Load())
	}
}

func TestPolicyByteAndDeadlineBudget(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, "<urlset/>")
	}))
	defer server.Close()
	s := NewScheduler(seo.RuntimeConfig{MaxBytes: 10}, nil)
	if err := s.AddSitemap(server.URL + "/a"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSitemap(server.URL + "/b"); !errors.Is(err, ErrRequestBudget) {
		t.Fatalf("combined bytes: %v", err)
	}
	if err := s.AddSitemap(server.URL + "/c"); !errors.Is(err, ErrRequestBudget) {
		t.Fatalf("exhausted bytes: %v", err)
	}
	s = NewScheduler(seo.RuntimeConfig{}, nil)
	s.policy.deadline = time.Unix(0, 0)
	if err := s.AddSitemap(server.URL + "/d"); !errors.Is(err, ErrRequestBudget) {
		t.Fatalf("expired: %v", err)
	}
	if hits.Load() != 2 {
		t.Errorf("expected two network hits, got %d", hits.Load())
	}
}

func TestPolicyUnreachableRobots(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{
		{503, "rate_limited"}, {429, "rate_limited"}, {0, "timeout"},
	} {
		t.Run(tc.reason+fmt.Sprint(tc.status), func(t *testing.T) {
			const seed = "https://example.test/guide?token=private"
			s := NewScheduler(seo.RuntimeConfig{RespectRobots: true}, nil)
			hits := 0
			s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				hits++
				if r.URL.Path != "/robots.txt" {
					t.Fatalf("unexpected fetch of %s", r.URL.Path)
				}
				if tc.status == 0 {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": []string{"123"}}, Body: http.NoBody}, nil
			}))
			if err := s.AddSeed(seed, 0); err != nil {
				t.Fatal(err)
			}
			if raw, _, _, err := s.Next(context.Background()); !errors.Is(err, ErrRobotsUnavailable) || raw != seed {
				t.Fatalf("admission %v %v", raw, err)
			}
			check, err := s.CheckSiteAIReadiness(context.Background(), seed)
			if err != nil || check.RobotsStatus != tc.status || len(check.Crawlers) == 0 {
				t.Fatalf("snapshot %+v %v", check, err)
			}
			for _, decision := range check.Crawlers {
				if decision.Allowed || !decision.Unknown || decision.Reason != tc.reason {
					t.Errorf("policy %+v", decision)
				}
			}
			if hits != 1 {
				t.Fatalf("unavailable policy fetched %d times", hits)
			}
			if tc.status == 429 && s.robots.rules[check.BaseURL].maxAge != 123*time.Second {
				t.Error("Retry-After not applied")
			}
			data, _ := json.Marshal(check)
			if strings.Contains(string(data), "private") {
				t.Fatal("snapshot contains unredacted query")
			}
		})
	}
}

// RFC 9309, 2.3.1.3: a 4xx answer means that there are no rules. File hosts
// answer 403 for a file that does not exist.
func TestRobotsClientErrorsMeanNoRules(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 410, 418, 451} {
		c := newRobotsCache("SiteLens/1.0")
		c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody}, nil
		})
		if err := c.authorize(context.Background(), "https://example.test/page", false); err != nil {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
}

// RFC 9309, 2.5: at least 500 KiB must be read. What comes later may be ignored,
// and a page of rules with one wrong letter still has rules.
func TestRobotsLongAndMistypedFiles(t *testing.T) {
	filler := strings.Repeat("# nothing here, only a long line of words to fill the file\n", 12_000)
	for name, body := range map[string]string{
		"long":        "User-agent: *\nDisallow: /private\n" + filler + "Disallow: /late\n",
		"one letter":  "# caf\xe9\nUser-agent: *\nDisallow: /private\n",
		"byte order":  "\ufeffUser-agent: *\r\nDisallow: /private\r\n",
		"cut in half": "User-agent: *\nDisallow: /private\n" + strings.Repeat("a", defaultRobotsMaxSize),
	} {
		t.Run(name, func(t *testing.T) {
			c := newRobotsCache("SiteLens/1.0")
			c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			if err := c.authorize(context.Background(), "https://example.test/open", false); err != nil {
				t.Errorf("open page: %v", err)
			}
			if err := c.authorize(context.Background(), "https://example.test/private/a", false); !errors.Is(err, errRobotsDenied) {
				t.Errorf("private page: %v", err)
			}
		})
	}
}

func TestPolicyExpiredCacheAndCancellation(t *testing.T) {
	now := time.Unix(10, 0)
	var hits int
	c := newRobotsCache()
	c.now = func() time.Time { return now }
	c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits++
		if hits == 1 {
			return &http.Response{StatusCode: 200, Header: http.Header{"Cache-Control": []string{"public, max-age=5"}}, Body: io.NopCloser(strings.NewReader("User-agent: *\nAllow: /"))}, nil
		}
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})
	if !c.IsAllowed("https://example.test/", "SiteLens") {
		t.Fatal("fresh policy should allow")
	}
	now = now.Add(6 * time.Second)
	if c.IsAllowed("https://example.test/", "SiteLens") || hits != 2 {
		t.Fatal("expired policy remained in use")
	}
	if retryAfter("7200", now) != 2*time.Hour || retryAfter("99999999999999", now) != maxRetryAfter || retryAfter(now.Add(10*time.Second).UTC().Format(http.TimeFormat), now) != 10*time.Second {
		t.Fatal("Retry-After bounds")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitForRequest(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting after cancel: %v", err)
	}
	if err := NewScheduler(seo.RuntimeConfig{}, nil).AddSitemapContext(ctx, "https://example.test/sitemap.xml"); !errors.Is(err, context.Canceled) {
		t.Errorf("sitemap cancellation: %v", err)
	}
}

func TestPolicyMatchesEscapedTargetAndRedactsQuery(t *testing.T) {
	rules := parseRobotsTxt([]byte("User-agent: SiteLens\rDisallow: /caf%C3%A9\rDisallow: /ab\rDisallow: /private%2fpart\rUser-agent: sitelens\rAllow: /ab$\rUser-agent: Lens\rDisallow: /public"), time.Time{})
	for path, want := range map[string]bool{"/caf%c3%a9": false, "/café": false, "/a%62/c": false, "/ab": true, "/public": true, "/private%2Fpart": false, "/private/part": true, "/robots.txt": true} {
		if got := rules.isAllowed(path, "SiteLens/1.0"); got != want {
			t.Errorf("%q allowed=%v", path, got)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: OAI-SearchBot\nDisallow: /guide?token=private\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	check, err := CheckSiteAIReadiness(context.Background(), server.URL+"/guide?token=private", nil)
	if err != nil {
		t.Fatal(err)
	}
	first := check.Crawlers[0]
	if first.Unknown || first.Allowed || first.MatchedRule != "/guide?[redacted]" || first.Target != first.MatchedRule {
		t.Errorf("path decision %+v", first)
	}
	data, _ := json.Marshal(check)
	if strings.Contains(string(data), "private") {
		t.Fatal("unredacted policy evidence")
	}
}

func TestOrchestratorEnforcesPolicyOnEveryHop(t *testing.T) {
	const robots = "User-agent: *\nDisallow: /restricted\n"
	var blocked, initial, policy atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { blocked.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			policy.Add(1)
			fmt.Fprint(w, robots)
		case "/outside":
			initial.Add(1)
			http.Redirect(w, r, other.URL+"/unauthorized", http.StatusMovedPermanently)
		case "/denied":
			initial.Add(1)
			http.Redirect(w, r, "/restricted", http.StatusMovedPermanently)
		case "/hop":
			initial.Add(1)
			http.Redirect(w, r, "/past-budget", http.StatusMovedPermanently)
		case "/large":
			initial.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body>Too much data</body></html>")
		default:
			blocked.Add(1)
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		path        string
		requests    int
		bytes       int64
		want        seo.AttemptStatus
		disposition string
	}{
		{"/outside", 0, 0, seo.AttemptOutOfScope, "scope"},
		{"/denied", 0, 0, seo.AttemptRobotsDenied, "blocked"},
		{"/hop", 2, 0, seo.AttemptBudgetExceeded, "budget"},
		{"/large", 0, int64(len(robots) + 8), seo.AttemptBudgetExceeded, "budget"},
	} {
		t.Run(tc.path[1:], func(t *testing.T) {
			blocked.Store(0)
			initial.Store(0)
			policy.Store(0)
			cfg := seo.RuntimeConfig{MaxURLs: 1, MaxRequests: tc.requests, MaxBytes: tc.bytes, RespectRobots: true, FollowRedirects: true}
			s := NewScheduler(cfg, nil)
			seed := server.URL + tc.path
			if err := s.AddSeed(seed, 0); err != nil {
				t.Fatal(err)
			}
			store := newTestStore()
			o := NewOrchestrator(OrchestratorConfig{Scheduler: s, Config: cfg, Fetcher: NewFetcher(DefaultFetcherConfig()), Store: store})
			stats, err := o.Run(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if stats.SavedPages != 0 || len(store.attempts) != 1 || store.attempts[0].ErrorType != string(tc.want) {
				t.Fatalf("unexpected attempts %+v stats %+v", store.attempts, stats)
			}
			if got := store.coverage.Dispositions[seed]; got != tc.disposition || tc.disposition == "budget" && stats.CompletionReason != "budget" {
				t.Fatalf("unexpected coverage %+v", store.coverage)
			}
			if policy.Load() != 1 || initial.Load() != 1 || blocked.Load() != 0 {
				t.Fatalf("robots=%d initial=%d forbidden=%d", policy.Load(), initial.Load(), blocked.Load())
			}
		})
	}
}

func TestPolicyUserAgentConsistentAcrossResources(t *testing.T) {
	const agent = "ExampleCrawler/1.0"
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.UserAgent() != agent {
			t.Errorf("%s: got agent %s", r.URL.Path, r.UserAgent())
		}
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /\nUser-agent: ExampleCrawler\nAllow: /\n")
		case "/sitemap.xml":
			fmt.Fprint(w, "<urlset/>")
		case "/llms.txt":
			fmt.Fprint(w, "# Example")
		case "/page":
			fmt.Fprint(w, "OK")
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: true, UserAgent: agent}, nil)
	if err := s.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckSiteAIReadiness(context.Background(), server.URL); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Transport: s.PageTransport(nil)}
	resp, err := client.Get(server.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if hits.Load() != 4 {
		t.Errorf("expected four requests, got %d", hits.Load())
	}
}

func TestOneRevalidationPerPageRequest(t *testing.T) {
	var policyHits, pageHits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
			// A changed rule on the second request must take effect immediately.
			if policyHits.Add(1) == 1 {
				fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			} else {
				fmt.Fprint(w, "User-agent: *\nDisallow: /second\n")
			}
			return
		}
		pageHits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>Example</html>")
	}))
	defer site.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 2, RespectRobots: true, MaxRequests: 3}
	sched := NewScheduler(cfg, nil)
	for _, path := range []string{"/first", "/second"} {
		if err := sched.AddSeed(site.URL+path, 0); err != nil {
			t.Fatal(err)
		}
	}
	store := newTestStore()
	o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: sched, Fetcher: NewFetcher(DefaultFetcherConfig()), Store: store})
	stats, err := o.Run(t.Context(), 1)
	if err != nil || stats.Attempted != 2 || stats.SavedPages != 1 || policyHits.Load() != 2 || pageHits.Load() != 1 || store.coverage.Dispositions[site.URL+"/second"] != "blocked" {
		t.Fatalf("revalidation: %v stats=%+v policies=%d pages=%d coverage=%+v", err, stats, policyHits.Load(), pageHits.Load(), store.coverage)
	}
}

func TestLocalPreviewNames(t *testing.T) {
	if !loopbackHost("preview.a.LOCALHOST.") || loopbackHost("badlocalhost") {
		t.Fatal("wrong preview scope")
	}
	p := newRequestPolicy(seo.RuntimeConfig{SeedURL: "http://a.localhost/", CrawlExternal: true})
	if p.checkURL("http://b.localhost/", false) == nil {
		t.Fatal("another local origin allowed")
	}
	_, err := policyDial(context.Background(), "tcp", "127.0.0.1:1")
	if !errors.Is(err, ErrOutOfScope) || !strings.Contains(err.Error(), "localhost") {
		t.Fatal(err)
	}
}
