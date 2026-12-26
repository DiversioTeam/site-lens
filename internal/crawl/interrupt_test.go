package crawl

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestPauseDuringPacing(t *testing.T) {
	for _, mode := range []string{"delay", "retry", "retry-after", "crawl-delay", "backoff", "final check"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const origin = "https://site.test"
				ctx, cancel := context.WithCancelCause(t.Context())
				o, store := testBatch(t, []string{origin + "/"}, func(r *http.Request) (*http.Response, error) {
					if mode == "retry" {
						return batchResponse(r, 503), nil
					}
					return batchResponse(r, 200), nil
				})
				o.fetcher.retries = 2
				switch mode {
				case "delay":
					o.notBefore = time.Now().Add(time.Minute)
				case "retry-after":
					o.scheduler.policy.retryAt[origin] = time.Now().Add(time.Minute)
					o.scheduler.policy.remaining--
					o.scheduler.policy.requests[origin]++
				case "crawl-delay":
					robots := o.scheduler.robots
					robots.last[origin] = time.Now()
					robots.rules[origin].allowAll = false
					robots.rules[origin].status = 200
					robots.rules[origin].groups = []robotsGroup{{agents: []string{"*"}, hasCrawlDelay: true, crawlDelay: 30 * time.Second}}
				case "backoff":
					o.backoff.domains["site.test"] = &domainBackoff{backoffUntil: time.Now().Add(time.Minute)}
				case "final check":
					o.finalize = func(ctx context.Context) error { return waitForRequest(ctx, time.Minute) }
				}
				start := time.Now()
				go func() { time.Sleep(100 * time.Millisecond); cancel(ErrInterrupt) }()
				stats, err := o.Run(ctx, 1)
				if err != nil || stats.CompletionReason != "paused" || store.checkpoint == nil || time.Since(start) != 100*time.Millisecond {
					t.Fatal(stats, err, time.Since(start))
				}
				if mode != "final check" && (o.scheduler.Metrics().Pending != 1 || len(store.attempts) != 0) {
					t.Fatal("lost pending page")
				}
			})
		})
	}
}

func TestResumeFinalChecksAtRequestLimit(t *testing.T) {
	paths := []string{checkpointOrigin + "/", checkpointOrigin + "/later"}
	hits := 0
	o, store := testBatch(t, paths, func(r *http.Request) (*http.Response, error) { hits++; return batchResponse(r, 200), nil })
	o.config.MaxRequests = 1
	o.config.Concurrency = 1
	o.scheduler.config = o.config
	o.scheduler.policy.remaining = 1
	ctx, cancel := context.WithCancelCause(t.Context())
	o.finalize = func(ctx context.Context) error { cancel(ErrInterrupt); return ctx.Err() }
	stats, err := o.Run(ctx, 1)
	if err != nil || stats.CompletionReason != "paused" {
		t.Fatal(stats, err)
	}
	resumed := NewOrchestrator(OrchestratorConfig{Config: o.config, Fetcher: NewFetcher(FetcherConfig{}), Scheduler: NewScheduler(o.config, nil), Store: store, Progress: ProgressOptions{Resume: store.checkpoint, ClosedFrontier: true, ConfigHash: "test"}})
	stats, err = resumed.Run(t.Context(), 1)
	if err != nil || stats.CompletionReason != "budget" || store.coverage.Dispositions[paths[1]] != "request_limit" || hits != 1 {
		t.Error(stats, err, store.coverage, hits)
	}
}
