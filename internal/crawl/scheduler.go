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
	"maps"
	"net/http"
	"net/url"
	"path"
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
	sampleEntries int
	budgetSkipped int
	seedResult    *FetchResult
	seedVia       []string                         // addresses of the new site that the seed went through
	privateAccess map[string][]seo.AICrawlerPolicy // guarded by robots.mu
	// Discovery producers may perform network work. Never hold mu while reading a manifest.
	discoveryMu   sync.Mutex
	discovery     seo.Discovery
	manifestsSeen map[string]bool
	config        seo.RuntimeConfig
	filter        *filter.CompiledSet
	queue         *urlQueue
	robots        *robotsCache
	policy        *requestPolicy
	aux           *http.Client
	skipped       map[string]string

	// mu protects scheduler metadata that is shared by producers
	// (AddSeed/AddDiscovered), consumers (Next), and observers (Metrics/ResumeState).
	// The queue has its own mutex; this mutex is only for the maps/counters below.
	mu              sync.RWMutex
	discovered      map[string]bool // raw spelling or its digest, for pre-filter counts
	growth          *growthTracker  // optional per-family admission budgets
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
	s := &Scheduler{
		discovery: seo.Discovery{Version: 1}, manifestsSeen: make(map[string]bool),
		policy:      newRequestPolicy(cfg),
		skipped:     make(map[string]string),
		config:      cfg,
		filter:      fs,
		queue:       newURLQueue(),
		robots:      newRobotsCache(cfg.UserAgent),
		discovered:  make(map[string]bool),
		growth:      newGrowthTracker(cfg.Growth),
		seen:        make(map[string]bool),
		idleTimeout: defaultIdleTimeout, // default: drain after 5s of idle
	}
	if cfg.Audit {
		s.queue.seed = cfg.SeedURL
		s.queue.quota = max(1, cfg.MaxURLs/2)
		if cfg.RespectRobots {
			s.queue.denied = s.robots.deniedNow
		}
		s.queue.segments = map[string]int{}
	}
	s.setAuxTransport(nil)
	return s
}

// The bootstrap request for robots.txt shares the policy transport and
// budgets, but must not recursively consult robots.txt itself.
func (s *Scheduler) setAuxTransport(base http.RoundTripper) {
	transport := boundedTransport(base)
	s.robots.policy = s.policy
	s.robots.client.Timeout = 0
	s.robots.client.Transport = &policyTransport{s: s, base: transport, robotsFile: true, timeout: defaultRobotsFetchTimeout}
	s.aux = &http.Client{Transport: &policyTransport{s: s, base: transport, timeout: defaultSitemapFetchTimeout}}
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
	return s.schedule(rawURL, depth, true, true)
}

// AddDiscovered never expands the set of operator-approved origins. An old HTTP
// link of an HTTPS site is read at its HTTPS address and never without TLS.
func (s *Scheduler) AddDiscovered(rawURL, sourceURL string, depth int, isInternal bool) error {
	if secure := normalize.Secure(sourceURL, rawURL); secure != "" && !s.config.CrawlExternal {
		rawURL, isInternal = secure, true
	}
	return s.scheduleFrom(rawURL, sourceURL, depth+1, discoveredCandidate, internalOrUpgrade(rawURL, sourceURL, isInternal))
}

func internalOrUpgrade(rawURL, sourceURL string, isInternal bool) bool {
	// HTTP and HTTPS are different origins for link counts. An upgrade
	// can still be queued, subject to the seed policy and the new site's rules.
	eligible := isInternal
	if !eligible && strings.HasPrefix(sourceURL, "http://") {
		if to, err := url.Parse(rawURL); err == nil {
			eligible = defaultUpgrade(pageOrigin(sourceURL), to, normalize.Origin(to))
		}
	}
	return eligible
}

// A refresh has its own request budget entry but does not add a link hop.
func (s *Scheduler) forward(key, source, target string, depth int) {
	dest, err := normalize.Normalize(target)
	if err != nil || dest == key {
		return
	}
	internal := internalOrUpgrade(target, source, pageOrigin(source) == pageOrigin(target))
	if s.scheduleFrom(target, "", depth, discoveredCandidate, internal) != nil {
		return
	}
	s.queue.prioritize(dest, key, depth)
}

type candidateSource uint8

const (
	discoveredCandidate candidateSource = iota
	operatorSeed
	inventoryCandidate
)

func (s *Scheduler) schedule(rawURL string, depth int, seed, isInternal bool) error {
	source := discoveredCandidate
	if seed {
		source = operatorSeed
	}
	return s.scheduleFrom(rawURL, "", depth, source, isInternal)
}

func (s *Scheduler) scheduleFrom(rawURL, sourceURL string, depth int, source candidateSource, isInternal bool) error {
	if u, err := url.Parse(rawURL); err == nil && normalize.EmailPath(u) {
		if source == operatorSeed {
			return errors.New("This is an email link. Start with a web page.")
		}
		return nil
	}
	if s.config.Audit && source == discoveredCandidate && auditAsset(rawURL) {
		return nil
	}
	s.markDiscovered(rawURL)
	nURL, err := normalize.Normalize(rawURL)
	if err != nil {
		return err
	}
	switch {
	case !isInternal && !s.config.CrawlExternal:
		s.skip(nURL, "scope")
	case !s.filterMatch(rawURL, nURL):
		s.skip(nURL, "filter")
	case depthExceedsLimit(s.config.MaxDepth, depth):
		s.skip(nURL, "depth")
	case s.policy.checkURL(rawURL, source == operatorSeed) != nil:
		s.skip(nURL, "scope")
		if source == operatorSeed {
			return ErrOutOfScope
		}
	case s.config.Audit && sourceURL != "" && s.queue.promote(nURL, sourceURL, depth):
	case s.markScheduled(nURL, source != discoveredCandidate):
		parent, _ := normalize.Normalize(sourceURL)
		s.queue.pushItem(queueItem{Discovered: source == discoveredCandidate, RawURL: rawURL, NormURL: nURL, Depth: depth, Parent: parent})
	}
	return nil
}

func (s *Scheduler) skip(normURL, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.skipped[normURL] != signInSkip && s.skipped[normURL] != "request_limit" && s.skipped[normURL] != "evaluated" && !s.seen[normURL] && !growthSkipped(s.skipped[normURL]) {
		s.skipped[normURL] = reason
	}
}

// SkippedURLs excludes identities later admitted by another discovery path.
func (s *Scheduler) SkippedURLs() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.skipped)
}

// PendingURLs records the remaining frontier in queue order.
func (s *Scheduler) PendingURLs() []string {
	items := s.queue.Snapshot()
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.NormURL)
	}
	return out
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
//  3. Leaves pacing to the transport so redirects and retries obey the same clock
//
// If the queue stays empty for the idle timeout, Next returns
// ErrQueueDrained to signal graceful termination.
func (s *Scheduler) Next(ctx context.Context) (rawURL, normURL string, depth int, err error) {
	rawURL, normURL, depth, err = s.nextCandidate(ctx)
	if err == nil && s.config.RespectRobots {
		err = s.robots.authorize(ctx, rawURL, false)
		if err == nil {
			origin, _, _, _ := robotsRequestParts(rawURL)
			err = s.policy.available(origin)
		}
	}
	return
}

// The orchestrator always has a policy transport. It checks robots at dispatch,
// including every redirect and retry. Preflighting the same request in Next
// would spend two robots lookups on origins requiring revalidation.
func (s *Scheduler) nextCandidate(ctx context.Context) (rawURL, normURL string, depth int, err error) {
	item, err := s.nextItem(ctx)
	return item.RawURL, item.NormURL, item.Depth, err
}

func (s *Scheduler) nextItem(ctx context.Context) (queueItem, error) {
	ctx, cancel := context.WithDeadlineCause(ctx, s.Deadline(), ErrRequestBudget)
	defer cancel()
	idleStart := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return queueItem{}, context.Cause(ctx)
		default:
		}

		blocked := s.DeferredOrigins()
		s.policy.mu.Lock()
		for origin, until := range s.policy.retryAt {
			if time.Now().Before(until) {
				blocked[origin] = "waiting"
			}
		}
		s.policy.mu.Unlock()
		var item queueItem
		if a := s.seedResult; a != nil && len(blocked) > 0 {
			item = s.queue.take(a.RawURL) // Its answer is here already.
		}
		if item.RawURL == "" {
			item = s.queue.popReady(blocked)
		}
		if item.RawURL == "" && len(blocked) > 0 && s.queue.Len() > 0 {
			// No other site is ready. Let the transport wait for the retry.
			item = s.queue.popReady(s.DeferredOrigins())
		}
		raw, d := item.RawURL, item.Depth
		if raw == "" && len(blocked) > 0 && s.queue.Len() > 0 {
			return queueItem{}, ErrQueueDrained
		}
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
				return queueItem{}, ErrQueueDrained
			}

			// Brief sleep then re-poll. New URLs from AddDiscovered
			// will be picked up on the next iteration.
			select {
			case <-ctx.Done():
				return queueItem{}, context.Cause(ctx)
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

		// Re-check restored queue items before any network activity.
		if err := s.policy.checkURL(raw, false); err != nil {
			return item, err
		}
		origin, _, _, _ := robotsRequestParts(raw)
		if s.seedResult != nil && raw == s.seedResult.RawURL {
			return item, nil
		}
		if err := s.policy.available(origin); err != nil {
			return item, err
		}
		return item, nil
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
	var owners []string
	if s.growth != nil {
		owners = copyStringSet(s.growth.owners)
	}
	s.mu.RUnlock()

	s.policy.mu.Lock()
	origin := s.policy.origin
	s.policy.mu.Unlock()
	return &ResumeState{
		Origin:          origin,
		Skipped:         s.SkippedURLs(),
		Discovered:      discovered,
		Seen:            seen,
		TotalDiscovered: totalDiscovered,
		OwnerSeeds:      owners,
		Queue:           s.queue.Snapshot(),
	}
}

// RestoreState restores the scheduler from a previous ResumeState.
//
// The discovered set is restored as well as the scheduled set. Without it,
// duplicate raw URLs submitted after resume would inflate the "discovered"
// metric even though they were already seen before the pause/restart.
func (s *Scheduler) RestoreState(state *ResumeState) {
	growth := newGrowthTracker(s.config.Growth)
	if !growth.replay(state) {
		return
	}
	s.restoreState(state, growth)
}

func (s *Scheduler) restoreState(state *ResumeState, growth *growthTracker) {
	if state.Origin != "" {
		_ = s.policy.checkURL(state.Origin, true)
	}
	s.mu.Lock()
	s.growth = growth
	maps.Copy(s.skipped, state.Skipped)
	s.budgetSkipped = 0
	for key, reason := range s.skipped {
		if reason == "budget" { // Older version 1 checkpoints.
			reason = "request_limit"
			s.skipped[key] = reason
		}
		if reason == "request_limit" {
			s.budgetSkipped++
		}
	}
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
	Origin          string            `json:"origin,omitempty"`
	Skipped         map[string]string `json:"skipped,omitempty"`
	Discovered      []string          `json:"discovered"`
	Seen            []string          `json:"seen"`
	OwnerSeeds      []string          `json:"owner_seeds,omitempty"`
	TotalDiscovered int               `json:"total_discovered"`
	Queue           []queueItem       `json:"queue"`
}

// Metrics returns current scheduler metrics.
// Discovered = all unique URLs submitted via AddSeed/AddDiscovered (before filtering).
// Scheduled  = URLs that passed filter + dedup and are/were in the queue.
// Pending    = URLs currently waiting in the queue.
func (s *Scheduler) Metrics() SchedulerMetrics {
	s.mu.RLock()
	discovered := s.totalDiscovered
	skipped := s.budgetSkipped
	scheduled := len(s.seen) + skipped
	s.mu.RUnlock()

	return SchedulerMetrics{
		Discovered: discovered,
		Scheduled:  scheduled, BudgetSkipped: skipped,
		Pending: s.queue.Len(),
	}
}

// SchedulerMetrics holds current state of the scheduler.
type SchedulerMetrics struct {
	BudgetSkipped int
	Discovered    int // total unique raw URLs found (before any filtering)
	Scheduled     int // URLs that passed filter + dedup
	Pending       int // URLs still waiting in queue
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
	key := discoveryIdentity(rawURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discovered[key] {
		return
	}
	s.discovered[key] = true
	s.totalDiscovered++
}

// A candidate rejected before dispatch spends no logical attempt.
func (s *Scheduler) unschedule(key, reason string) {
	s.queue.forgetSeed(key, s.config.SeedURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.seen, key)
	s.skipped[key] = reason
	if reason == "request_limit" {
		s.budgetSkipped++
	}
	if g := s.growth; g != nil {
		if g.owners[key] {
			delete(g.owners, key)
		} else {
			g.adjust(key, -1)
		}
	}
}

// A saved redirect destination satisfies a discovery, but an explicit
// seed still needs its own attempt. Keep this decision through resume.
func (s *Scheduler) savedDestination(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[key] {
		q := s.queue
		q.mu.Lock()
		defer q.mu.Unlock()
		if !q.index[key] {
			return
		}
		for i, item := range q.items {
			if item.NormURL != key {
				continue
			}
			if !item.Discovered || item.Priority != 0 {
				return
			}
			q.items = append(q.items[:i], q.items[i+1:]...)
			delete(q.index, key)
			delete(s.seen, key)
			if s.growth != nil {
				s.growth.adjust(key, -1)
			}
			break
		}
	}
	s.skipped[key] = "evaluated"
}

// markScheduled records a normalized URL once, after filtering.
//
// This counter answers: "How many unique normalized URLs were accepted into
// the crawl frontier?" The bool return tells AddSeed/AddDiscovered whether it
// won the dedupe race and should push into the queue.
func (s *Scheduler) markScheduled(normURL string, owner bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.skipped[normURL] == signInSkip || s.skipped[normURL] == "request_limit" || s.seen[normURL] || (!owner && s.skipped[normURL] == "evaluated") {
		return false
	}
	if s.growth != nil {
		if reason := s.growth.admit(normURL, owner); reason != "" {
			s.skipped[normURL] = reason
			return false
		}
	}
	s.seen[normURL] = true
	delete(s.skipped, normURL)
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

func auditAsset(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Base(u.Path)) {
	case "feed", "rss", "atom", "rss.xml", "atom.xml", "feed.xml", "index.xml", "feed.json":
		return true
	}
	if u.Query().Get("feed") != "" {
		return true
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".rss", ".atom":
		return true
	case ".jpg", ".jpeg", ".webp", ".avif", ".png", ".gif", ".svg", ".bmp", ".ico", ".heic", ".tiff", ".tif",
		".mov", ".mp4", ".m4v", ".webm", ".avi", ".mkv", ".mpeg", ".mpg", ".wmv", ".ogv",
		".mp3", ".wav", ".flac", ".aac", ".m4a", ".ogg", ".oga", ".opus",
		".woff", ".woff2", ".otf", ".ttf", ".eot",
		".zip", ".rar", ".tar", ".gz", ".tgz", ".xz", ".bz2", ".7z", ".zst",
		".exe", ".msi", ".dmg", ".pkg", ".apk", ".deb", ".rpm", ".iso", ".jar", ".wasm", ".js", ".mjs":
		return true
	}
	return false
}
