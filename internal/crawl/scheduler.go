// Package crawl implements the technical crawl core.
//
// # How the pieces fit together
//
// The crawl subsystem has four layers that stack from low-level to high-level:
//
//	┌──────────────────────────────────────────────┐
//	│           Orchestrator (orchestrator.go)      │  ← crawl loop & lifecycle
//	│  "Fetch URLs, record results, update metrics" │
//	├──────────────────────────────────────────────┤
//	│  Scheduler (scheduler.go)  │  Fetcher (fetcher.go)  │
//	│  "Which URL next?"        │  "Go get this URL"      │
//	├──────────────────────────────────────────────┤
//	│  Queue (queue.go)  │  Robots (robots.go)  │  Backoff (backoff.go)  │
//	│  "Thread-safe FIFO"│  "Respect robots.txt" │ "Don't hammer servers" │
//	└──────────────────────────────────────────────┘
//
// # Boundary rules (enforced by the import graph)
//
// The orchestrator is the ONLY component that talks to storage.
// It does so through a Store interface (defined in orchestrator.go),
// NOT by importing internal/storage directly. This keeps the crawl
// engine reusable and testable without a real database.
//
// The fetcher, scheduler, queue, robots, and backoff NEVER touch storage.
// They operate on in-memory state and return plain data.
//
// # Why backoff lives here (not in the fetcher)
//
// Backoff is per-domain and survives across multiple fetches to the
// same domain. The backoffTracker is owned by the orchestrator so it
// can persist across the entire crawl run. The fetcher only knows
// about a single URL at a time — it can't track domain-level state.
//
// # Idle drain: how the crawler knows when to stop
//
// Link extraction can discover new URLs after a page is fetched, so the
// scheduler must handle an occasionally-empty queue without assuming the crawl
// is immediately finished. When all currently known URLs are exhausted, the
// queue sits empty. Without an idle-drain mechanism, the scheduler would block
// forever waiting for URLs that may never arrive.
//
// We solve this with an idle timeout: if the queue stays empty for N seconds,
// the scheduler returns ErrQueueDrained, and the orchestrator treats that as a
// graceful completion signal. Newly discovered URLs reset the idle window
// automatically because they get pushed into the queue.
//
// Design invariants (from plan 005):
//   - Normalized URL scheduling with explicit rules for fragments,
//     double slashes, uppercase paths, and query handling.
//   - Deduplication of sitemap seeds and discovered links before scheduling.
//   - Robots rules including can_fetch and explicit crawl-delay support.
//   - One consistent filter DSL for include/exclude crawl rules and issue suppression.
//   - Adaptive backoff for 429, 5xx, and transient connection failures.
//   - Preserved source-page relationships and internal/external classification.
//   - Explicit sampling/capping rules with recording when limits are applied.
//   - Scalable duplication detection using hashes/fingerprints, not O(n²) string similarity.
//   - Durable resume/recovery with explicit queue state and depth restoration.
package crawl

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Tuning parameters for the scheduler.
//
// The idle timeout controls how long the scheduler waits with an empty
// queue before declaring the crawl "drained". The poll interval is how
// often it checks for new URLs (from link extraction) when idle.
const (
	defaultIdleTimeout = 5 * time.Second        // drain after 5s of empty queue
	queuePollInterval  = 100 * time.Millisecond // re-poll interval when queue is empty
)

// ErrQueueDrained is returned by Next() when the queue has been empty
// for the configured idle timeout and no more URLs are expected.
//
// Why this exists: the crawler can temporarily run out of known URLs while
// waiting for link extraction or other producers. Without a drain signal, the
// orchestrator would block forever in its fetch loop. ErrQueueDrained tells it
// "you're done, complete the run gracefully."
//
// Discovered URLs reset the idle timer because they get pushed into the queue
// by AddDiscovered.
var ErrQueueDrained = errors.New("crawl queue drained (idle timeout)")

// Scheduler manages the crawl URL queue, respecting robots rules,
// filters, and concurrency limits.
//
// The scheduler is the "brain" of the crawl — it decides which URL
// to crawl next based on priority, robots rules, and depth limits.
// It's designed as a producer-consumer system:
//   - Producers (AddSeed, AddDiscovered) push URLs into the queue
//   - Consumers (Next) pop URLs and return them to the orchestrator
//
// The scheduler tracks three distinct counts (see Metrics):
//   - Discovered: every unique URL ever submitted (before filtering)
//   - Scheduled:  URLs that passed filter + dedup
//   - Pending:    URLs still waiting in the queue
//
// These counts are NOT the same thing. "Discovered" counts URLs that
// were seen but may have been filtered out. "Scheduled" counts URLs
// that actually made it into the queue. The run metrics (stored in the
// runs table) persist all three so reports can distinguish "we saw it
// but skipped it" from "we never saw it."
type Scheduler struct {
	config seo.RuntimeConfig
	filter *filter.CompiledSet
	queue  *urlQueue
	robots *robotsCache

	// mu protects scheduler metadata that is shared by producers
	// (AddSeed/AddDiscovered), consumers (Next), and observers (Metrics/ResumeState).
	// The queue has its own mutex; this mutex is only for the maps/counters below.
	mu              sync.RWMutex
	discovered      map[string]bool // raw URL → was ever submitted before filter
	seen            map[string]bool // normalized URL → was ever scheduled
	totalDiscovered int             // count of unique raw URLs before filter
	idleTimeout     time.Duration   // how long to wait with empty queue before draining
}

// NewScheduler creates a new crawl scheduler.
//
// The idle timeout defaults to 5 seconds. This means the scheduler
// will wait up to 5 seconds with an empty queue before declaring the
// crawl "drained" and returning ErrQueueDrained. Newly discovered URLs
// reset the idle timer automatically.
//
// Use SetIdleTimeout to change this (e.g., 0 to disable drain entirely).
func NewScheduler(cfg seo.RuntimeConfig, fs *filter.CompiledSet) *Scheduler {
	return &Scheduler{
		config:      cfg,
		filter:      fs,
		queue:       newURLQueue(),
		robots:      newRobotsCache(cfg.UserAgent),
		discovered:  make(map[string]bool),
		seen:        make(map[string]bool),
		idleTimeout: defaultIdleTimeout, // default: drain after 5s of idle
	}
}

// SetIdleTimeout sets the duration the scheduler waits with an empty
// queue before returning ErrQueueDrained. Use 0 to disable (block forever).
//
// This is useful in tests (set to 500ms for fast drain) and in production
// when you know the crawl will receive new URLs from link extraction and
// want to avoid premature draining.
func (s *Scheduler) SetIdleTimeout(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idleTimeout = d
}

// AddSeed adds a URL seed (from sitemap or initial URL) to the queue
// after normalization, filter checking, and depth-limit checking.
//
// Seeds are "intentionally crawled" URLs — they come from sitemaps,
// the user's initial URL, or manual additions. They enter the queue
// at depth 0 (they are not recursively discovered).
//
// Duplicate normalized URLs are silently skipped. Filtered-out URLs
// are discarded without being scheduled.
func (s *Scheduler) AddSeed(rawURL string, depth int) error {
	s.markDiscovered(rawURL)

	nURL, err := normalize.Normalize(rawURL)
	if err != nil {
		return err
	}

	if !s.filterMatch(rawURL, nURL) {
		return nil
	}
	if depthExceedsLimit(s.config.MaxDepth, depth) {
		return nil
	}

	if !s.markScheduled(nURL) {
		return nil
	}
	s.queue.Push(rawURL, nURL, depth, 0)
	return nil
}

// AddDiscovered adds a URL discovered during crawling (from link extraction)
// after normalization, filter checking, depth-limit checking, and within-domain
// validation.
//
// Unlike seeds, discovered URLs enter the queue at depth+1 (one step
// deeper than the page they were discovered on). External URLs are
// skipped unless CrawlExternal is enabled.
func (s *Scheduler) AddDiscovered(rawURL, sourceURL string, depth int, isInternal bool) error {
	s.markDiscovered(rawURL)

	if !s.config.CrawlExternal && !isInternal {
		return nil
	}

	nURL, err := normalize.Normalize(rawURL)
	if err != nil {
		return err
	}

	if !s.filterMatch(rawURL, nURL) {
		return nil
	}
	nextDepth := depth + 1
	if depthExceedsLimit(s.config.MaxDepth, nextDepth) {
		return nil
	}

	if !s.markScheduled(nURL) {
		return nil
	}
	s.queue.Push(rawURL, nURL, nextDepth, 0)
	return nil
}

// Next returns the next URL to crawl, respecting robots crawl-delay.
// Returns rawURL (for HTTP fetch), normalizedURL (for storage dedup),
// and depth. Blocks until a URL is available, the context is cancelled,
// or the queue remains empty for the configured idle timeout.
//
// # How idle drain works
//
// When the queue is empty, Next starts tracking idle time. If the queue
// stays empty for the full idleTimeout, Next returns ErrQueueDrained.
// The orchestrator treats this as a graceful completion signal.
//
// Why 100ms polling? When the queue is empty, we can't just block forever
// because new URLs can arrive at any time from link extraction (AddDiscovered).
// We poll every 100ms so we detect new URLs within 100ms without burning CPU.
//
// # Robots handling
//
// If RespectRobots is enabled, Next:
//  1. Checks allow/disallow rules
//  2. Returns errRobotsDenied for disallowed URLs (caller records the denial)
//  3. Checks crawl-delay and waits if the URL is allowed
//
// If the queue stays empty for the idle timeout, Next returns
// ErrQueueDrained to signal graceful termination.
func (s *Scheduler) Next(ctx context.Context) (rawURL, normURL string, depth int, err error) {
	idleStart := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return "", "", 0, ctx.Err()
		default:
		}

		raw, norm, d := s.queue.Pop()
		if raw == "" {
			// Queue empty: track idle time.
			// When the queue goes empty, we start a timer. If it stays
			// empty for idleTimeout, we drain. This prevents the crawl
			// from blocking forever once URL producers are quiet.
			now := time.Now()
			if idleStart.IsZero() {
				idleStart = now
			}

			idleTimeout := s.getIdleTimeout()
			if idleTimeout > 0 && now.Sub(idleStart) >= idleTimeout {
				return "", "", 0, ErrQueueDrained
			}

			// Brief sleep then re-poll. New URLs from AddDiscovered
			// will be picked up on the next iteration.
			select {
			case <-ctx.Done():
				return "", "", 0, ctx.Err()
			case <-time.After(queuePollInterval):
				continue
			}
		}

		// Got a URL: reset idle start
		idleStart = time.Time{}

		// Skip URLs beyond MaxDepth before doing any network work for robots.txt.
		// MaxDepth=0 means only depth-0 seeds are fetched; negative values are
		// reserved for an explicit future "unlimited" mode.
		// The orchestrator keeps the same check as a defensive guard.
		if depthExceedsLimit(s.config.MaxDepth, d) {
			continue
		}

		// Check robots allow/disallow before reserving a crawl-delay slot.
		// Disallowed URLs are not fetched, so they should not pace later
		// allowed requests to the same origin.
		if s.config.RespectRobots {
			if !s.robots.IsAllowed(raw, s.config.UserAgent) {
				// Return the URL so the caller can record the denial.
				// The URL has been popped; if the caller wants to re-queue
				// on robots.txt changes, it must do so explicitly.
				return raw, norm, d, errRobotsDenied
			}
		}

		// Check robots crawl-delay
		if s.config.RespectRobots {
			if wait := s.robots.WaitUntil(raw); wait > 0 {
				select {
				case <-ctx.Done():
					return "", "", 0, ctx.Err()
				case <-time.After(wait):
				}
			}
		}

		return raw, norm, d, nil
	}
}

// ResumeState returns a serializable snapshot of the scheduler state
// for durable resume.
//
// The snapshot has two independent pieces:
//
//	metadata maps/counters  (protected by s.mu)
//	pending queue items     (protected by urlQueue.mu)
//
// We copy them separately and never hold both locks at once. That keeps the
// locking story simple and avoids future deadlocks when concurrent crawl
// workers and metrics observers are added.
func (s *Scheduler) ResumeState() *ResumeState {
	s.mu.RLock()
	discovered := copyStringSet(s.discovered)
	seen := copyStringSet(s.seen)
	totalDiscovered := s.totalDiscovered
	s.mu.RUnlock()

	return &ResumeState{
		Discovered:      discovered,
		Seen:            seen,
		TotalDiscovered: totalDiscovered,
		Queue:           s.queue.Snapshot(),
	}
}

// RestoreState restores the scheduler from a previous ResumeState.
//
// The discovered set is restored as well as the scheduled set. Without it,
// duplicate raw URLs submitted after resume would inflate the "discovered"
// metric even though they were already seen before the pause/restart.
func (s *Scheduler) RestoreState(state *ResumeState) {
	s.mu.Lock()
	for _, rawURL := range state.Discovered {
		s.discovered[rawURL] = true
	}
	for _, u := range state.Seen {
		s.seen[u] = true
	}
	s.totalDiscovered = state.TotalDiscovered
	if len(state.Discovered) > s.totalDiscovered {
		s.totalDiscovered = len(state.Discovered)
	}
	s.mu.Unlock()

	s.queue.Restore(state.Queue)
}

// ResumeState is a serializable snapshot of scheduler state.
type ResumeState struct {
	Discovered      []string    `json:"discovered"`
	Seen            []string    `json:"seen"`
	TotalDiscovered int         `json:"total_discovered"`
	Queue           []queueItem `json:"queue"`
}

// Metrics returns current scheduler metrics.
// Discovered = all unique URLs submitted via AddSeed/AddDiscovered (before filtering).
// Scheduled  = URLs that passed filter + dedup and are/were in the queue.
// Pending    = URLs currently waiting in the queue.
func (s *Scheduler) Metrics() SchedulerMetrics {
	s.mu.RLock()
	discovered := s.totalDiscovered
	scheduled := len(s.seen)
	s.mu.RUnlock()

	return SchedulerMetrics{
		Discovered: discovered,
		Scheduled:  scheduled,
		Pending:    s.queue.Len(),
	}
}

// SchedulerMetrics holds current state of the scheduler.
type SchedulerMetrics struct {
	Discovered int // total unique raw URLs found (before any filtering)
	Scheduled  int // URLs that passed filter + dedup
	Pending    int // URLs still waiting in queue
}

// filterMatch checks whether a URL should be allowed into the crawl queue.
//
// First principle: filters are a scheduling gate, not a fetch-time error.
// A filtered URL should never reach robots.txt, backoff, the HTTP fetcher, or
// storage attempts. It was seen, but intentionally not scheduled.
//
// Component flow:
//
//	raw URL          → parse path/query/domain → filter.Match(...)
//	                 ↘ fallback to normalized URL if the raw URL is incomplete
//
// We prefer raw components because filter rules are user-facing. If someone
// excludes domain "www.example.com" or query "preview=true", they expect the
// rule to apply to the URL as discovered. The normalized URL is only a fallback
// for callers that pass partially-normalized or scheme-relative strings.
func (s *Scheduler) filterMatch(rawURL, normURL string) bool {
	if s.filter == nil {
		return true
	}

	path, query, domain, ok := filterComponents(rawURL)
	if !ok {
		path, query, domain, ok = filterComponents(normURL)
	}
	if !ok {
		// Normalization already validated the URL before this method is called.
		// If component extraction still fails, fail open instead of silently
		// dropping a URL with no persisted explanation.
		return true
	}

	return s.filter.Match(path, query, domain).Allowed
}

// filterComponents extracts exactly the URL pieces the filter DSL understands.
//
// It intentionally does not normalize away user-visible details except domain
// case and port:
//   - path: escaped URL path, defaulting to "/" for a site root
//   - query: raw query string without the leading "?"
//   - domain: lowercased hostname without port
//
// Keeping this small makes filter behavior easy to explain and test.
func filterComponents(rawURL string) (path, query, domain string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "", "", "", false
	}

	path = u.EscapedPath()
	if path == "" {
		path = "/"
	}

	query = u.RawQuery
	domain = strings.ToLower(u.Hostname())
	if domain == "" {
		return "", "", "", false
	}

	return path, query, domain, true
}

func depthExceedsLimit(maxDepth, depth int) bool {
	return maxDepth >= 0 && depth > maxDepth
}

// getIdleTimeout reads the drain timeout safely.
//
// Tests and future admin controls can change the timeout while a scheduler is
// running. Reading it through the same mutex used by SetIdleTimeout keeps the
// race detector happy and makes the ownership explicit.
func (s *Scheduler) getIdleTimeout() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.idleTimeout
}

// markDiscovered records a raw URL once, before filtering.
//
// This counter answers: "How many distinct URL strings did the crawler see?"
// It intentionally uses the raw URL, not the normalized URL, because operators
// may need to know that the site emitted multiple variants such as fragments or
// tracking parameters even if those variants dedupe to one scheduled page.
func (s *Scheduler) markDiscovered(rawURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discovered[rawURL] {
		return
	}
	s.discovered[rawURL] = true
	s.totalDiscovered++
}

// markScheduled records a normalized URL once, after filtering.
//
// This counter answers: "How many unique normalized URLs were accepted into
// the crawl frontier?" The bool return tells AddSeed/AddDiscovered whether it
// won the dedupe race and should push into the queue.
func (s *Scheduler) markScheduled(normURL string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[normURL] {
		return false
	}
	s.seen[normURL] = true
	return true
}

// copyStringSet converts a map-backed set into a serializable slice.
// Caller must hold the lock protecting values.
func copyStringSet(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	return out
}

// errRobotsDenied is a sentinel error for robots-disallowed URLs.
var errRobotsDenied = &robotsDeniedError{}

type robotsDeniedError struct{}

func (e *robotsDeniedError) Error() string { return "disallowed by robots.txt" }
