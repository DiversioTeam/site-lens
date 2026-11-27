package crawl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Tuning parameters for the orchestrator.
//
// Metrics are flushed to storage periodically rather than after every
// URL. This avoids excessive DB writes (50 URLs per batch) while keeping
// the UI responsive (at most 30s staleness).
const (
	metricsFlushInterval = 30 * time.Second // flush counters to storage at least this often
	metricsFlushBatch    = 50               // flush counters after this many URLs
)

// ────────────────────────────────────────────────────────────────
// Orchestrator — the crawl loop
// ────────────────────────────────────────────────────────────────
//
// The orchestrator is the conductor of the crawl. It wires together
// the scheduler (which URL next?), the fetcher (go get it), the
// backoff tracker (don't hammer the server), and the Store (persist
// everything). It runs the main crawl loop and manages the run's
// lifecycle state machine.
//
// # Lifecycle state machine
//
// Every crawl run follows a strict state machine. Invalid transitions
// are rejected by the storage layer:
//
//                    ┌──────────┐
//                    │  queued  │  ← run is created
//                    └────┬─────┘
//                         │ Run()
//                    ┌────▼─────┐
//              ┌────►│  running  │◄──────┐
//              │     └────┬─────┘       │
//              │          │             │ pause (TransitionRun)
//              │          │             │
//              │    ┌─────┼──────┐      │
//              │    │     │      │      │
//              │    │     │ ctx.Cancel()│
//              │    │     │      │      │
//        ┌─────┴─┐  │  ┌──▼───┐  │  ┌───┴─────┐
//        │ paused │  │  │stop- │  │  │completed│  ← queue drained or MaxURLs
//        └────────┘  │  │ping  │  │  └─────────┘
//                    │  └──┬───┘  │
//                    │     │      │
//                    │  ┌──▼───┐  │
//                    │  │stopped│  │  ← graceful shutdown done
//                    │  └──────┘  │
//                    │            │
//                    │  ┌─────────▼──┐
//                    └──┤   failed   │  ← unrecoverable error
//                       └────────────┘
//
// Key rule: the orchestrator only transitions FROM "running".
// The initial queued→running transition happens at the start of Run().
//
// # Store interface — the boundary between crawl and storage
//
// internal/crawl MUST NOT import internal/storage. This keeps the
// crawl engine reusable and testable without a real database.
//
// Instead, the orchestrator depends on a Store interface (defined below).
// The CLI layer (cmd/site-lens) creates an adapter that wraps *storage.DB
// and satisfies Store. The adapter lives in internal/adapter/.
//
// This pattern (dependency inversion) means:
//   - Crawl code never touches SQL
//   - Storage code never touches HTTP
//   - Tests can use a fake Store (see fetcher_test.go)
//   - The boundary is enforced by the Go import graph

// ────────────────────────────────────────────────────────────────
// Store interface — decouples crawl from storage
// ────────────────────────────────────────────────────────────────

// Store is the persistence interface the orchestrator uses.
//
// It is a narrow interface: only the operations the orchestrator
// actually needs. Not a general-purpose CRUD API. This keeps the
// contract small and easy to implement (real DB for production,
// in-memory fake for tests).
type Store interface {
	// SaveAttempt records a single URL fetch attempt.
	// Called once per URL, regardless of outcome (success, error, robots denied).
	SaveAttempt(ctx context.Context, a AttemptRecord) error

	// SavePage records a successful HTML page.
	// Returns (true, nil) if a new row was inserted.
	// Returns (false, nil) if skipped due to duplicate normalized URL.
	// The "inserted" bool lets the orchestrator know whether to increment savedPages.
	SavePage(ctx context.Context, p PageRecord) (inserted bool, err error)

	// SaveLinks records extracted source→target link edges for a page.
	SaveLinks(ctx context.Context, links []LinkRecord) error

	// UpdateMetrics updates the run counters in a single atomic UPDATE.
	// Pass empty string for checkpointJSON to leave the checkpoint unchanged.
	UpdateMetrics(ctx context.Context, runID int64, discovered, scheduled,
		attempted, savedPages, failedAttempts, depthReached int,
		checkpointJSON string) error

	// TransitionRun attempts an atomic state transition (e.g., queued→running).
	// Must use WHERE state = ? to prevent races.
	TransitionRun(ctx context.Context, runID int64, from, to string) error
}

// PageExtractor is the deterministic HTML extraction boundary used by the
// orchestrator after successful HTML fetches.
//
// The interface lives in crawl so internal/crawl does not import
// internal/extract. Callers wire a concrete extractor in from the outside:
//
//	cmd/site-lens ─▶ crawl.OrchestratorConfig{Extractor: extract.NewHTMLExtractor()}
//
// Tests can pass a tiny fake extractor. Production can pass the real extractor.
// The crawl core only knows that HTML bytes become a typed PageExtraction.
type PageExtractor interface {
	Extract(ctx context.Context, pageURL string, body []byte) (seo.PageExtraction, error)
}

type noopPageExtractor struct{}

func (noopPageExtractor) Extract(context.Context, string, []byte) (seo.PageExtraction, error) {
	return seo.PageExtraction{}, nil
}

// AttemptRecord holds the data for a single URL fetch attempt.
// Mirrors the url_attempts table columns. Every fetch produces one of these,
// even if no HTTP response was received.
type AttemptRecord struct {
	RunID             int64
	RawURL            string
	NormalizedURL     string
	AttemptNumber     int
	StatusCode        *int // nil if no HTTP response was received
	ContentType       string
	ContentLength     int64
	ErrorType         string // maps to seo.AttemptStatus (e.g., "dns_error", "timeout")
	ErrorMessage      string
	ResponseTimeMs    int
	RobotsAllowed     *bool // nil = not checked, true = allowed, false = denied
	RedirectChainJSON string
}

// PageRecord holds the data for a saved page.
// Mirrors the saved_pages table columns. Only created for successful HTML fetches.
type PageRecord struct {
	RunID              int64
	RawURL             string
	NormalizedURL      string
	CanonicalURL       string
	StatusCode         int
	ContentType        string
	ContentLength      int64
	Title              string
	MetaDescription    string
	H1                 string
	H1Count            int
	H2                 []string
	H3                 []string
	WordCount          int
	Lang               string
	Charset            string
	Viewport           string
	RobotsMeta         string
	MetaTags           []seo.MetaTag
	OGTags             map[string][]string
	TwitterTags        map[string][]string
	JSONLD             []seo.JSONLDRecord
	Analytics          []seo.AnalyticsMarker
	Images             []seo.ImageReference
	Hreflang           []seo.HreflangReference
	ContentSignals     seo.ContentSignals
	Accessibility      seo.AccessibilitySignals
	InternalLinksCount int
	ExternalLinksCount int
	TextHash           string
	MainText           string
	MainTextTruncated  bool
	Depth              int
	IsInternal         bool
	ResponseTimeMs     int
}

// LinkRecord holds one source→target link edge extracted from an HTML page.
//
// It mirrors the links table but stays storage-agnostic. The orchestrator
// normalizes target URLs and recomputes internal/external classification before
// building this record so storage and scheduling do not blindly trust the
// extractor output.
type LinkRecord struct {
	RunID        int64
	SourceURL    string
	TargetURL    string
	AnchorText   string
	IsInternal   bool
	TargetDomain string
	Placement    seo.LinkPlacement
}

// ────────────────────────────────────────────────────────────────
// Orchestrator struct and constructor
// ────────────────────────────────────────────────────────────────

// Orchestrator manages the crawl lifecycle.
//
// It owns the backoff tracker (per-domain state) and the running counters
// (attempted, savedPages, failedAttempts, maxDepth). These counters are
// periodically flushed to storage via UpdateMetrics.
//
// The orchestrator is intentionally single-threaded in V1. Concurrency
// (multiple goroutines fetching in parallel) will be added later as a
// caller-provided worker pool.
type Orchestrator struct {
	config    seo.RuntimeConfig
	scheduler *Scheduler
	fetcher   *Fetcher
	extractor PageExtractor
	backoff   *backoffTracker
	store     Store
	logger    *log.Logger

	// Running counters — incremented in the crawl loop, flushed periodically.
	// These are the orchestrator's "working memory" of the run's progress.
	attempted      int
	savedPages     int
	failedAttempts int
	maxDepth       int
	lastFlush      time.Time
}

// OrchestratorConfig holds the dependencies for creating an orchestrator.
// All fields are required except Extractor (defaults to a no-op extractor) and
// Logger (defaults to the standard logger).
type OrchestratorConfig struct {
	Config    seo.RuntimeConfig
	Scheduler *Scheduler
	Fetcher   *Fetcher
	Extractor PageExtractor
	Store     Store
	Logger    *log.Logger
}

// NewOrchestrator creates a new crawl orchestrator.
func NewOrchestrator(cfg OrchestratorConfig) *Orchestrator {
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	if cfg.Extractor == nil {
		cfg.Extractor = noopPageExtractor{}
	}
	return &Orchestrator{
		config:    cfg.Config,
		scheduler: cfg.Scheduler,
		fetcher:   cfg.Fetcher,
		extractor: cfg.Extractor,
		backoff:   newBackoffTracker(),
		store:     cfg.Store,
		logger:    cfg.Logger,
	}
}

// ────────────────────────────────────────────────────────────────
// Run — the main entry point
// ────────────────────────────────────────────────────────────────

// Run executes the crawl loop until completion, cancellation, or error.
//
// It handles the full lifecycle:
//
//  1. Transition run from "queued" to "running"
//  2. Enter the crawl loop (crawlLoop)
//  3. On completion: flush final metrics, transition to "completed"
//  4. On context cancel: transition running→stopping→stopped
//  5. On error: transition to "failed"
//
// Returns OrchestratorStats even on error (partial progress is preserved).
func (o *Orchestrator) Run(ctx context.Context, runID int64) (*OrchestratorStats, error) {
	o.logger.Printf("orchestrator: starting crawl run %d (max_urls=%d, max_depth=%d, concurrency=%d)",
		runID, o.config.MaxURLs, o.config.MaxDepth, o.config.Concurrency)

	// 1. Transition to running
	if err := o.store.TransitionRun(ctx, runID, string(seo.RunQueued), string(seo.RunRunning)); err != nil {
		return nil, fmt.Errorf("transition run %d to running: %w", runID, err)
	}

	// 2. Enter the crawl loop
	stats, err := o.crawlLoop(ctx, runID)

	// 3-5. Determine final state
	if err != nil {
		if ctx.Err() != nil {
			// Context was cancelled (e.g., user pressed Ctrl+C, or timeout).
			// Graceful shutdown: running→stopping→stopped.
			// Errors from these transitions are intentionally ignored (_)
			// because the run might already be in a different state.
			o.logger.Printf("orchestrator: context cancelled, stopping gracefully")
			_ = o.store.TransitionRun(ctx, runID, string(seo.RunRunning), string(seo.RunStopping))
			_ = o.store.TransitionRun(ctx, runID, string(seo.RunStopping), string(seo.RunStopped))
		} else {
			// Unrecoverable error during crawl (not a cancellation).
			o.logger.Printf("orchestrator: crawl error: %v", err)
			_ = o.store.TransitionRun(ctx, runID, string(seo.RunRunning), string(seo.RunFailed))
		}
		return stats, err
	}

	// Successful completion: flush final metrics and transition to completed.
	o.flushMetrics(ctx, runID)

	if err := o.store.TransitionRun(ctx, runID, string(seo.RunRunning), string(seo.RunCompleted)); err != nil {
		return stats, fmt.Errorf("transition run %d to completed: %w", runID, err)
	}

	o.logger.Printf("orchestrator: crawl complete (attempted=%d, saved=%d, failed=%d, max_depth=%d)",
		stats.Attempted, stats.SavedPages, stats.FailedAttempts, stats.MaxDepth)
	return stats, nil
}

// ────────────────────────────────────────────────────────────────
// crawlLoop — the main fetch loop
// ────────────────────────────────────────────────────────────────
//
// This is where the actual crawling happens. The loop:
//
//  1. Checks for context cancellation (graceful shutdown)
//  2. Checks MaxURLs cap (stop if we've crawled enough)
//  3. Gets the next URL from the scheduler (blocks until available/drained)
//  4. Checks depth limit (skip if too deep)
//  5. Checks per-domain backoff (wait if the server asked us to)
//  6. Fetches the URL via the HTTP fetcher
//  7. Records the attempt (every fetch, success or failure)
//  8. Updates backoff state (success resets, error increases)
//  9. Extracts metadata/content signals, saves pages, and records/discovers links
//  10. Periodically flushes metrics to storage
//  11. Sleeps for the configured inter-request delay
//
// The loop exits when:
//  - The queue drains (no more URLs, idle timeout elapsed)
//  - MaxURLs cap is reached
//  - Context is cancelled
//  - An unrecoverable error occurs

// crawlLoop is the main fetch-loop. It fetches URLs one at a time
// (concurrency is the caller's responsibility; for V1 we do serial).
func (o *Orchestrator) crawlLoop(ctx context.Context, runID int64) (*OrchestratorStats, error) {
	// Flush initial metrics so the run shows discovered/scheduled counts
	// even before the first URL is fetched.
	o.flushMetrics(ctx, runID)
	o.lastFlush = time.Now()

	for {
		// ── Step 1: Check context ──────────────────────────────
		select {
		case <-ctx.Done():
			return o.stats(), ctx.Err()
		default:
		}

		// ── Step 2: Check MaxURLs cap ──────────────────────────
		// MaxURLs=0 means "unlimited". We check BEFORE processing the
		// next URL so we never exceed the cap by one. Robots-denied URLs
		// count because they still produce url_attempts rows.
		if o.config.MaxURLs > 0 && o.attempted >= o.config.MaxURLs {
			o.logger.Printf("orchestrator: reached MaxURLs cap (%d)", o.config.MaxURLs)
			return o.stats(), nil
		}

		// ── Step 3: Get next URL from scheduler ────────────────
		rawURL, normURL, depth, err := o.scheduler.Next(ctx)
		if err != nil {
			if errors.Is(err, ErrQueueDrained) {
				// All URLs have been fetched and no new ones arrived
				// within the idle timeout. Normal completion.
				o.logger.Printf("orchestrator: queue drained (idle timeout)")
				return o.stats(), nil
			}
			if ctx.Err() != nil {
				return o.stats(), ctx.Err()
			}
			if !errors.Is(err, errRobotsDenied) {
				return o.stats(), err
			}
			// Robots denied: the scheduler already popped the URL.
			// Record the denial as an attempt so it appears in reports and
			// contributes to MaxURLs/failed-attempt metrics consistently.
			o.logger.Printf("orchestrator: robots denied %s", rawURL)
			if depth > o.maxDepth {
				o.maxDepth = depth
			}
			o.recordAttempt(ctx, runID, rawURL, normURL, nil,
				"", 0, 0, "",
				string(seo.AttemptRobotsDenied), err.Error(), false)
			o.attempted++
			o.failedAttempts++
			if o.attempted%metricsFlushBatch == 0 || time.Since(o.lastFlush) > metricsFlushInterval {
				o.flushMetrics(ctx, runID)
				o.lastFlush = time.Now()
			}
			continue
		}

		// ── Step 4: Check depth limit ──────────────────────────
		// URLs beyond MaxDepth are skipped without recording an attempt.
		// They were discovered but intentionally not fetched.
		if depthExceedsLimit(o.config.MaxDepth, depth) {
			o.logger.Printf("orchestrator: skipping %s (depth %d > max %d)", rawURL, depth, o.config.MaxDepth)
			continue
		}

		// ── Step 5: Check per-domain backoff ───────────────────
		// If the domain is in backoff (from a previous 429/5xx),
		// wait before making the next request. This is separate from
		// the fetcher's retry backoff — that's for retrying the SAME
		// URL, this is for waiting before fetching a DIFFERENT URL
		// on the same domain.
		domain := extractDomain(rawURL)
		if wait := o.backoff.WaitUntil(domain); wait > 0 {
			select {
			case <-ctx.Done():
				return o.stats(), ctx.Err()
			case <-time.After(wait):
			}
		}

		// ── Step 6: Fetch the URL ──────────────────────────────
		result := o.fetcher.Fetch(ctx, rawURL)

		// ── Track maximum depth reached ────────────────────────
		if depth > o.maxDepth {
			o.maxDepth = depth
		}

		// ── Step 7: Record the attempt ─────────────────────────
		// Every fetch produces an attempt record, even if it failed.
		// This is what allows reports to show "404 errors on these pages"
		// and "DNS failures for these domains."
		statusCode := toIntPtr(result.StatusCode)
		if result.StatusCode == 0 {
			statusCode = nil // no HTTP response received
		}

		attemptErrType := ""
		attemptErrMsg := ""
		if result.Status != seo.AttemptSuccess {
			attemptErrType = string(result.Status)
			attemptErrMsg = result.ErrorMessage
			o.failedAttempts++
		}

		o.recordAttempt(ctx, runID, rawURL, normURL, statusCode,
			result.ContentType, result.ContentLength, result.ResponseTimeMs, result.RedirectChainJSON(),
			attemptErrType, attemptErrMsg, o.config.RespectRobots)
		o.attempted++

		// ── Step 8: Update backoff state ───────────────────────
		// Success resets backoff; errors increase it.
		// Note: 4xx client errors (like 404) are NOT treated as
		// server problems — they don't trigger backoff.
		if result.Status.IsHTTPError() || result.Status.IsNetworkError() {
			o.backoff.RecordError(domain)
		} else {
			o.backoff.RecordSuccess(domain)
		}

		// ── Step 9: Save page (HTML success only) ──────────────
		// Only successful HTML pages become "saved pages."
		// Everything else (errors, non-HTML, truncated) is an
		// attempt only. This is the key design invariant: one
		// normalized URL = at most one saved page per run.
		if result.IsHTML() {
			pageURL := rawURL
			if result.FinalURL != "" {
				pageURL = result.FinalURL
			}
			extraction, err := o.extractor.Extract(ctx, pageURL, result.Body)
			if err != nil {
				o.logger.Printf("orchestrator: error extracting page %s: %v", normURL, err)
			}
			// The extractor provides link counts as page-local facts, but the
			// orchestrator owns crawl policy. Recompute counts from normalized
			// URLs here so saved_pages and links use the same internal/external
			// decision.
			internalLinksCount, externalLinksCount := recomputeExtractedLinkCounts(normURL, extraction.Links)

			inserted, err := o.store.SavePage(ctx, PageRecord{
				RunID:              runID,
				RawURL:             rawURL,
				NormalizedURL:      normURL,
				CanonicalURL:       extraction.CanonicalURL,
				StatusCode:         result.StatusCode,
				ContentType:        result.ContentType,
				ContentLength:      result.ContentLength,
				Title:              extraction.Title,
				MetaDescription:    extraction.MetaDescription,
				H1:                 extraction.H1,
				H1Count:            extraction.H1Count,
				H2:                 extraction.H2,
				H3:                 extraction.H3,
				WordCount:          extraction.WordCount,
				Lang:               extraction.Lang,
				Charset:            extraction.Charset,
				Viewport:           extraction.Viewport,
				RobotsMeta:         extraction.RobotsMeta,
				MetaTags:           extraction.MetaTags,
				OGTags:             extraction.OGTags,
				TwitterTags:        extraction.TwitterTags,
				JSONLD:             extraction.JSONLD,
				Analytics:          extraction.Analytics,
				Images:             extraction.Images,
				Hreflang:           extraction.Hreflang,
				ContentSignals:     extraction.ContentSignals,
				Accessibility:      extraction.Accessibility,
				InternalLinksCount: internalLinksCount,
				ExternalLinksCount: externalLinksCount,
				TextHash:           extraction.TextHash,
				MainText:           extraction.MainText,
				MainTextTruncated:  extraction.MainTextTruncated,
				Depth:              depth,
				IsInternal:         true, // TODO V1: determine from domain comparison
				ResponseTimeMs:     result.ResponseTimeMs,
			})
			o.recordLinksAndDiscover(ctx, runID, rawURL, normURL, depth, extraction.Links)
			if err != nil {
				o.logger.Printf("orchestrator: error saving page %s: %v", normURL, err)
			}
			if inserted {
				o.savedPages++
			}
		}

		// ── Step 10: Periodic metrics flush ────────────────────
		// We don't flush after every URL (too many DB writes).
		// Instead, flush every 50 URLs or every 30 seconds,
		// whichever comes first.
		if o.attempted%metricsFlushBatch == 0 || time.Since(o.lastFlush) > metricsFlushInterval {
			o.flushMetrics(ctx, runID)
			o.lastFlush = time.Now()
		}

		// ── Step 11: Inter-request delay ───────────────────────
		// Configurable delay between requests to avoid overwhelming
		// the target server. Set to 0 for maximum speed (e.g., in tests).
		if o.config.Delay > 0 && o.attempted > 0 {
			select {
			case <-ctx.Done():
				return o.stats(), ctx.Err()
			case <-time.After(time.Duration(o.config.Delay * float64(time.Second))):
			}
		}
	}
}

// ────────────────────────────────────────────────────────────────
// recordLinksAndDiscover — persist extracted links and extend frontier
// ────────────────────────────────────────────────────────────────

// recordLinksAndDiscover does the two things that only the orchestrator can do:
//
//  1. Persist extracted links through the Store boundary.
//  2. Feed crawlable discovered URLs back into the scheduler.
//
// Extraction itself does neither of these. This keeps HTML parsing side-effect
// free and keeps crawl policy (depth, filters, external URL rules) centralized
// in the scheduler.
func (o *Orchestrator) recordLinksAndDiscover(ctx context.Context, runID int64,
	rawURL, normURL string, depth int, links []seo.ExtractedLink) {
	if len(links) == 0 {
		return
	}

	sourceDomain := targetDomainFromURL(normURL)
	records := make([]LinkRecord, 0, len(links))
	for _, link := range links {
		targetNorm, targetDomain, isInternal, ok, err := classifyExtractedLink(sourceDomain, link)
		if err != nil {
			o.logger.Printf("orchestrator: skipping invalid extracted link %q from %s: %v", link.URL, normURL, err)
			continue
		}
		if !ok {
			continue
		}

		placement := link.Placement
		if placement == "" {
			placement = seo.LinkBody
		}

		records = append(records, LinkRecord{
			RunID:        runID,
			SourceURL:    normURL,
			TargetURL:    targetNorm,
			AnchorText:   link.AnchorText,
			IsInternal:   isInternal,
			TargetDomain: targetDomain,
			Placement:    placement,
		})

		if err := o.scheduler.AddDiscovered(link.URL, rawURL, depth, isInternal); err != nil {
			o.logger.Printf("orchestrator: error scheduling discovered link %q from %s: %v", link.URL, normURL, err)
		}
	}

	if len(records) == 0 {
		return
	}
	if err := o.store.SaveLinks(ctx, records); err != nil {
		o.logger.Printf("orchestrator: error saving links for %s: %v", normURL, err)
	}
}

// ────────────────────────────────────────────────────────────────
// recordAttempt — persist one fetch attempt
// ────────────────────────────────────────────────────────────────

// recordAttempt persists a single fetch attempt via the Store.
//
// robotsAllowed is only set when RespectRobots is true. When false,
// the stored value is NULL (meaning "not checked").
func (o *Orchestrator) recordAttempt(ctx context.Context, runID int64,
	rawURL, normURL string, statusCode *int,
	contentType string, contentLength int64, responseTimeMs int, redirectChainJSON string,
	errorType, errorMsg string, robotsAllowed bool) {

	var ra *bool
	if o.config.RespectRobots {
		ra = &robotsAllowed
	}

	err := o.store.SaveAttempt(ctx, AttemptRecord{
		RunID:             runID,
		RawURL:            rawURL,
		NormalizedURL:     normURL,
		AttemptNumber:     1,
		StatusCode:        statusCode,
		ContentType:       contentType,
		ContentLength:     contentLength,
		ErrorType:         errorType,
		ErrorMessage:      errorMsg,
		ResponseTimeMs:    responseTimeMs,
		RobotsAllowed:     ra,
		RedirectChainJSON: redirectChainJSON,
	})
	if err != nil {
		o.logger.Printf("orchestrator: error saving attempt %s: %v", rawURL, err)
	}
}

// ────────────────────────────────────────────────────────────────
// flushMetrics — persist current counters to storage
// ────────────────────────────────────────────────────────────────

// flushMetrics writes the orchestrator's in-memory counters to storage.
// Called periodically (every 50 URLs / 30 seconds) and at the end of the run.
//
// The scheduler's Metrics() provides discovered/scheduled counts.
// The orchestrator's own counters provide attempted/saved/failed/depth.
func (o *Orchestrator) flushMetrics(ctx context.Context, runID int64) {
	metrics := o.scheduler.Metrics()
	o.logger.Printf("orchestrator: flush metrics discovered=%d scheduled=%d attempted=%d saved=%d failed=%d depth=%d",
		metrics.Discovered, metrics.Scheduled, o.attempted, o.savedPages, o.failedAttempts, o.maxDepth)

	if err := o.store.UpdateMetrics(ctx, runID,
		metrics.Discovered, metrics.Scheduled,
		o.attempted, o.savedPages, o.failedAttempts, o.maxDepth,
		""); err != nil {
		o.logger.Printf("orchestrator: error updating metrics: %v", err)
	}
}

// ────────────────────────────────────────────────────────────────
// Stats
// ────────────────────────────────────────────────────────────────

// stats returns a snapshot of current orchestrator progress.
// Safe to call at any point during the crawl.
func (o *Orchestrator) stats() *OrchestratorStats {
	metrics := o.scheduler.Metrics()
	return &OrchestratorStats{
		Discovered:     metrics.Discovered,
		Scheduled:      metrics.Scheduled,
		Attempted:      o.attempted,
		SavedPages:     o.savedPages,
		FailedAttempts: o.failedAttempts,
		MaxDepth:       o.maxDepth,
		QueueLen:       metrics.Pending,
	}
}

// OrchestratorStats holds run-level statistics at any point during a crawl.
// These are the same counters stored in the runs table.
type OrchestratorStats struct {
	Discovered     int // total unique URLs found (before filtering)
	Scheduled      int // URLs that passed filter + dedup
	Attempted      int // URLs that produced attempt records (fetched or policy-denied)
	SavedPages     int // unique HTML pages successfully saved
	FailedAttempts int // attempts that returned errors or policy denials
	MaxDepth       int // deepest crawl depth reached
	QueueLen       int // URLs still waiting in the queue
}

// ────────────────────────────────────────────────────────────────
// Helpers
// ────────────────────────────────────────────────────────────────

// extractDomain extracts the host portion from a URL string.
//
// Examples:
//
//	"https://example.com/page"       → "example.com"
//	"http://www.example.com:8080/x"  → "www.example.com"
//	"http://example.com"             → "example.com"
//
// Handles scheme, port, and path stripping. Does NOT handle
// www-prefix removal (that's the normalizer's job).
func extractDomain(rawURL string) string {
	if idx := strings.Index(rawURL, "://"); idx != -1 {
		rest := rawURL[idx+3:]

		// Strip path
		if slashIdx := strings.Index(rest, "/"); slashIdx != -1 {
			rest = rest[:slashIdx]
		}

		// Strip port if present (only numeric ports)
		if colonIdx := strings.LastIndex(rest, ":"); colonIdx != -1 {
			portPart := rest[colonIdx+1:]
			isPort := true
			for _, c := range portPart {
				if c < '0' || c > '9' {
					isPort = false
					break
				}
			}
			if isPort {
				rest = rest[:colonIdx]
			}
		}
		return rest
	}
	return rawURL
}

func isCrawlableHTTPURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return u.Host != "" && (scheme == "http" || scheme == "https")
}

func targetDomainFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// recomputeExtractedLinkCounts counts crawlable HTTP(S) links using the same
// normalization/classification path used when saving link edges. This avoids one
// subtle class of report bugs: saved_pages counts disagreeing with rows in
// links because a fake/custom extractor supplied stale counts.
func recomputeExtractedLinkCounts(sourceURL string, links []seo.ExtractedLink) (internalCount, externalCount int) {
	sourceDomain := targetDomainFromURL(sourceURL)
	for _, link := range links {
		_, _, isInternal, ok, err := classifyExtractedLink(sourceDomain, link)
		if err != nil || !ok {
			continue
		}
		if isInternal {
			internalCount++
			continue
		}
		externalCount++
	}
	return internalCount, externalCount
}

// classifyExtractedLink is the single defense-in-depth gate for extracted
// links crossing into storage/scheduling. It rejects non-HTTP(S) links,
// normalizes the target URL, and recomputes internal/external from domains
// instead of trusting the extractor payload.
func classifyExtractedLink(sourceDomain string, link seo.ExtractedLink) (targetNorm, targetDomain string, isInternal, ok bool, err error) {
	if !isCrawlableHTTPURL(link.URL) {
		return "", "", false, false, nil
	}
	targetNorm, err = normalize.Normalize(link.URL)
	if err != nil {
		return "", "", false, false, err
	}
	targetDomain = targetDomainFromURL(targetNorm)
	isInternal = targetDomain != "" && targetDomain == sourceDomain
	return targetNorm, targetDomain, isInternal, true, nil
}

func toIntPtr(i int) *int {
	return &i
}
