package crawl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ProgressOptions controls one invocation. Chunk size is independent of the
// run-wide page and network limits. Only the composition root supplies the
// fingerprint of the run and external inputs (filters, policy, worker).
type ProgressOptions struct {
	RecoveryPoint  func(int64, seo.CrawlCheckpoint, seo.RunMetrics, seo.CrawlCoverage) error
	ResumeCommand  string
	SetupPending   bool
	RetrySetup     func(context.Context) error
	PauseAfter     int
	PauseRequested <-chan struct{}
	ConfigHash     string
	Resume         *seo.CrawlCheckpoint
	// Only the crawler itself can add discoveries after setup. Polling for
	// asynchronous producers would waste the remaining deadline in this mode.
	ClosedFrontier bool
}

// Large queues get a recovery point less often, because each one is a copy.
const recoveryPages = 50

// ErrNoRequestsLeft means that going back would lose pages for good.
var ErrNoRequestsLeft = errors.New("the request limit leaves no room to read the last pages again")

var ErrInterrupt = errors.New("crawl interrupted")
var errPauseRequested = errors.New("pause requested at an attempt boundary")

type savedBackoff struct {
	Errors      int       `json:"errors"`
	Until       time.Time `json:"until"`
	LastRequest time.Time `json:"last_request"`
}

type progressState struct {
	LastLimitedHost string                  `json:"last_limited_host,omitempty"`
	Segments        map[string]int          `json:"segments,omitempty"`
	SetupPending    bool                    `json:"setup_pending,omitempty"`
	Finalizing      bool                    `json:"finalizing,omitempty"`
	Frontier        json.RawMessage         `json:"frontier"`
	Dispositions    map[string]string       `json:"dispositions"`
	Attempted       int                     `json:"attempted"`
	Saved           int                     `json:"saved"`
	Failed          int                     `json:"failed"`
	NotFailed       seo.NotFailed           `json:"not_failed"`
	Depth           int                     `json:"depth"`
	NotBefore       time.Time               `json:"not_before"`
	Backoff         map[string]savedBackoff `json:"backoff,omitempty"`
}

// A chunk ends between attempts. A signal also interrupts network I/O.
func (o *Orchestrator) waitForAdmission(ctx context.Context, completed int) error {
	if o.progress.PauseAfter > 0 && completed >= o.progress.PauseAfter {
		return errPauseRequested
	}
	select {
	case <-o.progress.PauseRequested:
		return errPauseRequested
	default:
	}
	if d := time.Until(o.notBefore); d > 0 {
		defer announceWait(ctx, d, 0, "Waiting between pages for")()
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-o.progress.PauseRequested:
			return errPauseRequested
		case <-timer.C:
		}
	}
	return nil
}

// checkpoint writes down everything that a later resume needs.
func (o *Orchestrator) checkpoint() (cp seo.CrawlCheckpoint, err error) {
	frontier, err := o.scheduler.Snapshot()
	if err != nil {
		return cp, err
	}
	state := progressState{
		LastLimitedHost: o.lastLimitedHost,
		Segments:        o.scheduler.queue.segments,
		SetupPending:    o.progress.SetupPending,
		Finalizing:      o.finalizing,
		Frontier:        frontier, Dispositions: o.dispositions, Attempted: o.attempted,
		Saved: o.savedPages, Failed: o.failedAttempts, NotFailed: o.notFailed, Depth: o.maxDepth, NotBefore: o.notBefore,
		Backoff: make(map[string]savedBackoff),
	}
	o.backoff.mu.Lock()
	for domain, b := range o.backoff.domains {
		if b.consecutiveErrors > 0 {
			state.Backoff[domain] = savedBackoff{b.consecutiveErrors, b.backoffUntil, b.lastRequest}
		}
	}
	o.backoff.mu.Unlock()
	payload, err := json.Marshal(state)
	if err != nil {
		return cp, err
	}
	if len(payload) > maxFrontierBytes+8<<20 {
		return cp, errQueueTooLong
	}
	return seo.CrawlCheckpoint{Version: 1, ConfigHash: o.progress.ConfigHash, Payload: payload}, nil
}

func (o *Orchestrator) saveProgress(ctx context.Context, id int64, stats *OrchestratorStats) error {
	cp, err := o.checkpoint()
	if err != nil {
		if stats == nil && !errors.Is(err, errQueueTooLong) {
			return nil
		} // Some queues contain private addresses. Never persist them.
		return err
	}
	m := o.scheduler.Metrics()
	metrics := seo.RunMetrics{Discovered: m.Discovered, Scheduled: m.Scheduled, Attempted: o.attempted, SavedPages: o.savedPages, FailedAttempts: o.failedAttempts, DepthReached: o.maxDepth}
	// Report pending entries separately. Loading them into o.dispositions
	// would mask their true outcome in subsequent chunks.
	out := maps.Clone(o.dispositions)
	for _, u := range o.scheduler.PendingURLs() {
		if _, ok := out[u]; !ok {
			out[u] = "paused"
		}
	}
	for u, v := range o.scheduler.SkippedURLs() {
		if _, ok := out[u]; !ok {
			out[u] = v
		}
	}
	if stats == nil {
		return o.progress.RecoveryPoint(id, cp, metrics, seo.CrawlCoverage{CompletionReason: "paused", NormalizationVersion: normalize.Version, Dispositions: out})
	}
	stats.Notices = seo.SummarizeCrawl(m.Scheduled, o.attempted, o.savedPages, "paused", out).Notices
	return o.store.PauseRun(ctx, id, cp, metrics, seo.CrawlCoverage{
		CompletionReason: "paused", NormalizationVersion: normalize.Version, Dispositions: out,
	})
}

func (o *Orchestrator) restoreProgress(ctx context.Context, id int64) error {
	if err := o.loadProgress(); err != nil {
		return err
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	// The final compare-and-swap is after every validation and before I/O.
	return o.store.ResumeRun(ctx, id, *o.progress.Resume)
}

// CheckCheckpoint reports whether a crawl with these settings can continue
// from c. It changes nothing.
func CheckCheckpoint(cfg seo.RuntimeConfig, filters *filter.CompiledSet, c seo.CrawlCheckpoint) error {
	_, err := restored(cfg, filters, c)
	return err
}

func restored(cfg seo.RuntimeConfig, filters *filter.CompiledSet, c seo.CrawlCheckpoint) (*Orchestrator, error) {
	o := &Orchestrator{config: cfg, scheduler: NewScheduler(cfg, filters), backoff: newBackoffTracker(),
		progress: ProgressOptions{Resume: &c, ConfigHash: c.ConfigHash}}
	return o, o.loadProgress()
}

// ChargeCheckpoint returns c with the requests that were sent after it, so a
// crawl that ends again right away still knows them. With again, the limit must
// also leave room to repeat them. Nobody recorded the requests that were on
// their way at the end, so one for each worker counts as sent.
func ChargeCheckpoint(cfg seo.RuntimeConfig, filters *filter.CompiledSet, c seo.CrawlCheckpoint, spent, closed []string, again bool) (seo.CrawlCheckpoint, error) {
	repeated := len(spent)
	for range max(1, cfg.Concurrency) {
		spent = append(spent, cfg.SeedURL)
	}
	if again {
		probe, err := restored(cfg, filters, c)
		if err != nil {
			return c, err
		}
		// A crawl without a request left ends before it looks at an address that
		// robots.txt closed, so one more must fit.
		next := append(slices.Clone(spent[:repeated]), cfg.SeedURL)
		if probe.scheduler.ChargeRequests(spent) < len(spent) || probe.scheduler.charge(closed, 0) < len(closed) ||
			probe.scheduler.charge(closed, 0) < len(closed) || probe.scheduler.ChargeRequests(next) < len(next) {
			return c, ErrNoRequestsLeft
		}
	}
	o, err := restored(cfg, filters, c)
	if err != nil {
		return c, err
	}
	o.scheduler.ChargeRequests(spent)
	o.scheduler.charge(closed, 0)
	return o.checkpoint()
}

func (o *Orchestrator) loadProgress() error {
	cp := o.progress.Resume
	if cp.Version != 1 || cp.ConfigHash == "" || cp.ConfigHash != o.progress.ConfigHash {
		return errors.New("different crawl settings or unsupported checkpoint version")
	}
	var state progressState
	dec := json.NewDecoder(bytes.NewReader(cp.Payload))
	dec.DisallowUnknownFields()
	if dec.Decode(&state) != nil || dec.Decode(new(any)) != io.EOF || state.Dispositions == nil || state.Attempted < 0 || state.Saved < 0 || state.Failed < 0 || state.Saved > state.Attempted || state.Failed > state.Attempted-state.Saved || min(state.NotFailed.Denied, state.NotFailed.Elsewhere, state.NotFailed.Limited, state.NotFailed.Later) < 0 || state.NotFailed.Sum() > state.Failed || state.Depth < 0 || depthExceedsLimit(o.config.MaxDepth, state.Depth) || (o.config.MaxURLs > 0 && (state.Attempted > o.config.MaxURLs || state.Attempted == o.config.MaxURLs && !state.Finalizing)) {
		return errors.New("inconsistent crawl progress")
	}
	if err := o.scheduler.Restore(state.Frontier); err != nil {
		return fmt.Errorf("restore frontier: %w", err)
	}
	m := o.scheduler.Metrics()
	// The last waiting links may all have been left out at the pause.
	if o.config.Audit && state.Segments != nil {
		o.scheduler.queue.segments = state.Segments
	}
	o.finalizing = state.Finalizing
	o.lastLimitedHost = state.LastLimitedHost
	o.notFailed = state.NotFailed
	o.progress.SetupPending = state.SetupPending
	if m.Pending == 0 && !state.Finalizing && !state.SetupPending {
		omitted := false
		for _, reason := range o.scheduler.SkippedURLs() {
			if reason == signInSkip {
				omitted = true
				break
			}
		}
		if !omitted {
			return errors.New("empty checkpoint queue")
		}
	}
	if m.Scheduled-m.Pending-m.BudgetSkipped != state.Attempted {
		return errors.New("checkpoint frontier does not reconcile with attempts")
	}
	for domain, b := range state.Backoff {
		if domain == "" || b.Errors <= 0 || b.Errors > state.Attempted || b.LastRequest.IsZero() || b.Until.Before(b.LastRequest) {
			return errors.New("invalid backoff in checkpoint")
		}
		o.backoff.domains[domain] = &domainBackoff{consecutiveErrors: b.Errors, backoffUntil: b.Until, lastRequest: b.LastRequest}
	}
	o.dispositions, o.attempted, o.savedPages, o.failedAttempts, o.maxDepth, o.notBefore = state.Dispositions, state.Attempted, state.Saved, state.Failed, state.Depth, state.NotBefore
	return nil
}

// PausedAccess replays the captured rules as of collection. This private
// snapshot never authorizes a request and is separate from final checks.
func PausedAccess(cp *seo.CrawlCheckpoint, seed string, pages [][]string, via ...string) []seo.AICrawlerPolicy {
	var saved struct {
		Frontier struct {
			Robots map[string]checkpointPolicy `json:"robots"`
		} `json:"frontier"`
	}
	if json.Unmarshal(cp.Payload, &saved) != nil {
		return nil
	}
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	for origin, entry := range saved.Frontier.Robots {
		if entry.FetchedAt.IsZero() {
			continue
		}
		if rules, err := entry.restore(entry.FetchedAt); err == nil {
			s.robots.rules[origin] = rules
		}
	}
	if len(s.robots.rules) == 0 {
		return nil
	}

	var check seo.SiteAIReadiness
	s.CountPageAccess(&check, seed, pages, via...)
	return check.Crawlers
}
