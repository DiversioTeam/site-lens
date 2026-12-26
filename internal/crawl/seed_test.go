package crawl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// syntheticSite answers from a map of URL to "status location-or-body".
func syntheticSite(t *testing.T, answers map[string]string, hits map[string]int) roundTripFunc {
	t.Helper()
	return func(r *http.Request) (*http.Response, error) {
		raw := r.URL.String()
		hits[raw]++
		answer, ok := answers[raw]
		if !ok {
			t.Errorf("unexpected request for %s", raw)
			answer = "500 "
		}
		status, rest, _ := strings.Cut(answer, " ")
		response := &http.Response{Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(rest))}
		switch status {
		case "301":
			response.StatusCode = http.StatusMovedPermanently
			response.Header.Set("Location", rest)
		case "200":
			response.StatusCode = http.StatusOK
		case "403":
			response.StatusCode = http.StatusForbidden
		case "404":
			response.StatusCode = http.StatusNotFound
		default:
			response.StatusCode = http.StatusInternalServerError
		}
		return response, nil
	}
}

// RFC 9309, 2.3.1.2: follow at least five redirects, "even across authorities",
// and use the rules in the context of the initial authority.
func TestRobotsRedirectToAnotherPublicHost(t *testing.T) {
	const seed = "https://www.example.test/"
	for name, tc := range map[string]struct {
		answers map[string]string
		allowed map[string]error
	}{
		"sister host": {
			answers: map[string]string{
				"https://www.example.test/robots.txt":   "301 https://rules.example.test/robots.txt",
				"https://rules.example.test/robots.txt": "200 User-agent: *\nDisallow: /private\n",
			},
			allowed: map[string]error{"https://www.example.test/": nil, "https://www.example.test/private/a": errRobotsDenied},
		},
		"five hops": {
			answers: map[string]string{
				"https://www.example.test/robots.txt": "301 https://a.example.test/1",
				"https://a.example.test/1":            "301 https://b.example.test/2",
				"https://b.example.test/2":            "301 https://c.example.test/3",
				"https://c.example.test/3":            "301 https://d.example.test/4",
				"https://d.example.test/4":            "301 https://e.example.test/5",
				"https://e.example.test/5":            "200 User-agent: *\nDisallow: /private\n",
			},
			allowed: map[string]error{"https://www.example.test/private": errRobotsDenied},
		},
		"private network": {
			answers: map[string]string{"https://www.example.test/robots.txt": "301 http://10.0.0.1/robots.txt"},
			allowed: map[string]error{"https://www.example.test/": ErrOutOfScope},
		},
		"this computer": {
			answers: map[string]string{"https://www.example.test/robots.txt": "301 http://localhost:8080/robots.txt"},
			allowed: map[string]error{"https://www.example.test/": ErrOutOfScope},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewScheduler(seo.RuntimeConfig{SeedURL: seed, RespectRobots: true}, nil)
			s.setAuxTransport(syntheticSite(t, tc.answers, map[string]int{}))
			for raw, want := range tc.allowed {
				if err := s.robots.authorize(context.Background(), raw, false); !errors.Is(err, want) || (want == nil && err != nil) {
					t.Errorf("%s: %v, want %v", raw, err, want)
				}
			}
			// The permission is for the rules alone, not for pages of the other host.
			if err := s.policy.checkURL("https://rules.example.test/page", false); !errors.Is(err, ErrOutOfScope) {
				t.Errorf("another host joined the crawl: %v", err)
			}
		})
	}
}

// A preview on this computer never leads elsewhere, not even for its rules.
func TestRobotsRedirectFromLocalPreviewStays(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: "http://127.0.0.1:8080/", RespectRobots: true}, nil)
	s.setAuxTransport(syntheticSite(t, map[string]string{"http://127.0.0.1:8080/robots.txt": "301 https://www.example.test/robots.txt"}, map[string]int{}))
	if err := s.robots.authorize(context.Background(), "http://127.0.0.1:8080/", false); !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("a local preview left this computer: %v", err)
	}
}

func TestResolveSeed(t *testing.T) {
	const bare, www = "https://example.test/start?a=1", "https://www.example.test/start?a=1"
	allow := func(answers map[string]string) map[string]string {
		for _, origin := range []string{"https://example.test", "https://www.example.test", "https://elsewhere.test"} {
			if _, ok := answers[origin+"/robots.txt"]; !ok {
				answers[origin+"/robots.txt"] = "404 "
			}
		}
		return answers
	}
	for name, tc := range map[string]struct {
		seed    string
		answers map[string]string
		want    string
	}{
		"stays":                {www, map[string]string{www: "200 <h1>Hi</h1>"}, www},
		"adds www":             {bare, map[string]string{bare: "301 " + www, www: "200 <h1>Hi</h1>"}, www},
		"another path only":    {www, map[string]string{www: "301 /en/", "https://www.example.test/en/": "200 x"}, "https://www.example.test/en/"},
		"elsewhere":            {www, map[string]string{www: "301 https://elsewhere.test/x", "https://elsewhere.test/x": "200 x"}, "https://elsewhere.test/x"},
		"refused by its rules": {bare, map[string]string{"https://example.test/robots.txt": "200 User-agent: *\nDisallow: /\n"}, bare},
		"no answer":            {bare, map[string]string{bare: "500 "}, bare},
		"to a private network": {bare, map[string]string{bare: "301 http://192.168.0.1/"}, "http://192.168.0.1/"},
		"www before HTTPS":     {bare, map[string]string{bare: "301 http://www.example.test/start?a=1", www: "200 <h1>Hi</h1>"}, www},
		"www on port 80":       {bare, map[string]string{bare: "301 http://www.example.test:80/start?a=1", www: "200 <h1>Hi</h1>"}, www},
		"www without HTTPS":    {bare, map[string]string{bare: "301 http://www.example.test/start?a=1", www: "500 "}, "http://www.example.test/start?a=1"},
		"HTTPS to HTTP":        {www, map[string]string{www: "301 http://www.example.test/x"}, "http://www.example.test/x"},
		"loop":                 {bare, map[string]string{bare: "301 " + bare}, bare},
	} {
		t.Run(name, func(t *testing.T) {
			got := ResolveSeed(context.Background(), seo.RuntimeConfig{RespectRobots: true, FollowRedirects: true}, tc.seed, syntheticSite(t, allow(tc.answers), map[string]int{}))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, seed := range []string{"http://127.0.0.1:8080/", "http://localhost:3000/"} {
		if got := ResolveSeed(context.Background(), seo.RuntimeConfig{FollowRedirects: true}, seed, syntheticSite(t, nil, nil)); got != seed {
			t.Errorf("a local preview was looked up: %q", got)
		}
	}
	if got := ResolveSeed(context.Background(), seo.RuntimeConfig{}, bare, syntheticSite(t, nil, nil)); got != bare {
		t.Errorf("redirects are off, and one was followed: %q", got)
	}
}
func TestRobotsOctetsAndComments(t *testing.T) {
	for path, line := range map[string]string{"/caf%E9/x": "/caf\xe9/", "/x": "/ #" + strings.Repeat("x", defaultRobotsMaxSize)} {
		const origin = "https://example.test"
		s := NewScheduler(seo.RuntimeConfig{SeedURL: origin, RespectRobots: true}, nil)
		s.setAuxTransport(syntheticSite(t, map[string]string{origin + "/robots.txt": "200 User-agent: *\nDisallow: " + line}, map[string]int{}))
		if err := s.robots.authorize(t.Context(), origin+path, false); !errors.Is(err, errRobotsDenied) {
			t.Error(path, err)
		}
	}
}

func TestSeedRequestBudget(t *testing.T) {
	const seed = "https://example.test/"
	hits := map[string]int{}
	got := ResolveSeed(t.Context(), seo.RuntimeConfig{RespectRobots: true, FollowRedirects: true, MaxRequests: 1}, seed, syntheticSite(t, map[string]string{seed + "robots.txt": "404 "}, hits))
	if got != seed || hits[seed] != 0 {
		t.Fatal(got, hits)
	}
}

func TestSeedStopsBeforeLeavingSite(t *testing.T) {
	const root = "https://example.test/"
	for _, next := range []string{"https://other.test/", "http://example.test/", "https://example.test:8080/"} {
		hits := map[string]int{}
		got := ResolveSeed(t.Context(), seo.RuntimeConfig{RespectRobots: true, FollowRedirects: true}, root, syntheticSite(t, map[string]string{root + "robots.txt": "404 ", root: "301 " + next}, hits))
		if got != next || len(hits) != 2 {
			t.Error(got, hits)
		}
	}
	local := NewScheduler(seo.RuntimeConfig{SeedURL: "http://127.0.0.1/"}, nil)
	if err := local.policy.checkURL("https://127.0.0.1/", false); err != nil {
		t.Error(err)
	}
}

func TestMovedSeedCheckpoint(t *testing.T) {
	const bare = "https://example.test/"
	const www = "https://www.example.test/"
	cfg := seo.RuntimeConfig{SeedURL: bare, FollowRedirects: true, RespectRobots: true}
	s := NewScheduler(cfg, nil)
	rt := syntheticSite(t, map[string]string{bare + "robots.txt": "404 ", www + "robots.txt": "404 ", bare: "301 " + www, www: "200 x"}, map[string]int{})
	s.setAuxTransport(rt)
	cfg.SeedURL = s.LookupSeed(t.Context(), bare, rt)
	if cfg.SeedURL != www || s.BindSeed(cfg) != nil || s.AddSeed(www, 0) != nil {
		t.Fatal(cfg)
	}
	other := NewScheduler(cfg, nil)
	if err := other.Restore(frontierSnapshot(t, s)); err != nil {
		t.Fatal(err)
	}
	if other.policy.requests["https://example.test"] != 2 || other.robots.rules["https://example.test"] != nil {
		t.Error("old permissions or missing counters")
	}
}

func TestSeedLookupUsesLastRequest(t *testing.T) {
	const seed = "https://example.test/"
	cfg := seo.RuntimeConfig{SeedURL: seed, MaxRequests: 2, MaxURLs: 1, RespectRobots: true, FollowRedirects: true}
	s := NewScheduler(cfg, nil)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/robots.txt" {
			return batchResponse(r, 404), nil
		}
		return batchResponse(r, 200), nil
	})
	s.setAuxTransport(rt)
	s.LookupSeed(t.Context(), seed, rt)
	if s.BindSeed(cfg) != nil || s.AddSeed(seed, 0) != nil {
		t.Fatal("seed")
	}
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = rt
	o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: newTestStore()})
	stats, err := o.Run(t.Context(), 1)
	if err != nil || stats.SavedPages != 1 || stats.Attempted != 1 || s.policy.remaining != 0 {
		t.Fatal(stats, err)
	}
}

// The first hop of a redirect is no answer for the page behind it.
func TestSeedRetriesALostConnectionBehindARedirect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const seed, home = "https://example.test/", "https://example.test/home"
		cfg := seo.RuntimeConfig{SeedURL: seed, MaxURLs: 1, RespectRobots: true, FollowRedirects: true, Retries: 2}
		s := NewScheduler(cfg, nil)
		lost := 0
		site := syntheticSite(t, map[string]string{seed + "robots.txt": "404 ", seed: "301 " + home, home: "200 <title>Home</title>"}, map[string]int{})
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/home" && lost < 2 {
				lost++
				return nil, errors.New("connection reset")
			}
			return site(r)
		})
		s.setAuxTransport(rt)
		s.LookupSeed(t.Context(), seed, rt)
		if s.BindSeed(cfg) != nil || s.AddSeed(seed, 0) != nil {
			t.Fatal("seed")
		}
		f := NewFetcher(FetcherConfig{Retries: 2})
		f.client.Transport = rt
		o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: newTestStore()})
		if stats, err := o.Run(t.Context(), 1); err != nil || stats.SavedPages != 1 || lost != 2 {
			t.Fatal(stats, err, lost)
		}
	})
}

func TestUpgradeDoesNotAllowDowngrade(t *testing.T) {
	const seed = "http://a.test/"
	hits := map[string]int{}
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = syntheticSite(t, map[string]string{seed: "301 https://a.test/home", "https://a.test/home": "301 http://a.test/plain", "http://a.test/plain": "200 x"}, hits)
	result := f.Fetch(t.Context(), seed)
	if hits["http://a.test/plain"] != 0 || result.Status != seo.AttemptOutOfScope {
		t.Fatal(hits, result.Status)
	}
}

// The two rules meet here: a seed lookup asks no unrelated host, and the rules
// of the seed itself may still be kept on one.
func TestSeedLookupFollowsItsOwnRulesElsewhere(t *testing.T) {
	const seed = "https://www.example.test/"
	hits := map[string]int{}
	site := syntheticSite(t, map[string]string{
		"https://www.example.test/robots.txt":   "301 https://rules.example.test/robots.txt",
		"https://rules.example.test/robots.txt": "200 User-agent: *\nDisallow: /private\n",
		seed:                                    "200 <h1>Hi</h1>",
	}, hits)
	cfg := seo.RuntimeConfig{SeedURL: seed, RespectRobots: true, FollowRedirects: true}
	s := NewScheduler(cfg, nil)
	s.setAuxTransport(site)
	if got := s.LookupSeed(context.Background(), seed, site); got != seed {
		t.Fatalf("lookup gave %q", got)
	}
	if err := s.BindSeed(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.robots.authorize(context.Background(), seed, false); err != nil {
		t.Errorf("the seed: %v", err)
	}
	if err := s.robots.authorize(context.Background(), seed+"private", false); !errors.Is(err, errRobotsDenied) {
		t.Errorf("a private page: %v", err)
	}
	if hits["https://rules.example.test/robots.txt"] != 1 {
		t.Errorf("rules read %d times", hits["https://rules.example.test/robots.txt"])
	}

	// An unrelated page is still reported from its address alone, and so are its rules.
	hits = map[string]int{}
	away := syntheticSite(t, map[string]string{
		"https://www.example.test/robots.txt":   "301 https://rules.example.test/robots.txt",
		"https://rules.example.test/robots.txt": "404 ",
		seed:                                    "301 https://elsewhere.test/x",
	}, hits)
	if got := ResolveSeed(context.Background(), cfg, seed, away); got != "https://elsewhere.test/x" {
		t.Errorf("got %q", got)
	}
}

// An upgrade on the way is no licence for a downgrade after it.
func TestSeedLookupRefusesDowngradeAfterUpgrade(t *testing.T) {
	const seed = "http://example.test/"
	hits := map[string]int{}
	site := syntheticSite(t, map[string]string{
		"http://example.test/robots.txt": "404 ", "https://example.test/robots.txt": "404 ",
		seed: "301 https://example.test/", "https://example.test/": "301 http://www.example.test/",
	}, hits)
	got := ResolveSeed(context.Background(), seo.RuntimeConfig{RespectRobots: true, FollowRedirects: true}, seed, site)
	if strings.HasPrefix(got, "http://www.") || hits["http://www.example.test/"] != 0 {
		t.Fatalf("moved to %q, %v", got, hits)
	}
}

func TestSeedRetry(t *testing.T) {
	const bare = "http://example.test/"
	const www = "http://www.example.test/"
	for _, tc := range []struct {
		name                            string
		code                            int
		delay                           string
		maxRequests, duration, wantHits int
		want                            string
	}{
		{"busy", 429, "2", 3, 10, 2, www},
		{"unavailable", 503, "2", 3, 10, 2, www},
		{"once", 429, "2", 4, 10, 2, bare},
		{"long", 429, "61", 4, 120, 1, bare},
		{"spent", 429, "2", 1, 10, 1, bare},
		{"deadline", 429, "2", 4, 1, 1, bare},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				hits := map[string]int{}
				ok := syntheticSite(t, map[string]string{bare: "301 " + www, www: "200 <html>OK</html>"}, hits)
				rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
					resp, err := ok(r)
					if r.URL.Host == "example.test" && (hits[bare] == 1 || tc.name == "once") {
						resp.StatusCode = tc.code
						resp.Header = http.Header{"Retry-After": {tc.delay}}
					}
					return resp, err
				})
				got := ResolveSeed(t.Context(), seo.RuntimeConfig{FollowRedirects: true, Retries: 1, MaxRequests: tc.maxRequests, MaxDurationSeconds: tc.duration}, bare, rt)
				if got != tc.want || hits[bare] != tc.wantHits || tc.wantHits == 2 && time.Since(start) != 2*time.Second {
					t.Fatal(got, hits, time.Since(start))
				}
			})
		})
	}
}
