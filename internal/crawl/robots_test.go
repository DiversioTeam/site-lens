package crawl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRobots_IsAllowedAllowDisallowAndWildcard(t *testing.T) {
	var robotsFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, "ok")
			return
		}
		atomic.AddInt32(&robotsFetches, 1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, `# comments and blank lines are ignored
User-agent: *
Disallow: /private

Allow: /private/public
Disallow: /*.pdf$
`)
	}))
	defer server.Close()

	cache := newRobotsCache("SiteLens/1.0")

	checks := []struct {
		path    string
		allowed bool
	}{
		{path: "/", allowed: true},
		{path: "/private/secret", allowed: false},
		{path: "/private/public/page", allowed: true},
		{path: "/files/report.pdf", allowed: false},
	}
	for _, tc := range checks {
		t.Run(tc.path, func(t *testing.T) {
			got := cache.IsAllowed(server.URL+tc.path, "SiteLens/1.0")
			if got != tc.allowed {
				t.Fatalf("IsAllowed(%s) = %v, want %v", tc.path, got, tc.allowed)
			}
		})
	}

	if got := atomic.LoadInt32(&robotsFetches); got != 1 {
		t.Fatalf("robots.txt fetches = %d, want 1", got)
	}
}

func TestRobots_MissingRobotsFailOpenAndCached(t *testing.T) {
	var robotsFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			atomic.AddInt32(&robotsFetches, 1)
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cache := newRobotsCache("SiteLens/1.0")
	for i := 0; i < 2; i++ {
		if !cache.IsAllowed(server.URL+"/private/secret", "SiteLens/1.0") {
			t.Fatal("missing robots.txt should fail open")
		}
	}

	if got := atomic.LoadInt32(&robotsFetches); got != 1 {
		t.Fatalf("robots.txt fetches = %d, want 1", got)
	}
}

func TestRobots_FetchErrorDefersAndCaches(t *testing.T) {
	var robotsFetches int32
	cache := newRobotsCache("SiteLens/1.0")
	cache.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		atomic.AddInt32(&robotsFetches, 1)
		return nil, errors.New("boom")
	})}

	for i := 0; i < 2; i++ {
		if cache.IsAllowed("http://example.test/private/secret", "SiteLens/1.0") {
			t.Fatal("unreachable policy must defer fetching")
		}
	}

	if got := atomic.LoadInt32(&robotsFetches); got != 1 {
		t.Fatalf("robots.txt fetches = %d, want 1", got)
	}
}

func TestRobots_CrawlDelay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, `User-agent: *
Crawl-delay: 0.05
`)
	}))
	defer server.Close()

	now := time.Unix(100, 0)
	cache := newRobotsCache("SiteLens/1.0")
	cache.now = func() time.Time { return now }

	if got := cache.WaitUntil(server.URL + "/first"); got != 0 {
		t.Fatalf("first WaitUntil = %v, want 0", got)
	}

	now = now.Add(20 * time.Millisecond)
	if got := cache.WaitUntil(server.URL + "/second"); got != 30*time.Millisecond {
		t.Fatalf("second WaitUntil = %v, want 30ms", got)
	}

	now = now.Add(100 * time.Millisecond)
	if got := cache.WaitUntil(server.URL + "/third"); got != 0 {
		t.Fatalf("third WaitUntil after delay elapsed = %v, want 0", got)
	}
}

func TestRobots_TTLExpiryRefetches(t *testing.T) {
	var robotsFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fetch := atomic.AddInt32(&robotsFetches, 1)
		if fetch == 1 {
			fmt.Fprint(w, `User-agent: *
Disallow: /blocked
`)
			return
		}
		fmt.Fprint(w, `User-agent: *
Allow: /
`)
	}))
	defer server.Close()

	now := time.Unix(200, 0)
	cache := newRobotsCache("SiteLens/1.0")
	cache.ttl = time.Second
	cache.now = func() time.Time { return now }

	if cache.IsAllowed(server.URL+"/blocked", "SiteLens/1.0") {
		t.Fatal("/blocked should be disallowed by first robots.txt")
	}
	if cache.IsAllowed(server.URL+"/blocked", "SiteLens/1.0") {
		t.Fatal("/blocked should still be disallowed before TTL expiry")
	}
	if got := atomic.LoadInt32(&robotsFetches); got != 1 {
		t.Fatalf("robots.txt fetches before expiry = %d, want 1", got)
	}

	now = now.Add(2 * time.Second)
	if !cache.IsAllowed(server.URL+"/blocked", "SiteLens/1.0") {
		t.Fatal("/blocked should be allowed after TTL-triggered refetch")
	}
	if got := atomic.LoadInt32(&robotsFetches); got != 2 {
		t.Fatalf("robots.txt fetches after expiry = %d, want 2", got)
	}
}

func TestRobots_UnknownDirectiveDoesNotTerminateGroup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, `User-agent: *
Sitemap: https://example.test/sitemap.xml

User-agent: SiteLens
Disallow: /seo-only
`)
	}))
	defer server.Close()

	cache := newRobotsCache("SiteLens/1.0")
	if cache.IsAllowed(server.URL+"/seo-only", "OtherBot/1.0") {
		t.Fatal("ignored Sitemap directive must not terminate the wildcard group")
	}
	if cache.IsAllowed(server.URL+"/seo-only", "SiteLens/1.0") {
		t.Fatal("SiteLens-specific disallow should still be honored")
	}
}

func TestRobots_UserAgentSpecificOverridesWildcard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, `User-agent: *
Disallow: /shared
Crawl-delay: 10

User-agent: SiteLens
Allow: /shared
Disallow: /seo-only
Crawl-delay: 0.2
`)
	}))
	defer server.Close()

	now := time.Unix(300, 0)
	cache := newRobotsCache("SiteLens/1.0 (Site Lens)")
	cache.now = func() time.Time { return now }

	if !cache.IsAllowed(server.URL+"/shared", "SiteLens/1.0 (Site Lens)") {
		t.Fatal("specific SiteLens group should override wildcard disallow")
	}
	if cache.IsAllowed(server.URL+"/seo-only", "SiteLens/1.0 (Site Lens)") {
		t.Fatal("specific SiteLens disallow should be honored")
	}
	if cache.IsAllowed(server.URL+"/shared", "OtherBot/1.0") {
		t.Fatal("OtherBot should use wildcard disallow")
	}

	if got := cache.WaitUntil(server.URL + "/first"); got != 0 {
		t.Fatalf("first WaitUntil = %v, want 0", got)
	}
	now = now.Add(50 * time.Millisecond)
	if got := cache.WaitUntil(server.URL + "/second"); got != 150*time.Millisecond {
		t.Fatalf("specific crawl delay WaitUntil = %v, want 150ms", got)
	}
}

func TestScheduler_SkipsTooDeepURLBeforeRobotsFetch(t *testing.T) {
	var robotsFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			atomic.AddInt32(&robotsFetches, 1)
			fmt.Fprint(w, "User-agent: *\nDisallow: /\n")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cfg := seo.RuntimeConfig{
		MaxDepth:      1,
		UserAgent:     "SiteLens/1.0",
		RespectRobots: true,
	}
	scheduler := NewScheduler(cfg, nil)
	scheduler.SetIdleTimeout(10 * time.Millisecond)
	if err := scheduler.AddSeed(server.URL+"/too-deep", 2); err != nil {
		t.Fatalf("AddSeed: %v", err)
	}

	_, _, _, err := scheduler.Next(context.Background())
	if !errors.Is(err, ErrQueueDrained) {
		t.Fatalf("Next error = %v, want ErrQueueDrained", err)
	}
	if got := atomic.LoadInt32(&robotsFetches); got != 0 {
		t.Fatalf("robots.txt fetches = %d, want 0 for too-deep URL", got)
	}
}

func TestRobots_DeniedURLRecordedByOrchestrator(t *testing.T) {
	var secretHits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, `User-agent: *
Disallow: /secret
`)
		case "/secret":
			atomic.AddInt32(&secretHits, 1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body>secret</body></html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cfg := seo.RuntimeConfig{
		MaxDepth:        1,
		MaxURLs:         10,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "SiteLens/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   true,
		Concurrency:     1,
	}

	store := newTestStore()
	scheduler := NewScheduler(cfg, nil)
	scheduler.SetIdleTimeout(10 * time.Millisecond)
	if err := scheduler.AddSeed(server.URL+"/secret", 0); err != nil {
		t.Fatalf("AddSeed: %v", err)
	}

	fetcher := NewFetcher(FetcherConfig{
		Timeout:   time.Second,
		Retries:   0,
		UserAgent: cfg.UserAgent,
	})
	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: scheduler,
		Fetcher:   fetcher,
		Store:     store,
	})

	if _, err := orch.Run(context.Background(), 1); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := atomic.LoadInt32(&secretHits); got != 0 {
		t.Fatalf("secret endpoint hits = %d, want 0", got)
	}
	if len(store.attempts) != 1 {
		t.Fatalf("attempts = %d, want 1", len(store.attempts))
	}
	lastMetrics := store.lastMetrics()
	if lastMetrics == nil {
		t.Fatal("expected final metrics")
	}
	if lastMetrics.Attempted != 1 {
		t.Fatalf("metrics.Attempted = %d, want 1", lastMetrics.Attempted)
	}
	if lastMetrics.FailedAttempts != 1 {
		t.Fatalf("metrics.FailedAttempts = %d, want 1", lastMetrics.FailedAttempts)
	}

	attempt := store.attempts[0]
	if attempt.ErrorType != string(seo.AttemptRobotsDenied) {
		t.Fatalf("attempt.ErrorType = %q, want %q", attempt.ErrorType, seo.AttemptRobotsDenied)
	}
	if attempt.RobotsAllowed == nil || *attempt.RobotsAllowed {
		t.Fatalf("attempt.RobotsAllowed = %v, want false", attempt.RobotsAllowed)
	}
	if attempt.StatusCode != nil {
		t.Fatalf("attempt.StatusCode = %v, want nil", *attempt.StatusCode)
	}
}

func TestDelayDoesNotSplitGroup(t *testing.T) {
	r := parseRobotsTxt([]byte("User-agent: SiteLens\nCrawl-delay: 1\nUser-agent: Other\nDisallow: /hidden"), time.Now())
	if r.isAllowed("/hidden", "SiteLens") {
		t.Fatal("delay split the group")
	}
}

func TestPartialPolicy(t *testing.T) {
	for _, recover := range []bool{false, true} {
		c := newRobotsCache()
		calls := 0
		c.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if recover && calls == 2 {
				return batchResponse(r, 200), nil
			}
			return batchResponse(r, 206), nil
		})
		rules, _ := c.rulesFor(t.Context(), checkpointOrigin)
		if calls != 2 || (recover && rules.failure != "") || (!recover && rules.failure != "partial_response") {
			t.Fatal(calls, rules)
		}
	}
}

func TestHTMLRobotsFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html>\n<pre>\nUser-agent: *\nDisallow: /\n</pre>")
	}))
	defer server.Close()
	if !newRobotsCache("SiteLens").IsAllowed(server.URL+"/", "SiteLens") {
		t.Fatal("HTML text blocked the crawl")
	}
}
