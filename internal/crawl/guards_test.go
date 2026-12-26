package crawl

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGuardDispatchDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := NewFetcher(FetcherConfig{Timeout: 2 * time.Second})
		f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) != 2*time.Second {
				t.Error("missing page deadline")
			}
			<-r.Context().Done()
			return nil, context.DeadlineExceeded
		})
		if a := f.Fetch(t.Context(), checkpointOrigin); a.Status != seo.AttemptTimeout {
			t.Fatal(a.Status)
		}
	})
}

func TestGuardLookupFilters(t *testing.T) {
	rules, err := (&filter.FilterSet{Exclude: []filter.Rule{{Type: filter.RulePath, Pattern: "/private/*"}}}).Compile()
	if err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, FollowRedirects: true}, rules)
	hits := map[string]int{}
	s.LookupSeed(t.Context(), checkpointOrigin+"/", syntheticSite(t, map[string]string{checkpointOrigin + "/": "301 /private/item"}, hits))
	if len(hits) != 1 {
		t.Error(hits)
	}
}

func TestGuardPauseAfterSkips(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", MaxRequestsPerOrigin: 1, MaxDepth: 2, CrawlExternal: true, FollowRedirects: true}
	s := NewScheduler(cfg, nil)
	paths := []string{cfg.SeedURL, checkpointOrigin + "/later", "https://b.test/start", "https://c.test/last"}
	for _, raw := range paths {
		if err := s.AddSeed(raw, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDiscovered("https://d.test/end", cfg.SeedURL, 0, true); err != nil {
		t.Fatal(err)
	}
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/start" {
			resp := batchResponse(r, 301)
			resp.Header.Set("Location", "https://d.test/end")
			return resp, nil
		}
		return batchResponse(r, 200), nil
	})
	store := newTestStore()
	opts := OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Progress: ProgressOptions{ClosedFrontier: true, PauseAfter: 2, ConfigHash: "settings"}}
	stats, err := NewOrchestrator(opts).Run(t.Context(), 1)
	if err != nil || stats.CompletionReason != "paused" || store.coverage.Dispositions[paths[1]] != "request_limit" || store.coverage.Dispositions["https://d.test/end"] != "evaluated" {
		t.Fatal(stats, err, store.coverage)
	}
	opts.Scheduler = NewScheduler(cfg, nil)
	opts.Progress.Resume = store.checkpoint
	stats, err = NewOrchestrator(opts).Run(t.Context(), 1)
	if err != nil || stats.SavedPages != 3 || stats.QueueLen != 0 || stats.CompletionReason != "budget" {
		t.Fatal(stats, err)
	}
	if opts.Scheduler.markScheduled(paths[1], true) {
		t.Error("rescheduled an exhausted address")
	}
}

func TestGuardOriginBudget(t *testing.T) {
	now := time.Now()
	rules, err := (checkpointPolicy{Failure: "origin_budget", FetchedAt: now, MaxAge: time.Minute}).restore(now)
	if err != nil || !errors.Is(rules.cause, ErrOriginBudget) {
		t.Fatal(rules, err)
	}
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", MaxRequestsPerOrigin: 1, FollowRedirects: true, CrawlExternal: true}
	s := NewScheduler(cfg, nil)
	for _, raw := range []string{cfg.SeedURL, "https://b.test/"} {
		if err := s.AddSeed(raw, 0); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "b.test" {
			return batchResponse(r, 429), nil
		}
		resp := batchResponse(r, 301)
		resp.Header.Set("Location", "/second")
		return resp, nil
	})
	store := newTestStore()
	stats, err := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Progress: ProgressOptions{ClosedFrontier: true}}).Run(t.Context(), 1)
	if err != nil || stats.Attempted != 2 || store.coverage.Dispositions["https://b.test/"] != "rate_limited" {
		t.Fatal(stats, err, store.coverage)
	}
}

func TestGuardGrowthRelease(t *testing.T) {
	for _, path := range []string{"/list?q=a", "/events/2024-02", "/products/a", "/item;jsessionid=1"} {
		s := growthScheduler(t, seo.GrowthLimits{MaxSessionPaths: 1, MaxQueryVariants: 1, MaxCalendarPages: 1, Templates: []seo.GrowthTemplate{{Path: "/products/*", MaxURLs: 1}}})
		growthDecision(t, s, path, "")
		s.savedDestination(normalize.MustNormalize(growthOrigin + path))
		for key, n := range s.growth.counts {
			if n != 0 {
				t.Error(path, key, n)
			}
		}
	}
}

func TestRepeatedRobotsRateLimitRetriesRemaining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", RespectRobots: true, CrawlExternal: true}
		s := NewScheduler(cfg, nil)
		for _, url := range []string{cfg.SeedURL, checkpointOrigin + "/two", checkpointOrigin + "/three", "https://b.test/"} {
			if err := s.AddSeed(url, 0); err != nil {
				t.Fatal(err)
			}
		}
		hits := 0
		start := time.Now()
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "b.test" {
				if time.Since(start) > 0 {
					t.Error("another host waited for the robots retry")
				}
				return batchResponse(r, 200), nil
			}
			if r.URL.Path != "/robots.txt" {
				t.Fatal(r.URL)
			}
			hits++
			if hits == 2 && time.Since(start) != time.Second {
				t.Error("retry at", time.Since(start))
			}
			return batchResponse(r, 429), nil
		})
		s.setAuxTransport(rt)
		f := NewFetcher(FetcherConfig{})
		f.client.Transport = rt
		store := newTestStore()
		opts := OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Progress: ProgressOptions{ClosedFrontier: true, PauseAfter: 1, ConfigHash: "settings"}}
		stats, err := NewOrchestrator(opts).Run(t.Context(), 1)
		if err != nil || hits != 1 || stats.CompletionReason != "paused" || stats.SavedPages != 1 {
			t.Fatal(err, stats, hits)
		}
		s = NewScheduler(cfg, nil)
		s.setAuxTransport(rt)
		opts.Scheduler = s
		opts.Progress.PauseAfter = 0
		opts.Progress.Resume = store.checkpoint
		stats, err = NewOrchestrator(opts).Run(t.Context(), 1)
		for _, a := range store.attempts {
			if a.NormalizedURL == cfg.SeedURL && (a.RobotsAllowed != nil || a.ErrorType != "robots_unavailable" || store.coverage.Dispositions[cfg.SeedURL] != "rate_limited") {
				t.Errorf("busy robots file must leave permission unknown: %+v", a)
			}
		}
		if err != nil || hits != 6 || stats.SavedPages != 1 || len(s.PendingURLs()) != 0 || store.coverage.Dispositions[checkpointOrigin+"/two"] != "rate_limited" {
			t.Error(err, stats, hits, s.PendingURLs(), store.coverage)
		}
	})
}
func TestRedirectBackoff(t *testing.T) {
	for _, code := range []int{429, 503} {
		synctest.Test(t, func(t *testing.T) {
			cfg := seo.RuntimeConfig{SeedURL: "https://a.test/start", CrawlExternal: true, FollowRedirects: true}
			s := NewScheduler(cfg, nil)
			for _, u := range []string{cfg.SeedURL, "https://a.test/next", "https://b.test/end"} {
				if err := s.AddSeed(u, 0); err != nil {
					t.Fatal(err)
				}
			}
			f := NewFetcher(FetcherConfig{})
			start := time.Now()
			f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/start":
					resp := batchResponse(r, 302)
					resp.Header.Set("Location", "https://b.test/busy")
					return resp, nil
				case "/busy":
					return batchResponse(r, code), nil
				case "/next":
					if time.Since(start) > 0 {
						t.Error("slowed the source", time.Since(start))
					}
				case "/end":
					if time.Since(start) == 0 {
						t.Error("no wait on destination")
					}
				}
				return batchResponse(r, 200), nil
			})
			o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: newTestStore(), Progress: ProgressOptions{ClosedFrontier: true}})
			if _, err := o.Run(t.Context(), 1); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRedirectRobotsRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := seo.RuntimeConfig{SeedURL: "https://a.test/go", Audit: true, RespectRobots: true, FollowRedirects: true, CrawlExternal: true, MaxURLs: 1}
		s := NewScheduler(cfg, nil)
		for _, raw := range []string{cfg.SeedURL, "https://b.test/later"} {
			if err := s.AddSeed(raw, 0); err != nil {
				t.Fatal(err)
			}
		}
		hits := 0
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/robots.txt" {
				if r.URL.Host == "b.test" {
					hits++
					if hits <= 2 {
						return batchResponse(r, 429), nil
					}
				}
				return batchResponse(r, 404), nil
			}
			resp := batchResponse(r, 302)
			resp.Header.Set("Location", "https://b.test/page")
			return resp, nil
		})
		s.setAuxTransport(rt)
		f := NewFetcher(FetcherConfig{Transport: rt})
		o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: newTestStore(), Progress: ProgressOptions{ClosedFrontier: true}})
		o.backoff.RecordError("a.test")
		if _, err := o.Run(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		if o.lastLimitedHost != "b.test" {
			t.Errorf("refusal charged to %q", o.lastLimitedHost)
		}
		if o.backoff.domains["a.test"].consecutiveErrors != 0 {
			t.Error("redirect did not reset the source's errors")
		}
		if s.robots.rules["https://b.test"] != nil || s.robots.rules["https://a.test"] == nil {
			t.Error("wrong robots cache after redirect")
		}
		rules, _ := s.robots.rulesFor(t.Context(), "https://b.test/later")
		if hits != 3 || rules.failure != "" {
			t.Errorf("retry had %d requests, failure %q", hits, rules.failure)
		}
	})
}
