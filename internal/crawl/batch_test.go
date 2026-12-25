package crawl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func batchResponse(req *http.Request, status int) *http.Response {
	return &http.Response{StatusCode: status, Request: req, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<main>ok</main>"))}
}

func testBatch(t *testing.T, paths []string, transport roundTripFunc) (*Orchestrator, *testStore) {
	t.Helper()
	cfg := seo.RuntimeConfig{SeedURL: paths[0], MaxDepth: 1, MaxURLs: 100, MaxRequests: 100, MaxBytes: 1 << 20, Concurrency: 4, CrawlExternal: true, RespectRobots: true}
	s := NewScheduler(cfg, nil)
	for _, raw := range paths {
		if err := s.AddSeed(raw, 0); err != nil {
			t.Fatal(err)
		}
		origin, _, _, _ := robotsRequestParts(raw)
		s.robots.rules[origin] = &robotsRules{status: 404, allowAll: true, fetchedAt: time.Now(), maxAge: time.Hour}
	}
	s.setAuxTransport(transport)
	f := NewFetcher(FetcherConfig{MaxFileSize: 1024, Timeout: 10 * time.Second})
	f.client.Transport = transport
	store := newTestStore()
	o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Progress: ProgressOptions{ClosedFrontier: true, ConfigHash: "test"}})
	return o, store
}

func TestBatchOrderedCommitsAndBoundedPause(t *testing.T) {
	paths := []string{"https://a.example/1", "https://b.example/2", "https://c.example/3", "https://d.example/4"}
	started := make(chan string, 4)
	release := make(chan struct{})
	secondDone := make(chan struct{})
	o, store := testBatch(t, paths, func(req *http.Request) (*http.Response, error) {
		started <- req.URL.String()
		switch req.URL.Path {
		case "/1":
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		case "/2":
			close(secondDone)
		}
		return batchResponse(req, 200), nil
	})
	o.extractor = mapExtractor{byPath: map[string]seo.PageExtraction{
		"/1": {Links: []seo.ExtractedLink{{URL: "https://a.example/child"}}},
		"/2": {Links: []seo.ExtractedLink{{URL: "https://b.example/child"}}},
	}}
	o.progress.PauseAfter = 2
	done := make(chan error, 1)
	go func() { _, err := o.Run(t.Context(), 1); done <- err }()
	// The first response cannot complete until the second worker has sent
	// its request. No wall-clock threshold is used to infer concurrency.
	select {
	case <-secondDone:
	case err := <-done:
		t.Fatalf("second worker did not overlap the first: %v", err)
	}
	for range 2 {
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("unexpected completion: %v", err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if store.checkpoint == nil || store.runState != "paused" || len(store.attempts) != 2 || len(store.pages) != 2 || o.scheduler.policy.remaining != 98 {
		t.Fatalf("pause exceeded its allowance: %+v (%s)", o.stats(), store.runState)
	}
	for i := range 2 {
		if store.attempts[i].RawURL != paths[i] || store.pages[i].RawURL != paths[i] {
			t.Fatal("out-of-order write")
		}
	}
	want := []string{paths[2], paths[3], "https://a.example/child", "https://b.example/child"}
	if got := o.scheduler.PendingURLs(); !slices.Equal(got, want) {
		t.Fatalf("discovery reordered: %v", got)
	}
	after := NewScheduler(o.config, nil)
	if err := after.Restore(frontierSnapshot(t, o.scheduler)); err != nil || !slices.Equal(after.PendingURLs(), want) {
		t.Fatalf("restore lost batch order: %v", err)
	}
}

func TestBatchLimitsAndFallbackNeverDispatch(t *testing.T) {
	const first = "https://a.example"
	paths := []string{first + "/a", "https://b.example/b", "https://c.example/c"}
	for name, change := range map[string]func(*Orchestrator){
		"legacy producer":   func(o *Orchestrator) { o.progress.ClosedFrontier = false },
		"redirect":          func(o *Orchestrator) { o.fetcher.stopAtRedirect = false },
		"retry":             func(o *Orchestrator) { o.fetcher.retries = 1 },
		"unbounded file":    func(o *Orchestrator) { o.fetcher.maxSize = 0 },
		"tight byte budget": func(o *Orchestrator) { o.scheduler.policy.remainingBytes = 2049 },
		"tight requests":    func(o *Orchestrator) { o.scheduler.policy.remaining = 1 },
		"origin cap":        func(o *Orchestrator) { o.scheduler.policy.requests[first] = o.scheduler.policy.perOrigin },
		"single slot":       func(o *Orchestrator) { o.config.MaxURLs = 1 },
		"pause allowance":   func(o *Orchestrator) { o.progress.PauseAfter = 1 },
		"backoff": func(o *Orchestrator) {
			o.backoff.domains["a.example"] = &domainBackoff{backoffUntil: time.Now().Add(time.Hour)}
		},
		"retry-after":    func(o *Orchestrator) { o.scheduler.policy.retryAt[first] = time.Now().Add(time.Hour) },
		"cold robots":    func(o *Orchestrator) { delete(o.scheduler.robots.rules, first) },
		"short ttl":      func(o *Orchestrator) { o.scheduler.robots.rules[first].maxAge = time.Second },
		"unknown policy": func(o *Orchestrator) { o.scheduler.robots.rules[first].failure = "unreachable" },
		"crawl-delay": func(o *Orchestrator) {
			now := time.Unix(100, 0)
			o.scheduler.robots.now = func() time.Time { return now }
			r := parseRobotsTxt([]byte("User-agent: *\nCrawl-delay: 40\n"), now)
			r.maxAge = time.Hour
			r.status = 200
			o.scheduler.robots.last[first] = now
			o.scheduler.robots.rules[first] = r
		},
		"queue priority": func(o *Orchestrator) {
			q := o.scheduler.queue
			items := q.Snapshot()
			items[0].Priority = 1
			q.Restore(items)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			o, _ := testBatch(t, paths, func(r *http.Request) (*http.Response, error) { hits.Add(1); return batchResponse(r, 200), nil })
			change(o)
			handled, err := o.runBatch(t.Context(), 1, 0)
			if err != nil || handled || hits.Load() != 0 || !slices.Equal(o.scheduler.PendingURLs(), paths) {
				t.Fatal("serial fallback modified the frontier or dispatched a request")
			}
		})
	}
}

func TestBatchStopsAtFirstRepeatedHostOrGlobalLimit(t *testing.T) {
	paths := []string{"https://a.example/a", "https://b.example/b", "http://A.example:8000/c", "https://d.example/d"}
	for name, mode := range map[string]int{"same host": 0, "request cap": 1, "url cap": 2, "worker cap": 3, "byte cap": 4} {
		t.Run(name, func(t *testing.T) {
			set := slices.Clone(paths)
			if mode > 0 {
				set[2] = "https://c.example/c"
			}
			var sent atomic.Int32
			o, store := testBatch(t, set, func(req *http.Request) (*http.Response, error) { sent.Add(1); return batchResponse(req, 200), nil })
			switch mode {
			case 1:
				o.scheduler.policy.remaining = 2
			case 2:
				o.config.MaxURLs = 2
			case 3:
				o.config.Concurrency = 2
			case 4:
				o.scheduler.policy.remainingBytes = 2050
			}
			handled, err := o.runBatch(t.Context(), 1, 0)
			want := []string{normalize.MustNormalize(set[2]), normalize.MustNormalize(set[3])}
			if !handled || err != nil || sent.Load() != 2 || len(store.attempts) != 2 || o.scheduler.policy.remainingBytes < 0 || !slices.Equal(o.scheduler.PendingURLs(), want) {
				t.Fatalf("batch admission changed: %t %v %+v", handled, err, o.stats())
			}
		})
	}
}

func TestBatchHonorsPauseAndCancellation(t *testing.T) {
	paths := []string{"https://a.example/a", "https://b.example/b", "https://c.example/c"}
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprintf("cancel-before-%t", before), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var hits atomic.Int32
			o, store := testBatch(t, paths, func(r *http.Request) (*http.Response, error) {
				if hits.Add(1) == 2 {
					cancel()
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			o.config.Concurrency = 2
			if before {
				cancel()
			}
			_, err := o.Run(ctx, 1)
			if !errors.Is(err, context.Canceled) || store.runState != "stopped" || before && hits.Load() != 0 || !before && hits.Load() != 2 {
				t.Fatalf("cancellation: %v, state=%q, requests=%d", err, store.runState, hits.Load())
			}
			if got := o.scheduler.PendingURLs(); !slices.Contains(got, paths[2]) {
				t.Fatal("popped next batch despite cancellation")
			}
		})
	}
	pause := make(chan struct{})
	var hits atomic.Int32
	o, store := testBatch(t, paths, func(r *http.Request) (*http.Response, error) {
		if hits.Add(1) == 1 {
			close(pause)
		}
		return batchResponse(r, 200), nil
	})
	o.config.Concurrency = 2
	o.config.MaxRequests = 3
	o.scheduler.config = o.config
	o.scheduler.policy.remaining = o.config.MaxRequests
	o.progress.PauseRequested = pause
	if _, err := o.Run(t.Context(), 1); err != nil || store.runState != "paused" || len(store.pages) != 2 || hits.Load() != 2 {
		t.Fatalf("pause should finish admitted batch only: %v, pages=%d", err, len(store.pages))
	}
	if !slices.Equal(o.scheduler.PendingURLs(), paths[2:]) || o.scheduler.policy.remaining != 1 {
		t.Fatal("interrupted batch changed the pending queue or request budget")
	}
	scheduler := NewScheduler(o.config, nil)
	fetcher := NewFetcher(FetcherConfig{MaxFileSize: 1024})
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		if req.URL.String() != paths[2] {
			t.Errorf("resume dispatched %s", req.URL)
		}
		return batchResponse(req, 200), nil
	})
	scheduler.setAuxTransport(transport)
	fetcher.client.Transport = transport
	progress := ProgressOptions{Resume: store.checkpoint, ConfigHash: "test", ClosedFrontier: true}
	resume := NewOrchestrator(OrchestratorConfig{Config: o.config, Store: store, Progress: progress, Fetcher: fetcher, Scheduler: scheduler})
	if _, err := resume.Run(t.Context(), 1); err != nil || hits.Load() != 3 || scheduler.policy.remaining != 0 || store.runState != "completed" || len(store.pages) != 3 {
		t.Fatalf("incorrect resume after interruption: %v, hits=%d, state=%s, pages=%d", err, hits.Load(), store.runState, len(store.pages))
	}
}

func TestBatchRecordsServerPacing(t *testing.T) {
	paths := []string{"https://a.example/a", "https://b.example/b"}
	o, store := testBatch(t, paths, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "a.example" {
			resp := batchResponse(r, 429)
			resp.Header.Set("Retry-After", "3600")
			return resp, nil
		}
		return batchResponse(r, 200), nil
	})
	o.config.Delay = 1
	handled, err := o.runBatch(t.Context(), 1, 0)
	if !handled || err != nil || len(store.attempts) != 2 || o.backoff.domains["a.example"].consecutiveErrors != 1 ||
		o.scheduler.policy.retryAt["https://a.example"].IsZero() || o.notBefore.IsZero() || o.failedAttempts != 1 {
		t.Fatalf("lost retry policy: %v %+v", err, o.stats())
	}
}

func TestDeferLongWaitOnly(t *testing.T) {
	paths := []string{"https://a.example/a", "https://a.example/b", "https://b.example/c"}
	o, store := testBatch(t, paths, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "a.example" {
			resp := batchResponse(r, 429)
			resp.Header.Set("Retry-After", "7200")
			return resp, nil
		}
		return batchResponse(r, 200), nil
	})
	o.fetcher.retries = 1
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err := o.Run(ctx, 1)
	if err != nil || len(store.pages) != 1 || o.dispositions[paths[1]] != "rate_limited" {
		t.Fatal(err, o.dispositions)
	}
}
