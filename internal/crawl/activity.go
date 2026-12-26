package crawl

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

type activityKey struct{}
type activity struct {
	sync.Mutex
	write       func(string)
	phase, wait string
	remaining   int
	countdown   bool
	live        bool
}

// WithActivity keeps long requests visible, even when no page has finished.
func WithActivity(ctx context.Context, write func(string)) (context.Context, func()) {
	return WithActivityOutput(ctx, write, true)
}

// WithActivityOutput writes one notice per wait to a log. A terminal can
// replace that line in place as the remaining time changes.
func WithActivityOutput(ctx context.Context, write func(string), live bool) (context.Context, func()) {
	if !live {
		logLine := write
		seen := map[string]bool{}
		write = func(line string) {
			if !seen[line] {
				seen[line] = true
				logLine(line)
			}
		}
	}
	a := &activity{live: live, write: write, phase: "Checking the starting address"}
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
				if a.countdown {
					a.Unlock()
					continue
				}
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
		if a.live && a.phase != line && strings.HasPrefix(line, "Reading") {
			a.write(line)
		}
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

	line := reason + " " + duration(seconds)
	if a.live && spacing == 0 && strings.HasPrefix(reason, "Waiting between") {
		progress, _, _ := strings.Cut(a.phase, ", ")
		line = progress + ", " + duration(seconds) + " between pages"
	} else if spacing > 0 && a.live {
		progress, _, _ := strings.Cut(a.phase, ", ")
		if a.remaining == 0 {
			progress = a.phase
		}
		line = progress + ", " + duration(spacing.Seconds()) + " between pages"
		if a.remaining > 0 {
			seconds = math.Ceil(d.Seconds() + spacing.Seconds()*float64(a.remaining-1))
			left := duration(seconds)
			if seconds >= 90 {
				left = fmt.Sprintf("%.0f minutes", math.Round(seconds/60))
			}
			line += ", about " + left + " left"
		}
	} else if spacing > 0 {
		line = "This site asks for " + duration(spacing.Seconds()) + " between pages"
		if a.remaining > 0 {
			seconds := math.Ceil(d.Seconds() + spacing.Seconds()*float64(a.remaining-1))
			line += ": about " + duration(seconds) + " to go"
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

// Use the absolute deadline so slow writes and delayed ticks never extend the wait.
func retryCountdown(ctx context.Context, until time.Time, next, total int) error {
	a, _ := ctx.Value(activityKey{}).(*activity)
	if a == nil {
		return waitForRequest(ctx, time.Until(until))
	}
	defer func() { a.Lock(); a.countdown = false; a.Unlock() }()
	for {
		d := time.Until(until)
		if d <= 0 {
			return context.Cause(ctx)
		}
		seconds := int(math.Ceil(d.Seconds()))
		unit := "seconds"
		if seconds == 1 {
			unit = "second"
		}
		a.Lock()
		a.countdown = true
		if next > 0 {
			a.write(fmt.Sprintf("The site asked us to slow down. Next try in %d %s, %d of %d", seconds, unit, next, total))
		} else {
			a.write(fmt.Sprintf("The site asked us to slow down. Next request in %d %s", seconds, unit))
		}
		a.Unlock()
		if !a.live {
			return waitForRequest(ctx, time.Until(until))
		}
		if err := waitForRequest(ctx, time.Until(until)-time.Duration(seconds-1)*time.Second); err != nil {
			return err
		}
	}
}

// Show the initial policy fetch without losing a later page count on a cache miss.
func readingRobots(ctx context.Context) func() {
	a, _ := ctx.Value(activityKey{}).(*activity)
	if a == nil || !a.live {
		return func() {}
	}
	a.Lock()
	defer a.Unlock()
	if a.remaining > 0 && !strings.HasPrefix(a.phase, "0 ") {
		return func() {}
	}
	previous := a.phase
	a.phase = "Reading robots.txt"
	a.write(a.phase)
	return func() { a.Lock(); a.phase = previous; a.Unlock() }
}
