package crawl

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestActivityWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		ctx, stop := WithActivity(t.Context(), func(s string) { lines = append(lines, s) })
		defer stop()
		phase(ctx, "Reading sitemaps, 12 of 78", 0)
		time.Sleep(6 * time.Second)
		done := announceWait(ctx, time.Minute, 0, "The site asked us to wait")
		time.Sleep(5 * time.Second)
		done()
		phase(ctx, "1 of 15 pages read", 14)
		defer announceWait(ctx, 30*time.Second, 30*time.Second, "")()
		if len(lines) != 5 || lines[1] != "Reading sitemaps, 12 of 78" || lines[2] != "The site asked us to wait 60 seconds" || lines[3] != lines[2] || lines[4] != "1 of 15 pages read, 30 seconds between pages, up to 7 minutes left" {
			t.Fatal(lines)
		}
	})
}

func TestInterruptFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		o, store := testBatch(t, []string{"https://a.test/"}, func(req *http.Request) (*http.Response, error) {
			cancel(ErrInterrupt)
			return nil, req.Context().Err()
		})
		_, err := o.Run(ctx, 1)
		if err != nil || store.runState != "paused" || o.scheduler.Metrics().Pending != 1 || len(store.attempts) != 0 {
			t.Fatalf("%v %s %+v", err, store.runState, o.scheduler.Metrics())
		}
	})
}

func TestCancelWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		start := time.Now()
		go func() { time.Sleep(time.Second); cancel(ErrInterrupt) }()
		if err := waitWithNotice(ctx, time.Minute, 0, "Retrying in"); err != ErrInterrupt || time.Since(start) != time.Second {
			t.Fatal(err, time.Since(start))
		}
	})
}

func TestRetryCountdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		ctx, stop := WithActivity(t.Context(), func(s string) { lines = append(lines, s) })
		o, _ := testBatch(t, []string{"https://site.test/", "https://site.test/more"}, func(r *http.Request) (*http.Response, error) {
			resp := batchResponse(r, 429)
			resp.Header.Set("Retry-After", "45")
			return resp, nil
		})
		o.fetcher.retries = 3
		if _, err := o.Run(ctx, 1); err != nil {
			t.Error(err)
		}
		stop()
		for _, line := range lines {
			if strings.Contains(line, "asked us to wait") {
				t.Fatal("fixed wait notice after 429", line)
			}
		}
		for _, word := range []string{"The site asked us to slow down. Next try in 45 seconds, 2 of 4", "Next try in 40 seconds, 2 of 4", "Next try in 5 seconds, 4 of 4"} {
			if !strings.Contains(strings.Join(lines, "\n"), word) {
				t.Error(word)
			}
		}
	})
}

func TestLogWaitOnceInSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		ctx, stop := WithActivityOutput(t.Context(), func(s string) { lines = append(lines, s) }, false)
		for _, left := range []int{15, 14} {
			phase(ctx, "Reading", left)
			if err := waitWithNotice(ctx, 5*time.Second, 5*time.Second, ""); err != nil {
				t.Fatal(err)
			}
		}
		stop()
		got := strings.Join(lines, " ")
		if strings.Count(got, "about") != 2 || !strings.Contains(got, "about 75 seconds") || !strings.Contains(got, "about 70 seconds") {
			t.Fatal(lines)
		}
	})
}

func TestPausedRobotsAccess(t *testing.T) {
	const seed = "https://site.test/"
	o, store := testBatch(t, []string{seed, seed + "later"}, func(r *http.Request) (*http.Response, error) { return batchResponse(r, 200), nil })
	o.progress.PauseAfter = 1
	if _, err := o.Run(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	got := PausedAccess(store.checkpoint, seed, [][]string{{seed}})
	if len(got) == 0 || got[0].Pages != 1 || got[0].UnknownPages != 0 || got[0].BlockedPages != 0 {
		t.Fatal(got)
	}
}

func TestLiveDelayKeepsProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got string
		ctx, stop := WithActivity(t.Context(), func(s string) { got = s })
		defer stop()
		phase(ctx, FormatProgress(4, 15, 4, 3, 0, seo.NotFailed{}), 11)
		announceWait(ctx, 10*time.Second, 10*time.Second, "")()
		if got != "4 of 15 read, 10 seconds between pages, up to 2 minutes left" {
			t.Error(got)
		}
		phase(ctx, "Reading sitemaps, file 2", 0)
		announceWait(ctx, 10*time.Second, 10*time.Second, "")()
		if !strings.Contains(got, "Reading sitemaps") {
			t.Error(got)
		}
	})
}

func TestRobotsBeforeFirstAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got string
		ctx, stop := WithActivity(t.Context(), func(line string) { got = line })
		defer stop()
		phase(ctx, FormatProgress(0, 15, 0, 1, 0, seo.NotFailed{}), 15)
		readingRobots(ctx)()
		if got != "Reading robots.txt" {
			t.Error("initial policy hidden", got)
		}
		phase(ctx, FormatProgress(4, 15, 4, 11, 0, seo.NotFailed{}), 11)
		announceWait(ctx, 10*time.Second, 0, "Waiting between pages for")()
		if !strings.Contains(got, "4 of 15 read") {
			t.Error("lost progress", got)
		}
	})
}
