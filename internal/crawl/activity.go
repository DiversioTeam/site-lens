package crawl

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

type activityKey struct{}
type activity struct {
	sync.Mutex
	write       func(string)
	phase, wait string
	remaining   int
}

// WithActivity keeps long requests visible, even when no page has finished.
func WithActivity(ctx context.Context, write func(string)) (context.Context, func()) {
	a := &activity{write: write, phase: "Checking the starting address"}
	done, closed := make(chan struct{}), make(chan struct{})
	tick := time.NewTicker(5 * time.Second)
	go func() {
		defer close(closed)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				a.Lock()
				line := a.phase
				if a.wait != "" {
					line = a.wait
				}
				write(line)
				a.Unlock()
			}
		}
	}()
	return context.WithValue(ctx, activityKey{}, a), func() { close(done); <-closed }
}

func phase(ctx context.Context, line string, left int) {
	if a, _ := ctx.Value(activityKey{}).(*activity); a != nil {
		a.Lock()
		defer a.Unlock()
		a.phase = line
		a.remaining = left
	}
}

func announceWait(ctx context.Context, d, spacing time.Duration, reason string) func() {
	a, _ := ctx.Value(activityKey{}).(*activity)
	// Shorter waits are part of an ordinary crawl. Nobody notices them.
	if a == nil || d <= 2*time.Second {
		return func() {}
	}
	a.Lock()
	defer a.Unlock()
	duration := func(seconds float64) string {
		if seconds == 1 {
			return "1 second"
		}
		return fmt.Sprintf("%g seconds", seconds)
	}
	seconds := math.Ceil(d.Seconds())
	if d < time.Second {
		seconds = math.Ceil(d.Seconds()*10) / 10
	}
	line := reason + " " + duration(seconds)
	if spacing > 0 {
		line = "This site asks for " + duration(spacing.Seconds()) + " between pages"
		if a.remaining > 0 {
			seconds := math.Ceil(d.Seconds() + spacing.Seconds()*float64(a.remaining-1))
			if seconds <= 60 {
				line += ": about " + duration(seconds) + " to go"
			} else {
				line += fmt.Sprintf(": about %.0f minutes to go", math.Ceil(seconds/60))
			}
		}
	}
	a.wait = line
	a.write(line)
	return func() { a.Lock(); a.wait = ""; a.Unlock() }
}

func waitWithNotice(ctx context.Context, d, spacing time.Duration, reason string) error {
	defer announceWait(ctx, d, spacing, reason)()
	return waitForRequest(ctx, d)
}
