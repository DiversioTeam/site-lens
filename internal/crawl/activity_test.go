package crawl

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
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
		if len(lines) != 4 || lines[0] != "Reading sitemaps, 12 of 78" || lines[1] != "The site asked us to wait 60 seconds" || lines[2] != lines[1] || lines[3] != "This site asks for 30 seconds between pages: about 7 minutes to go" {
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
