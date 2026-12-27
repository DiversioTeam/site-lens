package crawl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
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
	PriorDocument(context.Context, int64, string) (*PriorDocument, error)
	SaveValidator(context.Context, int64, string, string, seo.ResponseHop) error
	PauseRun(context.Context, int64, seo.CrawlCheckpoint, seo.RunMetrics, seo.CrawlCoverage) error
	ResumeRun(context.Context, int64, seo.CrawlCheckpoint) error
	SaveRender(ctx context.Context, runID int64, observation seo.RenderObservation) error
	SaveCoverage(ctx context.Context, runID int64, coverage seo.CrawlCoverage) error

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
	FinalURL          string
	Hops              []seo.ResponseHop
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
	Passages           *seo.PassageSet
	Indexing           seo.HTMLIndexing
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
// The coordinator owns scheduling and storage. Eligible distinct origins can
// perform HTTP reads concurrently. Results are committed in admission order.
type Orchestrator struct {
	finalize  func(context.Context) error
	progress  ProgressOptions
	notBefore time.Time
	renderer  PageRenderer
	config    seo.RuntimeConfig
	scheduler *Scheduler
	fetcher   *Fetcher
	extractor PageExtractor
	backoff   *backoffTracker
	store     Store
	logger    *log.Logger

	// Running counters — incremented in the crawl loop, flushed periodically.
	// These are the orchestrator's "working memory" of the run's progress.
	attempted       int
	savedPages      int
	failedAttempts  int
	notFailed       seo.NotFailed
	maxDepth        int
	finalizing      bool
	lastLimitedHost string
	lastProgress    time.Time
	dispositions    map[string]string
}

// PageRenderer can observe a stored document without altering its extraction.
type PageRenderer interface {
	Observe(context.Context, *FetchResult, seo.PageExtraction) *seo.RenderObservation
}

// OrchestratorConfig supplies the crawl dependencies. Renderer is opt-in.
type OrchestratorConfig struct {
	// Finalize collects run-scoped policy and findings before completion.
	// It never runs at a pause or after a failed or cancelled crawl.
	Finalize  func(context.Context) error
	Progress  ProgressOptions
	Renderer  PageRenderer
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
	// Bind a private copy so separate runs cannot share budgets or redirect settings.
	f := *cfg.Fetcher
	client := *f.client
	client.Transport = cfg.Scheduler.PageTransport(client.Transport)
	backoff := newBackoffTracker()
	client.Transport.(*policyTransport).backoff = backoff
	client.Transport.(*policyTransport).yieldRobots = true
	f.client = &client
	f.stopAtRedirect = !cfg.Config.FollowRedirects
	return &Orchestrator{
		finalize:     cfg.Finalize,
		progress:     cfg.Progress,
		renderer:     cfg.Renderer,
		dispositions: make(map[string]string),
		config:       cfg.Config,
		scheduler:    cfg.Scheduler,
		fetcher:      &f,
		extractor:    cfg.Extractor,
		backoff:      backoff,
		store:        cfg.Store,
		logger:       cfg.Logger,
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
	if o.progress.Resume != nil {
		if err := o.restoreProgress(ctx, runID); err != nil {
			return nil, fmt.Errorf("resume run %d: %w", runID, err)
		}
	} else if err := o.store.TransitionRun(ctx, runID, string(seo.RunQueued), string(seo.RunRunning)); err != nil {
		return nil, fmt.Errorf("transition run %d to running: %w", runID, err)
	}

	runCtx, cancel := context.WithDeadlineCause(ctx, o.scheduler.Deadline(), ErrRequestBudget)
	defer cancel()
	stats, err := o.crawlLoop(runCtx, runID)
	if err == nil && context.Cause(ctx) == ErrInterrupt {
		err = ErrInterrupt
	}
	if errors.Is(err, errPauseRequested) || errors.Is(err, ErrInterrupt) {
		// A signal can arrive just after the last page was committed.
		if !o.progress.SetupPending && (stats.QueueLen == 0 || o.config.MaxURLs > 0 && o.attempted >= o.config.MaxURLs) {
			o.finalizing = true
		}
		o.scheduler.omitSignInLinks()
		ratePaused, status := stats.RatePaused, stats.RefusalStatus
		stats = o.stats()
		stats.RatePaused, stats.RefusalStatus = ratePaused, status
		if pauseErr := o.saveProgress(context.WithoutCancel(ctx), runID, stats); pauseErr == nil {
			stats.CompletionReason = "paused"
			return stats, nil
		} else {
			err = fmt.Errorf("checkpoint run %d: %w", runID, pauseErr)
		}
	}
	if o.finalize != nil && o.progress.RecoveryPoint != nil && !o.finalizing && o.savedPages > 0 {
		o.scheduler.omitSignInLinks()
		stats = o.stats()
	}
	// Terminal labels belong only to the finished report, never to a checkpoint.
	terminal := maps.Clone(o.dispositions)
	pending := o.scheduler.PendingURLs()
	deferred := o.scheduler.DeferredOrigins()
	held := 0
	for _, u := range pending {
		origin, _, _, _ := robotsRequestParts(u)
		policy := o.scheduler.policy
		if policy.remaining <= 0 || policy.requests[origin] >= policy.perOrigin {
			terminal[u] = "request_limit"
			stats.QueueLen--
		} else if deferred[origin] != "" {
			terminal[u] = "rate_limited"
			held++
		}
	}
	limited := false
	if o.savedPages == 0 {
		for _, v := range terminal {
			if v == "rate_limited" {
				limited = true
				break
			}
		}
	}
	reason := "exhausted"
	switch {
	case errors.Is(err, errQueueTooLong):
		reason = "stopped"
		err = errors.New("This crawl stopped and cannot continue later, because too many addresses are waiting. The pages already read are saved.")
	case errors.Is(err, errUnsafeFrontier):
		reason = "stopped"
		err = errors.New("This crawl stopped because some addresses could not be saved safely. The pages already read are saved.")
	case ctx.Err() != nil:
		reason = "stopped"
		err = ctx.Err()
	case errors.Is(err, ErrRequestBudget) || (errors.Is(context.Cause(runCtx), ErrRequestBudget) && errors.Is(err, context.DeadlineExceeded)):
		reason = "budget"
		err = nil
	case err != nil:
		reason = "failed"
	case held > 0 && held == stats.QueueLen || limited:
		reason = "rate_limited"

	}
	for u, disposition := range o.scheduler.SkippedURLs() {
		if _, ok := terminal[u]; !ok {
			terminal[u] = disposition
		}
	}
	progress := seo.SummarizeCrawl(stats.Scheduled, stats.Attempted, stats.SavedPages, reason, terminal)
	reason, stats.Notices = progress.Reason, progress.Notices
	for _, u := range pending {
		if _, ok := terminal[u]; !ok {
			terminal[u] = reason
		}
	}
	// Finalize with a live context even if the operator interrupted the crawl.
	finish := context.WithoutCancel(ctx)
	if saveErr := o.flushMetrics(finish, runID); saveErr != nil {
		reason = "failed"
		err = errors.Join(err, saveErr)
	}
	if err == nil && o.finalize != nil && o.progress.RecoveryPoint != nil && !o.finalizing && o.savedPages > 0 {
		o.finalizing = true
		if e := o.saveProgress(finish, runID, nil); e != nil && !errors.Is(e, errQueueTooLong) {
			err = e
			reason = "failed"
		}
	}
	if err == nil && o.finalize != nil {
		if finalErr := o.finalize(ctx); finalErr != nil {
			if context.Cause(ctx) == ErrInterrupt {
				o.finalizing = true
				o.scheduler.omitSignInLinks()
				stats = o.stats()
				if e := o.saveProgress(finish, runID, stats); e != nil {
					return stats, errors.Join(e, o.store.TransitionRun(finish, runID, string(seo.RunRunning), string(seo.RunFailed)))
				}
				stats.CompletionReason = "paused"
				return stats, nil
			}
			reason = "failed"
			if ctx.Err() != nil {
				reason = "stopped"
			}
			err = fmt.Errorf("finalize run %d: %w", runID, finalErr)
		}
	}
	o.dispositions = terminal
	stats.CompletionReason = reason
	if saveErr := o.store.SaveCoverage(finish, runID, seo.CrawlCoverage{CompletionReason: reason, NormalizationVersion: normalize.Version, Dispositions: terminal}); saveErr != nil {
		err = errors.Join(err, fmt.Errorf("save crawl coverage: %w", saveErr))
	}
	if err != nil {
		if reason == "stopped" {
			if e := o.store.TransitionRun(finish, runID, string(seo.RunRunning), string(seo.RunStopping)); e != nil {
				return stats, errors.Join(err, e)
			}
			if e := o.store.TransitionRun(finish, runID, string(seo.RunStopping), string(seo.RunStopped)); e != nil {
				return stats, errors.Join(err, e)
			}
			return stats, err
		}
		return stats, errors.Join(err, o.store.TransitionRun(finish, runID, string(seo.RunRunning), string(seo.RunFailed)))
	}

	if err := o.store.TransitionRun(finish, runID, string(seo.RunRunning), string(seo.RunCompleted)); err != nil {
		return stats, fmt.Errorf("transition run %d to completed: %w", runID, err)
	}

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
//  10. Writes a consistent snapshot after each attempt to storage
//  11. Sleeps for the configured inter-request delay
//
// The loop exits when:
//  - The queue drains (no more URLs, idle timeout elapsed)
//  - MaxURLs cap is reached
//  - Context is cancelled
//  - An unrecoverable error occurs

// crawlLoop admits a serial request or one bounded multi-origin batch.
func (o *Orchestrator) crawlLoop(ctx context.Context, runID int64) (*OrchestratorStats, error) {
	if o.finalizing {
		return o.stats(), nil
	}
	if err := o.flushMetrics(ctx, runID); err != nil {
		return o.stats(), err
	}
	if o.progress.SetupPending {
		if cause := context.Cause(ctx); cause != nil {
			return o.stats(), cause
		}
		if o.progress.RetrySetup == nil {
			return o.stats(), errors.New("missing sitemap setup on resume")
		}
		if err := o.progress.RetrySetup(ctx); err != nil {
			if context.Cause(ctx) == ErrInterrupt {
				return o.stats(), ErrInterrupt
			}
			return o.stats(), err
		}
		o.progress.SetupPending = false
	}
	o.lastProgress = time.Now()
	startedAt := o.attempted
	lastRecovery, lastWait := startedAt, o.scheduler.longestWait()
	for {
		phase(ctx, FormatProgress(o.attempted, o.config.MaxURLs, o.savedPages, o.scheduler.Metrics().Pending, o.failedAttempts, o.notFailed), max(0, o.config.MaxURLs-o.attempted))
		if err := context.Cause(ctx); err != nil {
			return o.stats(), err
		}
		if o.config.MaxURLs > 0 && o.attempted >= o.config.MaxURLs {
			return o.stats(), nil
		}
		if o.scheduler.queue.Len() == 0 && o.progress.ClosedFrontier {
			return o.stats(), nil
		}
		if o.scheduler.queue.Len() > 0 {
			// Only snapshot between batches. Keep large queues out of the per-page write path.
			// A site that asks for a long pause must get it, even after a crash.
			wait := o.scheduler.longestWait()
			if o.progress.RecoveryPoint != nil && (wait.After(lastWait) || lastRecovery == 0 && o.attempted > 0 || o.attempted-lastRecovery >= recoveryPages ||
				o.attempted-lastRecovery >= 10 && o.scheduler.queue.Len() < 5000) {
				lastRecovery, lastWait = o.attempted, wait
				if err := o.saveProgress(ctx, runID, nil); err != nil && !errors.Is(err, errQueueTooLong) {
					return o.stats(), err
				}
			}
			if err := o.waitForAdmission(ctx, o.attempted-startedAt); err != nil {
				return o.stats(), err
			}
		}
		if o.config.Concurrency > 1 && !o.config.CaptureValidators && o.config.RevalidateRunID == 0 {
			handled, err := o.runBatch(ctx, runID, o.attempted-startedAt)
			if err != nil {
				return o.stats(), err
			}
			if handled {
				continue
			}
		}
		item, err := o.scheduler.nextItem(ctx)
		raw, key, depth := item.RawURL, item.NormURL, item.Depth
		if context.Cause(ctx) == ErrInterrupt {
			if key != "" {
				o.scheduler.queue.putBack(item)
			}
			return o.stats(), ErrInterrupt
		}
		if errors.Is(err, ErrQueueDrained) {
			if o.config.Audit && o.savedPages > 0 && !o.scheduler.ResumeAfter().IsZero() {
				return o.stats(), errPauseRequested
			}
			return o.stats(), nil
		}
		if errors.Is(err, errDeferred) {
			o.dispositions[key] = "rate_limited"
			continue
		}
		if errors.Is(err, ErrOriginBudget) {
			o.scheduler.unschedule(key, "request_limit")
			continue
		}
		if errors.Is(err, ErrRequestBudget) {
			// No attempt was made. Keep queue membership for a checkpoint
			// during final checks, even when no requests remain.
			if key != "" {
				o.scheduler.queue.putBack(item)
			}
			return o.stats(), ErrRequestBudget
		}
		if cause := context.Cause(ctx); cause != nil {
			if cause == ErrInterrupt && key != "" {
				o.scheduler.queue.putBack(item)
				return o.stats(), cause
			}
			if key != "" {
				o.dispositions[key] = "unobserved"
			}
			return o.stats(), cause
		}
		var result *FetchResult
		if err != nil {
			if !errors.Is(err, errRobotsDenied) && !errors.Is(err, ErrRobotsUnavailable) && !errors.Is(err, ErrOutOfScope) {
				return o.stats(), err
			}
			result = &FetchResult{RawURL: raw}
			result.setError(err)
		} else {
			result, err = o.fetchCandidate(ctx, raw, key)
			if context.Cause(ctx) == ErrInterrupt {
				o.scheduler.queue.putBack(item)
				return o.stats(), ErrInterrupt
			}
			if err != nil {
				o.dispositions[key] = "unobserved"
				return o.stats(), err
			}
			if result.retryRobots {
				o.scheduler.queue.putBack(item)
				continue
			}
		}
		if err := o.commitResult(ctx, runID, key, depth, result); err != nil {
			return o.stats(), err
		}
		if o.config.Audit {
			host := ""
			if result.rateLimited {
				host = extractDomain(result.lastRequest().RequestURL)
			}
			if host != "" && host == o.lastLimitedHost && (o.config.MaxURLs == 0 || o.attempted < o.config.MaxURLs) && o.scheduler.canResume() {
				o.lastLimitedHost = ""
				stats := o.stats()
				stats.RatePaused = true
				stats.RefusalStatus = result.lastRequest().StatusCode
				return stats, errPauseRequested
			}
			o.lastLimitedHost = host
		}
		if o.config.Delay > 0 && len(result.Hops) > 0 && result.Status != seo.AttemptRobotsDenied && result.Status != seo.AttemptRobotsUnavailable && (o.config.MaxURLs == 0 || o.attempted < o.config.MaxURLs) {
			o.notBefore = time.Now().Add(time.Duration(o.config.Delay * float64(time.Second)))
		}
	}
}

// A robots refusal can stop a redirect before FinalURL changes.
func (r *FetchResult) lastRequest() seo.ResponseHop {
	if n := len(r.Hops); n > 0 {
		return r.Hops[n-1]
	}
	raw := r.FinalURL
	if raw == "" {
		raw = r.RawURL
	}
	return seo.ResponseHop{RequestURL: raw, StatusCode: r.StatusCode}
}

// commitResult runs only in frontier order, including after parallel I/O.
func (o *Orchestrator) commitResult(ctx context.Context, runID int64, key string, depth int, result *FetchResult) error {
	// The final hop can belong to a different host from the queued address.
	if n := len(result.Hops); n > 0 {
		last := result.lastRequest()
		for _, hop := range result.Hops[:n-1] {
			if hop.Try == last.Try && redirectStatus(hop.StatusCode) {
				o.backoff.RecordSuccess(extractDomain(hop.RequestURL))
			}
		}
		domain := extractDomain(last.RequestURL)
		if result.Status == seo.AttemptServerError || result.Status.IsNetworkError() || result.rateLimited {
			o.backoff.RecordError(domain)
		} else if last.StatusCode > 0 {
			o.backoff.RecordSuccess(domain)
		}
	}
	o.maxDepth = max(o.maxDepth, depth)
	var extraction seo.PageExtraction
	var err error
	if result.IsHTML() {
		if result.Reused != nil {
			extraction = *result.Reused
		} else if decoder, ok := o.extractor.(interface {
			ExtractResponse(context.Context, string, []byte, string) (seo.PageExtraction, error)
		}); ok {
			extraction, err = decoder.ExtractResponse(ctx, result.FinalURL, result.Body, result.DocumentType)
		} else {
			extraction, err = o.extractor.Extract(ctx, result.FinalURL, result.Body)
		}
		if err != nil {
			result.Status = seo.AttemptExtractionFailed
			result.ErrorMessage = normalize.Redact(err.Error())
			o.logger.Printf("Could not read HTML at %s: %s", key, result.ErrorMessage)
		}
	}
	if warning := extraction.Indexing.EncodingWarning; warning != "" {
		o.logger.Printf("%s: %s", key, warning)
	}
	o.scheduler.rememberPrivateAccess(result.FinalURL)
	if err := o.recordAttempt(ctx, runID, key, result); err != nil {
		return err
	}
	if result.Status == seo.AttemptBudgetExceeded && !result.originBudget {
		return ErrRequestBudget
	}
	if result.IsHTML() {
		if err := o.saveHTML(ctx, runID, key, depth, result, extraction); err != nil {
			return err
		}
	}
	if err := o.flushMetrics(ctx, runID); err != nil {
		return err
	}
	if ctx.Value(activityKey{}) == nil && (o.attempted == 1 || o.attempted%50 == 0 || time.Since(o.lastProgress) >= 5*time.Second) {
		m := o.scheduler.Metrics()
		if m.Pending > 0 && (o.config.MaxURLs == 0 || o.attempted < o.config.MaxURLs) {
			o.logger.Print(FormatProgress(o.attempted, o.config.MaxURLs, o.savedPages, m.Pending, o.failedAttempts, o.notFailed))
		}
		o.lastProgress = time.Now()
	}
	return nil
}

// FormatProgress counts attempts against the limit. Waiting includes
// discovered work beyond this run's limit and unfinished parallel requests.
func FormatProgress(attempted, limit, saved, waiting, failed int, not seo.NotFailed) string {
	capText := ""
	if limit > 0 {
		capText = fmt.Sprintf(" of %d", limit)
	}
	failure := ""
	if n := not.Failed(failed); n > 0 {
		failure = fmt.Sprintf(", %d failed", n)
	}
	for _, part := range []struct {
		n    int
		text string
	}{{not.Denied, "not allowed"}, {not.Elsewhere, "on another site"}, {not.Limited, "cut short by a limit"}, {not.Later, "asked us to come later"}, {not.Closed, "need a sign-in or refused us"}} {
		if part.n > 0 {
			failure += fmt.Sprintf(", %d %s", part.n, part.text)
		}
	}
	return fmt.Sprintf("%d%s read, %d saved%s, %d waiting", seo.ReadCount(attempted, failed), capText, saved, failure, waiting)
}

// Save document facts and resolve relative links at the final response URL.
// The attempt and inbound edge keep the original requested identity.
func (o *Orchestrator) saveHTML(ctx context.Context, runID int64, key string, depth int, result *FetchResult, extraction seo.PageExtraction) error {
	pageURL := result.FinalURL
	pageKey, err := normalize.Normalize(pageURL)
	if err != nil {
		return fmt.Errorf("final URL: %w", err)
	}
	internalLinksCount, externalLinksCount := recomputeExtractedLinkCounts(pageKey, extraction.Links)
	refresh := extraction.ContentSignals.RefreshURL
	if refresh != "" {
		o.scheduler.rememberPrivateAccess(refresh)
	}
	extraction.ContentSignals.RefreshURL = normalize.RedactURL(refresh)
	inserted, err := o.store.SavePage(ctx, PageRecord{
		Passages:           extraction.Passages,
		Indexing:           extraction.Indexing,
		RunID:              runID,
		RawURL:             normalize.RedactURL(pageURL),
		NormalizedURL:      pageKey,
		CanonicalURL:       normalize.RedactURL(extraction.CanonicalURL),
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
		IsInternal:         o.config.SeedURL == "" || pageOrigin(pageKey) == pageOrigin(o.config.SeedURL),
		ResponseTimeMs:     result.ResponseTimeMs,
	})

	if err != nil {
		return fmt.Errorf("save page %s: %w", pageKey, err)
	}
	if pageKey != key {
		o.scheduler.savedDestination(pageKey)
	}
	if inserted {
		o.savedPages++
		preferred := extraction.CanonicalURL
		if parser, ok := o.extractor.(interface {
			PreferredAddress(string, seo.PageExtraction, []string) string
		}); ok && len(result.Hops) > 0 {
			preferred = parser.PreferredAddress(pageURL, extraction, result.Hops[len(result.Hops)-1].Links)
		}
		// The stored form of a private value cannot be requested. An ordinary
		// link can still lead to the real address.
		if redactedToken.MatchString(preferred) || normalize.RedactURL(preferred) != preferred {
			preferred = ""
		}
		if refresh != "" {
			o.scheduler.forward(key, pageURL, refresh, depth)
		} else if dest, err := normalize.Normalize(preferred); err == nil && dest != "" && dest != pageKey {
			if err := o.scheduler.AddDiscovered(preferred, pageURL, depth, pageOrigin(preferred) == pageOrigin(pageURL)); err == nil {
				o.scheduler.queue.prefer(dest)
			}
		}
		if err := o.recordLinksAndDiscover(ctx, runID, pageURL, pageKey, depth, extraction.Links); err != nil {
			return err
		}
		if err := o.captureValidator(ctx, runID, pageKey, result, extraction); err != nil {
			return fmt.Errorf("save validator: %w", err)
		}
		// Render only after persisting the immutable source. Rendered links
		// are observations and never expand the crawler's frontier.
		if o.renderer != nil {
			if obs := o.renderer.Observe(ctx, result, extraction); obs != nil {
				if err := o.store.SaveRender(ctx, runID, *obs); err != nil {
					return fmt.Errorf("save render observation: %w", err)
				}
			}
		}
	}
	o.dispositions[pageKey] = "evaluated"
	if pageKey != key {
		o.dispositions[key] = "moved"
	}
	return nil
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
	rawURL, normURL string, depth int, links []seo.ExtractedLink) error {
	if len(links) == 0 {
		return nil
	}

	sourceOrigin := pageOrigin(normURL)
	records := make([]LinkRecord, 0, len(links))
	for _, link := range links {
		targetNorm, targetDomain, isInternal, ok, err := classifyExtractedLink(sourceOrigin, link)
		if err != nil {
			o.logger.Printf("skipping a link that is no address, %q on %s: %v", normalize.RedactURL(link.URL), normURL, normalize.Redact(err.Error()))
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

		if o.config.Audit && link.Feed {
			continue
		}
		if err := o.scheduler.AddDiscovered(link.URL, rawURL, depth, isInternal); err != nil {
			o.logger.Printf("could not queue the link %q on %s: %v", normalize.RedactURL(link.URL), normURL, normalize.Redact(err.Error()))
		}
	}

	if len(records) == 0 {
		return nil
	}
	return o.store.SaveLinks(ctx, records)
}

func (o *Orchestrator) recordAttempt(ctx context.Context, runID int64, key string, r *FetchResult) error {
	var allowed *bool
	if o.config.RespectRobots && r.Status != seo.AttemptRobotsUnavailable && r.Status != seo.AttemptOutOfScope {
		v := r.Status != seo.AttemptRobotsDenied
		allowed = &v
	}
	a := AttemptRecord{
		RunID:             runID,
		RawURL:            normalize.RedactURL(r.RawURL),
		NormalizedURL:     key,
		AttemptNumber:     1,
		FinalURL:          normalize.RedactURL(r.FinalURL),
		Hops:              r.Hops,
		ContentType:       r.ContentType,
		ContentLength:     r.ContentLength,
		ResponseTimeMs:    r.ResponseTimeMs,
		RobotsAllowed:     allowed,
		RedirectChainJSON: r.RedirectChainJSON(),
		ErrorMessage:      r.ErrorMessage,
	}
	if r.StatusCode > 0 {
		a.StatusCode = toIntPtr(r.StatusCode)
	}
	if r.Status != seo.AttemptSuccess {
		a.ErrorType = string(r.Status)
	}
	if err := o.store.SaveAttempt(ctx, a); err != nil {
		return fmt.Errorf("save attempt %s: %w", key, err)
	}
	o.attempted++
	if r.Status != seo.AttemptSuccess && r.Status != seo.AttemptRedirect {
		o.failedAttempts++
		o.notFailed.Add(r.Status, r.StatusCode, r.RawURL, r.Hops)
	}
	disposition := "failed"
	switch r.Status {
	case seo.AttemptExtractionFailed:
		disposition = string(r.Status)
	case seo.AttemptSuccess:
		disposition = "fetched"
	case seo.AttemptRedirect:
		disposition = "moved"
	case seo.AttemptOutOfScope:
		disposition = "scope"
	case seo.AttemptRobotsDenied:
		disposition = "blocked"
	case seo.AttemptRobotsUnavailable:
		disposition = "robots_unavailable"
	case seo.AttemptBudgetExceeded:
		disposition = "budget"
	case seo.AttemptUnusable304:
		disposition = "unobserved"
	}
	if r.Status != seo.AttemptBudgetExceeded && (r.StatusCode == 206 || r.BodyTruncated) {
		disposition = "incomplete_body"
	}
	if r.Status == seo.AttemptRobotsUnavailable && r.rateLimited && o.scheduler.queue.Len() > 0 {
		// A new address can retry the policy once the transport permits it.
		origin, _, _, _ := robotsRequestParts(r.lastRequest().RequestURL)
		cache := o.scheduler.robots
		cache.mu.Lock()
		if rules := cache.rules[origin]; rules != nil && rules.failure == "rate_limited" {
			delete(cache.rules, origin)
		}
		cache.mu.Unlock()
	}
	if r.rateLimited {
		disposition = "rate_limited"
	}
	o.dispositions[key] = disposition
	if o.config.Audit {
		o.scheduler.queue.segments[pathSegment(key)]++
		path, _, _ := strings.Cut(key, "?")
		o.scheduler.queue.segments["?"+path]++
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// flushMetrics — persist current counters to storage
// ────────────────────────────────────────────────────────────────

// flushMetrics writes the orchestrator's in-memory counters to storage.
// Keep all counters in one update so status never mixes snapshots.
//
// The scheduler's Metrics() provides discovered/scheduled counts.
// The orchestrator's own counters provide attempted/saved/failed/depth.
func (o *Orchestrator) flushMetrics(ctx context.Context, runID int64) error {
	metrics := o.scheduler.Metrics()
	if err := o.store.UpdateMetrics(ctx, runID,
		metrics.Discovered, metrics.Scheduled,
		o.attempted, o.savedPages, o.failedAttempts, o.maxDepth,
		""); err != nil {
		return fmt.Errorf("update crawl metrics: %w", err)
	}
	return nil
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
		FailedAttempts: o.failedAttempts, NotFailed: o.notFailed,
		MaxDepth: o.maxDepth,
		QueueLen: metrics.Pending,
	}
}

// OrchestratorStats holds run-level statistics at any point during a crawl.
// These are the same counters stored in the runs table.
type OrchestratorStats struct {
	Notices          []string
	RefusalStatus    int
	RatePaused       bool
	CompletionReason string
	Discovered       int // total unique URLs found (before filtering)
	Scheduled        int // URLs that passed filter + dedup
	Attempted        int // URLs that produced attempt records (fetched or policy-denied)
	SavedPages       int // unique HTML pages successfully saved
	NotFailed        seo.NotFailed
	FailedAttempts   int // attempts that returned errors or policy denials
	MaxDepth         int // deepest crawl depth reached
	QueueLen         int // URLs still waiting in the queue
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

func pageOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return normalize.Origin(u)
}

func targetDomainFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host, err := normalize.ASCIIHost(u.Hostname())
	if err != nil {
		return ""
	}
	return host
}

// recomputeExtractedLinkCounts counts crawlable HTTP(S) links using the same
// normalization/classification path used when saving link edges. This avoids one
// subtle class of report bugs: saved_pages counts disagreeing with rows in
// links because a fake/custom extractor supplied stale counts.
func recomputeExtractedLinkCounts(sourceURL string, links []seo.ExtractedLink) (internalCount, externalCount int) {
	sourceOrigin := pageOrigin(sourceURL)
	for _, link := range links {
		_, _, isInternal, ok, err := classifyExtractedLink(sourceOrigin, link)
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
// normalizes the target URL, and recomputes internal/external from origins
// instead of trusting the extractor payload.
func classifyExtractedLink(sourceOrigin string, link seo.ExtractedLink) (targetNorm, targetDomain string, isInternal, ok bool, err error) {
	if !isCrawlableHTTPURL(link.URL) {
		return "", "", false, false, nil
	}
	targetNorm, err = normalize.Normalize(link.URL)
	if err != nil {
		return "", "", false, false, err
	}
	targetDomain = targetDomainFromURL(targetNorm)
	isInternal = targetDomain != "" && pageOrigin(targetNorm) == sourceOrigin
	return targetNorm, targetDomain, isInternal, true, nil
}

func toIntPtr(i int) *int {
	return &i
}
