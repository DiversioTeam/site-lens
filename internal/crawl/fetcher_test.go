package crawl

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ────────────────────────────────────────────────────────────────
// Test Store — in-memory fake that implements crawl.Store
//
// The testStore lets us test the orchestrator without a real SQLite
// database. It stores attempts, pages, metrics, and transitions in
// memory (slices) with the same semantics as the real storage layer:
//   - SavePage deduplicates by normalized URL (like INSERT OR IGNORE)
//   - TransitionRun validates state transitions (like WHERE state = ?)
//   - All methods are thread-safe (mutex-protected)
// ────────────────────────────────────────────────────────────────

type testStore struct {
	checkpoint   *seo.CrawlCheckpoint
	mu           sync.Mutex
	attempts     []AttemptRecord
	pages        []PageRecord
	links        []LinkRecord
	pageInserted map[string]bool // normURL -> inserted
	metrics      []metricsRecord
	transitions  []transitionRecord
	runState     string
	coverage     seo.CrawlCoverage
}

type metricsRecord struct {
	RunID          int64
	Discovered     int
	Scheduled      int
	Attempted      int
	SavedPages     int
	FailedAttempts int
	DepthReached   int
	CheckpointJSON string
}

type transitionRecord struct {
	RunID int64
	From  string
	To    string
}

type staticExtractor struct {
	extraction seo.PageExtraction
}

func (e staticExtractor) Extract(context.Context, string, []byte) (seo.PageExtraction, error) {
	return e.extraction, nil
}

type mapExtractor struct {
	byPath map[string]seo.PageExtraction
}

func (e mapExtractor) Extract(_ context.Context, pageURL string, _ []byte) (seo.PageExtraction, error) {
	if e.byPath == nil {
		return seo.PageExtraction{}, nil
	}
	if idx := strings.Index(pageURL, "://"); idx != -1 {
		rest := pageURL[idx+3:]
		if slash := strings.Index(rest, "/"); slash != -1 {
			path := rest[slash:]
			if extraction, ok := e.byPath[path]; ok {
				return extraction, nil
			}
			return seo.PageExtraction{}, nil
		}
	}
	if extraction, ok := e.byPath["/"]; ok {
		return extraction, nil
	}
	return seo.PageExtraction{}, nil
}

func newTestStore() *testStore {
	return &testStore{
		pageInserted: make(map[string]bool),
		runState:     "queued",
	}
}

func (s *testStore) PauseRun(ctx context.Context, id int64, cp seo.CrawlCheckpoint, m seo.RunMetrics, c seo.CrawlCoverage) error {
	s.checkpoint = &cp
	s.coverage = c
	return s.TransitionRun(ctx, id, "running", "paused")
}
func (s *testStore) ResumeRun(ctx context.Context, id int64, cp seo.CrawlCheckpoint) error {
	if s.checkpoint == nil || string(cp.Payload) != string(s.checkpoint.Payload) {
		return fmt.Errorf("stale checkpoint")
	}
	s.checkpoint = nil
	return s.TransitionRun(ctx, id, "paused", "running")
}
func (s *testStore) PriorDocument(context.Context, int64, string) (*PriorDocument, error) {
	return nil, nil
}
func (s *testStore) SaveValidator(context.Context, int64, string, string, seo.ResponseHop) error {
	return nil
}
func (s *testStore) SaveRender(context.Context, int64, seo.RenderObservation) error { return nil }

func (s *testStore) SaveCoverage(_ context.Context, _ int64, c seo.CrawlCoverage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coverage = c
	return nil
}

func (s *testStore) SaveAttempt(_ context.Context, a AttemptRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts = append(s.attempts, a)
	return nil
}

func (s *testStore) SavePage(_ context.Context, p PageRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.pageInserted[p.NormalizedURL] {
		return false, nil
	}
	s.pageInserted[p.NormalizedURL] = true
	s.pages = append(s.pages, p)
	return true, nil
}

func (s *testStore) SaveLinks(_ context.Context, links []LinkRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links = append(s.links, links...)
	return nil
}

func (s *testStore) UpdateMetrics(_ context.Context, runID int64, discovered, scheduled,
	attempted, savedPages, failedAttempts, depthReached int, checkpointJSON string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metrics = append(s.metrics, metricsRecord{
		RunID: runID, Discovered: discovered, Scheduled: scheduled,
		Attempted: attempted, SavedPages: savedPages,
		FailedAttempts: failedAttempts, DepthReached: depthReached,
		CheckpointJSON: checkpointJSON,
	})
	return nil
}

func (s *testStore) TransitionRun(_ context.Context, runID int64, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	validTransitions := map[string][]string{
		"queued":   {"running"},
		"paused":   {"running"},
		"running":  {"paused", "stopping", "completed", "failed"},
		"stopping": {"stopped"},
	}

	if s.runState != from {
		return fmt.Errorf("state mismatch: current=%s, expected=%s", s.runState, from)
	}
	for _, t := range validTransitions[from] {
		if t == to {
			s.runState = to
			s.transitions = append(s.transitions, transitionRecord{RunID: runID, From: from, To: to})
			return nil
		}
	}
	return fmt.Errorf("invalid transition: %s -> %s", from, to)
}

func (s *testStore) lastMetrics() *metricsRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.metrics) == 0 {
		return nil
	}
	return &s.metrics[len(s.metrics)-1]
}

// ────────────────────────────────────────────────────────────────
// Test server — an httptest server with known endpoints.
//
// Provides: / (200 HTML), /about (200), /contact (200),
// /missing (404), /error (500), /old-page (301→/about),
// /doc.pdf (200 non-HTML), /slow (delayed 200).
//
// These endpoints exercise all the fetcher and orchestrator
// code paths: success, errors, redirects, non-HTML content,
// and timeouts.
// ────────────────────────────────────────────────────────────────

func newTestServer() *httptest.Server {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `<html><head><title>Home</title></head><body>
			<a href="/about">About</a>
			<a href="/contact">Contact</a>
			<a href="/secret">Secret</a>
		</body></html>`)
	})

	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `<html><head><title>About</title></head><body>About Us</body></html>`)
	})

	mux.HandleFunc("/contact", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `<html><head><title>Contact</title></head><body>Contact Us</body></html>`)
	})

	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "Not Found")
	})

	mux.HandleFunc("/error", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "Server Error")
	})

	mux.HandleFunc("/old-page", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/about", http.StatusMovedPermanently)
	})

	mux.HandleFunc("/doc.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "fake pdf content")
	})

	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "slow response")
	})

	return httptest.NewServer(mux)
}

// ────────────────────────────────────────────────────────────────
// Fetcher unit tests — each test isolates one aspect of Fetch():
// success, 404, redirect, non-HTML content, DNS error, timeout.
// ────────────────────────────────────────────────────────────────

func TestFetcher_SuccessfulFetch(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	result := f.Fetch(context.Background(), ts.URL+"/")

	if result.Status != seo.AttemptSuccess {
		t.Errorf("status = %s, want success", result.Status)
	}
	if result.StatusCode != 200 {
		t.Errorf("status_code = %d, want 200", result.StatusCode)
	}
	if !strings.Contains(result.ContentType, "text/html") {
		t.Errorf("content_type = %q, want text/html", result.ContentType)
	}
	if len(result.Body) == 0 {
		t.Error("body should not be empty")
	}
	if !strings.Contains(string(result.Body), "Home") {
		t.Error("body should contain 'Home'")
	}
}

func TestFetcher_NotFound(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	result := f.Fetch(context.Background(), ts.URL+"/missing")

	if result.Status != seo.AttemptClientError {
		t.Errorf("status = %s, want client_error", result.Status)
	}
	if result.StatusCode != 404 {
		t.Errorf("status_code = %d, want 404", result.StatusCode)
	}
}

func TestFetcher_Redirect(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	result := f.Fetch(context.Background(), ts.URL+"/old-page")

	if result.Status != seo.AttemptSuccess {
		t.Errorf("status = %s, want success (redirect followed)", result.Status)
	}
	if result.StatusCode != 200 {
		t.Errorf("status_code = %d, want 200 (after redirect)", result.StatusCode)
	}
	if !strings.Contains(result.FinalURL, "/about") {
		t.Errorf("final_url = %q, should end with /about", result.FinalURL)
	}
}

func TestFetcher_NonHTMLContentType(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	result := f.Fetch(context.Background(), ts.URL+"/doc.pdf")

	if result.Status != seo.AttemptSuccess {
		t.Errorf("status = %s, want success", result.Status)
	}
	if result.StatusCode != 200 {
		t.Errorf("status_code = %d, want 200", result.StatusCode)
	}
	if len(result.Body) != 0 {
		t.Error("body should be empty for non-HTML content")
	}
	if result.IsHTML() {
		t.Error("IsHTML should be false for PDF")
	}
}

func TestFetcher_DNSError(t *testing.T) {
	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	f.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	})
	result := f.Fetch(ctx, "https://example.invalid/")

	if result.Status != seo.AttemptDNSError {
		t.Errorf("status = %s (DNS error expected)", result.Status)
	}
	if result.ErrorType == "" {
		t.Error("error_type should be set for failed fetch")
	}
}

func TestFetcher_Timeout(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	f := NewFetcher(FetcherConfig{
		Timeout:   500 * time.Millisecond,
		UserAgent: "Test/1.0",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	result := f.Fetch(ctx, ts.URL+"/slow")

	if result.Status != seo.AttemptTimeout {
		t.Errorf("status = %s, want timeout", result.Status)
	}
}

// ────────────────────────────────────────────────────────────────
// Orchestrator integration tests — end-to-end tests that wire up
// a real Scheduler, Fetcher, testStore, and Orchestrator against
// a local httptest server. These verify the full pipeline:
// seed URLs → schedule → fetch → record attempts → save pages → flush metrics.
//
// testIdleTimeout speeds up queue-drain waits (500ms instead of 5s).
// newTestScheduler is a convenience constructor that sets this.
// ────────────────────────────────────────────────────────────────

// testIdleTimeout is used to speed up tests that rely on queue drain.
const testIdleTimeout = 500 * time.Millisecond

func newTestScheduler(cfg seo.RuntimeConfig) *Scheduler {
	s := NewScheduler(cfg, nil)
	s.SetIdleTimeout(testIdleTimeout)
	return s
}

func TestOrchestrator_FullCrawl(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        3,
		MaxURLs:         10,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	sched.AddSeed(ts.URL+"/", 0)
	sched.AddSeed(ts.URL+"/about", 1)
	sched.AddSeed(ts.URL+"/contact", 1)

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Extractor: staticExtractor{extraction: seo.PageExtraction{
			Title:             "Extracted title",
			MetaDescription:   "Extracted description",
			H1:                "Extracted H1",
			H1Count:           1,
			H2:                []string{"Extracted H2"},
			H3:                []string{"Extracted H3"},
			CanonicalURL:      "https://example.com/canonical",
			RobotsMeta:        "index,follow",
			Lang:              "en",
			Charset:           "utf-8",
			Viewport:          "width=device-width, initial-scale=1",
			WordCount:         42,
			TextHash:          "abc123",
			MainText:          "extracted body text",
			MainTextTruncated: true,
		}},
		Store: store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	t.Logf("stats: %+v", stats)
	t.Logf("attempts: %d, pages: %d, transitions: %d",
		len(store.attempts), len(store.pages), len(store.transitions))

	// Verify transitions
	if len(store.transitions) < 2 {
		t.Fatalf("expected >= 2 transitions, got %d", len(store.transitions))
	}
	if store.transitions[0].From != "queued" || store.transitions[0].To != "running" {
		t.Errorf("first transition = %s->%s, want queued->running",
			store.transitions[0].From, store.transitions[0].To)
	}
	last := store.transitions[len(store.transitions)-1]
	if last.From != "running" || last.To != "completed" {
		t.Errorf("last transition = %s->%s, want running->completed", last.From, last.To)
	}

	// Verify attempts
	if len(store.attempts) < 3 {
		t.Errorf("expected >= 3 attempts, got %d", len(store.attempts))
	}

	// Verify pages (unique normalized URLs)
	if len(store.pages) < 3 {
		t.Errorf("expected >= 3 pages, got %d", len(store.pages))
	}

	seen := make(map[string]bool)
	for _, p := range store.pages {
		if seen[p.NormalizedURL] {
			t.Errorf("duplicate page: %s", p.NormalizedURL)
		}
		seen[p.NormalizedURL] = true
	}
	firstPage := store.pages[0]
	if firstPage.Title != "Extracted title" ||
		firstPage.MetaDescription != "Extracted description" ||
		firstPage.H1 != "Extracted H1" ||
		firstPage.H1Count != 1 {
		t.Errorf("extracted metadata was not copied to page record: %+v", firstPage)
	}
	if len(firstPage.H2) != 1 || firstPage.H2[0] != "Extracted H2" || len(firstPage.H3) != 1 || firstPage.H3[0] != "Extracted H3" {
		t.Errorf("extracted heading arrays were not copied: h2=%#v h3=%#v", firstPage.H2, firstPage.H3)
	}
	if firstPage.CanonicalURL == "" || firstPage.TextHash == "" || !firstPage.MainTextTruncated {
		t.Errorf("extracted canonical/content signals missing: %+v", firstPage)
	}

	// Verify stats match
	if stats.Attempted != len(store.attempts) {
		t.Errorf("stats.Attempted (%d) != attempts recorded (%d)", stats.Attempted, len(store.attempts))
	}
	if stats.SavedPages != len(store.pages) {
		t.Errorf("stats.SavedPages (%d) != pages recorded (%d)", stats.SavedPages, len(store.pages))
	}

	// Verify final metrics
	lastMetrics := store.lastMetrics()
	if lastMetrics == nil {
		t.Fatal("no metrics flushed")
	}
	if lastMetrics.Attempted != stats.Attempted {
		t.Errorf("final metrics attempted=%d, want %d", lastMetrics.Attempted, stats.Attempted)
	}
}

func TestOrchestrator_DiscoveredLinksAreScheduledAndStored(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        1,
		MaxURLs:         2,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	sched.AddSeed(ts.URL+"/", 0)

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Extractor: mapExtractor{byPath: map[string]seo.PageExtraction{
			"/": {
				InternalLinksCount: 1,
				Links: []seo.ExtractedLink{{
					URL:          ts.URL + "/about",
					AnchorText:   "About",
					IsInternal:   true,
					TargetDomain: "127.0.0.1",
					Placement:    seo.LinkBody,
				}},
			},
		}},
		Store: store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if stats.Attempted != 2 {
		t.Errorf("attempted = %d, want 2 (seed + discovered /about)", stats.Attempted)
	}
	if stats.Scheduled != 2 {
		t.Errorf("scheduled = %d, want 2", stats.Scheduled)
	}
	if len(store.links) != 1 {
		t.Fatalf("stored links = %d, want 1", len(store.links))
	}
	if store.links[0].SourceURL == "" || store.links[0].TargetURL == "" || store.links[0].AnchorText != "About" {
		t.Errorf("stored link missing fields: %+v", store.links[0])
	}
	if len(store.pages) != 2 {
		t.Errorf("saved pages = %d, want 2", len(store.pages))
	}
	if store.pages[0].InternalLinksCount != 1 {
		t.Errorf("InternalLinksCount = %d, want 1", store.pages[0].InternalLinksCount)
	}
}

func TestOrchestrator_RecomputesLinkCountsAndClassification(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        1,
		MaxURLs:         1,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	sched.AddSeed(ts.URL+"/", 0)

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Extractor: staticExtractor{extraction: seo.PageExtraction{
			InternalLinksCount: 99,
			ExternalLinksCount: 99,
			Links: []seo.ExtractedLink{
				{
					URL:          ts.URL + "/about",
					AnchorText:   "About",
					IsInternal:   false,
					TargetDomain: "wrong.example",
					Placement:    seo.LinkBody,
				},
				{
					URL:          "https://external.example/path",
					AnchorText:   "External",
					IsInternal:   true,
					TargetDomain: "wrong.example",
					Placement:    seo.LinkFooter,
				},
			},
		}},
		Store: store,
	})

	_, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(store.pages) != 1 {
		t.Fatalf("saved pages = %d, want 1", len(store.pages))
	}
	if store.pages[0].InternalLinksCount != 1 || store.pages[0].ExternalLinksCount != 1 {
		t.Fatalf("link counts = internal %d external %d, want 1/1",
			store.pages[0].InternalLinksCount, store.pages[0].ExternalLinksCount)
	}
	if len(store.links) != 2 {
		t.Fatalf("stored links = %d, want 2", len(store.links))
	}
	if !store.links[0].IsInternal || store.links[0].TargetDomain == "wrong.example" {
		t.Errorf("internal link was not recomputed: %+v", store.links[0])
	}
	if store.links[1].IsInternal || store.links[1].TargetDomain != "external.example" {
		t.Errorf("external link was not recomputed: %+v", store.links[1])
	}
}

func TestOrchestrator_MaxDepthZeroDoesNotFetchDiscoveredLinks(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        0,
		MaxURLs:         10,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	sched.AddSeed(ts.URL+"/", 0)

	f := NewFetcher(FetcherConfig{
		Timeout:     5 * time.Second,
		UserAgent:   "Test/1.0",
		MaxFileSize: 10 * 1024 * 1024,
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Extractor: staticExtractor{extraction: seo.PageExtraction{
			InternalLinksCount: 1,
			Links: []seo.ExtractedLink{{
				URL:          ts.URL + "/about",
				AnchorText:   "About",
				IsInternal:   true,
				TargetDomain: "127.0.0.1",
				Placement:    seo.LinkBody,
			}},
		}},
		Store: store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if stats.Attempted != 1 {
		t.Errorf("attempted = %d, want 1 (depth-1 link should not be fetched)", stats.Attempted)
	}
	if stats.Scheduled != 1 {
		t.Errorf("scheduled = %d, want 1 (too-deep link should not be scheduled)", stats.Scheduled)
	}
	if len(store.pages) != 1 {
		t.Errorf("saved pages = %d, want 1", len(store.pages))
	}
	if len(store.links) != 1 {
		t.Errorf("stored links = %d, want 1", len(store.links))
	}
}

func TestOrchestrator_MaxURLsCap(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        0,
		MaxURLs:         2,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	for i := 0; i < 5; i++ {
		sched.AddSeed(fmt.Sprintf("%s/page%d", ts.URL, i), 0)
	}

	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Store:     store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if stats.Attempted != 2 {
		t.Errorf("attempted = %d, want 2 (MaxURLs cap)", stats.Attempted)
	}

	last := store.transitions[len(store.transitions)-1]
	if last.To != "completed" {
		t.Errorf("last transition.To = %s, want completed", last.To)
	}
}

func TestOrchestrator_GracefulShutdown(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        3,
		MaxURLs:         100,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	for i := 0; i < 20; i++ {
		sched.AddSeed(fmt.Sprintf("%s/page%d", ts.URL, i), 0)
	}

	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Store:     store,
	})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	_, err := orch.Run(ctx, 1)
	if err == nil {
		t.Fatal("expected error from context cancellation")
	}
	if err != context.Canceled {
		t.Errorf("error = %v, want context.Canceled", err)
	}

	var stoppingFound, stoppedFound bool
	for _, tr := range store.transitions {
		if tr.From == "running" && tr.To == "stopping" {
			stoppingFound = true
		}
		if tr.From == "stopping" && tr.To == "stopped" {
			stoppedFound = true
		}
	}
	if !stoppingFound {
		t.Error("expected running->stopping transition")
	}
	if !stoppedFound {
		t.Error("expected stopping->stopped transition")
	}
}

func TestOrchestrator_DuplicateURLs(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/about" {
			t.Errorf("unexpected request %s", r.URL.Path)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "About")
	}))
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        3,
		MaxURLs:         5,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	for _, path := range []string{"/about", "/about", "/about#section"} {
		if err := sched.AddSeed(ts.URL+path, 0); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Store:     store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if stats.Attempted != 1 || stats.SavedPages != 1 || hits.Load() != 1 || len(store.pages) != 1 || store.pages[0].NormalizedURL != ts.URL+"/about" {
		t.Fatalf("stats=%+v hits=%d pages=%+v", stats, hits.Load(), store.pages)
	}
}

func TestOrchestrator_With404And500(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	store := newTestStore()

	cfg := seo.RuntimeConfig{
		MaxDepth:        3,
		MaxURLs:         10,
		Delay:           0,
		FollowRedirects: true,
		CrawlExternal:   false,
		UserAgent:       "Test/1.0",
		Timeout:         5,
		Retries:         0,
		RespectRobots:   false,
		Concurrency:     1,
	}

	sched := newTestScheduler(cfg)
	sched.AddSeed(ts.URL+"/", 0)        // 200 OK
	sched.AddSeed(ts.URL+"/missing", 0) // 404
	sched.AddSeed(ts.URL+"/error", 0)   // 500
	sched.AddSeed(ts.URL+"/doc.pdf", 0) // 200 but non-HTML

	f := NewFetcher(FetcherConfig{
		Timeout:   5 * time.Second,
		UserAgent: "Test/1.0",
	})

	orch := NewOrchestrator(OrchestratorConfig{
		Config:    cfg,
		Scheduler: sched,
		Fetcher:   f,
		Store:     store,
	})

	stats, err := orch.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	t.Logf("stats: attempted=%d, saved=%d, failed=%d", stats.Attempted, stats.SavedPages, stats.FailedAttempts)

	if stats.Attempted != 4 {
		t.Errorf("attempted = %d, want 4", stats.Attempted)
	}
	if stats.SavedPages != 1 {
		t.Errorf("saved pages = %d, want 1 (only / is HTML 200)", stats.SavedPages)
	}
	if stats.FailedAttempts != 2 {
		t.Errorf("failed = %d, want 2 (404 + 500)", stats.FailedAttempts)
	}

	found404 := false
	found500 := false
	for _, a := range store.attempts {
		if a.StatusCode != nil {
			if *a.StatusCode == 404 {
				found404 = true
			}
			if *a.StatusCode == 500 {
				found500 = true
			}
		}
	}
	if !found404 {
		t.Error("no 404 attempt found")
	}
	if !found500 {
		t.Error("no 500 attempt found")
	}
}

// ────────────────────────────────────────────────────────────────
// Unit tests for the backoffTracker and utility functions.
// These don't need a server or orchestrator.
// ────────────────────────────────────────────────────────────────

func TestBackoff_ExponentialBackoff(t *testing.T) {
	b := newBackoffTracker()

	domain := "example.com"

	if wait := b.WaitUntil(domain); wait != 0 {
		t.Errorf("initial wait = %v, want 0", wait)
	}

	b.RecordError(domain)
	wait1 := b.WaitUntil(domain)
	if wait1 <= 0 {
		t.Error("expected backoff after error")
	}
	t.Logf("first backoff: %v", wait1)

	b.RecordError(domain)
	wait2 := b.WaitUntil(domain)
	if wait2 <= wait1 {
		t.Errorf("backoff should increase: %v <= %v", wait2, wait1)
	}
	t.Logf("second backoff: %v", wait2)

	b.RecordSuccess(domain)
	if wait := b.WaitUntil(domain); wait != 0 {
		t.Errorf("wait after success = %v, want 0", wait)
	}
}

func TestBackoff_MaxBackoff(t *testing.T) {
	b := newBackoffTracker()
	b.maxBackoff = 10 * time.Millisecond
	b.baseBackoff = 2 * time.Millisecond

	domain := "test.example.com"

	for i := 0; i < 10; i++ {
		b.RecordError(domain)
	}

	wait := b.WaitUntil(domain)
	if wait > b.maxBackoff+2*time.Millisecond {
		t.Errorf("backoff %v exceeds max %v", wait, b.maxBackoff)
	}
	t.Logf("backoff after 10 errors: %v (max=%v)", wait, b.maxBackoff)
}

func TestClassifyHTTPStatus(t *testing.T) {
	tests := []struct {
		code int
		want seo.AttemptStatus
	}{
		{200, seo.AttemptSuccess},
		{301, seo.AttemptRedirect},
		{404, seo.AttemptClientError},
		{500, seo.AttemptServerError},
	}

	for _, tt := range tests {
		got := classifyHTTPStatus(tt.code)
		if got != tt.want {
			t.Errorf("classifyHTTPStatus(%d) = %s, want %s", tt.code, got, tt.want)
		}
	}
}

func TestExtractDomain(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"https://example.com/page", "example.com"},
		{"http://www.example.com:8080/path", "www.example.com"},
		{"https://sub.domain.co.uk/path", "sub.domain.co.uk"},
		{"http://example.com", "example.com"},
	}

	for _, tt := range tests {
		got := extractDomain(tt.raw)
		if got != tt.want {
			t.Errorf("extractDomain(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestRateLimitRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
	defer srv.Close()
	r := NewFetcher(FetcherConfig{Retries: 1}).Fetch(t.Context(), srv.URL)
	if len(r.Hops) != 2 || r.StatusCode != 429 {
		t.Fatal(r)
	}
}

func TestPacingBeforeTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true}, nil)
		s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp := batchResponse(r, 200)
			resp.Header.Set("Cache-Control", "no-store")

			resp.Body = io.NopCloser(strings.NewReader("User-agent: *\nCrawl-delay: 60"))
			return resp, nil
		}))
		a, _ := s.robots.rulesFor(t.Context(), checkpointOrigin)
		b, _ := s.robots.rulesFor(t.Context(), checkpointOrigin)
		s.robots.reserveDelay(a, "*")
		if s.robots.reserveDelay(b, "*") != 30*time.Second {
			t.Error("refresh reset delay")
		}
		time.Sleep(30 * time.Second)
		f := NewFetcher(FetcherConfig{Timeout: time.Second})
		f.client.Transport = s.PageTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) { return batchResponse(r, 200), nil }))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		f.Fetch(ctx, checkpointOrigin)
		ctx2, cancel2 := context.WithTimeout(t.Context(), time.Second)
		defer cancel2()
		if err := s.robots.authorize(ctx2, checkpointOrigin, true); err != context.DeadlineExceeded {
			t.Fatal(err)
		}
		start := time.Now()
		r := f.Fetch(t.Context(), checkpointOrigin)
		if r.StatusCode != 200 || time.Since(start) != 27*time.Second {
			t.Fatal(r, time.Since(start))
		}
	})
}

func TestRedirectDoesNotSpendSecondAttempt(t *testing.T) {
	for _, queued := range []string{"sitemap", "page", "none"} {
		const base = checkpointOrigin
		cfg := seo.RuntimeConfig{SeedURL: base + "/", MaxDepth: 3, MaxURLs: 2, FollowRedirects: true}
		s := newTestScheduler(cfg)
		if err := s.AddSeed(base+"/", 0); err != nil {
			t.Fatal(err)
		}
		if queued == "sitemap" {
			if err := s.schedule(base+"/home", 0, false, true); err != nil {
				t.Fatal(err)
			}
		}
		if queued == "page" {
			if err := s.AddDiscovered(base+"/home", base+"/", 0, true); err != nil {
				t.Fatal(err)
			}
		}
		hits := map[string]int{}
		f := NewFetcher(FetcherConfig{})
		f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits[r.URL.Path]++
			resp := batchResponse(r, 200)
			if r.URL.Path == "/" {
				resp.StatusCode = 301
				resp.Header.Set("Location", "/home")
			}
			return resp, nil
		})
		store := newTestStore()
		o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Extractor: staticExtractor{seo.PageExtraction{Links: []seo.ExtractedLink{{URL: base + "/home", IsInternal: true}, {URL: base + "/shop", IsInternal: true}}}}})
		stats, err := o.Run(t.Context(), 1)
		if err != nil || stats.SavedPages != 2 || stats.Attempted != 2 || hits["/shop"] != 1 || hits["/home"] != 1 {
			t.Fatal(stats, hits, err)
		}
	}
}

func TestOriginBudgetContinues(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: "https://a.test/1", MaxRequestsPerOrigin: 1, MaxURLs: 2, CrawlExternal: true}
	s := newTestScheduler(cfg)
	for _, raw := range []string{cfg.SeedURL, "https://a.test/2", "https://b.test/3"} {
		if err := s.AddSeed(raw, 0); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { return batchResponse(r, 200), nil })
	store := newTestStore()
	o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store})
	stats, err := o.Run(t.Context(), 1)
	if err != nil || stats.SavedPages != 2 || stats.CompletionReason != "budget" || stats.QueueLen != 0 || store.coverage.Dispositions["https://a.test/2"] != "request_limit" {
		t.Fatal(stats, err, store.coverage)
	}
}

func TestTextSitemap(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin}, nil)
	s.discovery.Manifests = []seo.Manifest{{}}
	_, err := s.readManifest(t.Context(), 0, checkpointOrigin, strings.NewReader("\ufeff"+checkpointOrigin+"/a\r\nhttps://other.test/b\n"+checkpointOrigin+"/a"))
	if err != nil || s.Metrics().Pending != 1 || len(s.discovery.Memberships) != 3 {
		t.Fatal(err, s.discovery)
	}
	if err := streamManifest(t.Context(), strings.NewReader("https://a.test/\nrelative"), &seo.Manifest{}, func(xmlEntry) error { return nil }); err == nil {
		t.Fatal("accepted relative line")
	}
}

func TestLocationWarnings(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin}, nil)
	s.discovery.Manifests = []seo.Manifest{{}}
	_, err := s.readManifest(t.Context(), 0, checkpointOrigin+"/s.xml", strings.NewReader("<urlset><url><loc>abc</loc></url><url><loc>"+checkpointOrigin+"/"+strings.Repeat("a", 2048)+"</loc></url></urlset>"))
	if err != nil || len(s.discovery.Memberships) != 2 {
		t.Fatal(err)
	}
	for i, reason := range []string{"relative_location", "location_too_long"} {
		m := s.discovery.Memberships[i]
		if len(m.LocationErrors) != 1 || m.LocationErrors[0] != reason {
			t.Fatal(m)
		}
	}
}

func TestStandaloneClosesIdle(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<p>ok</p>") }))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	srv.Start()
	defer srv.Close()
	f := NewFetcher(FetcherConfig{})
	if r := f.Fetch(t.Context(), srv.URL); !r.IsHTML() {
		t.Fatal(r)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("standalone pool still open")
	}
}

func TestStartingConcurrency(t *testing.T) {
	cfg := seo.RuntimeConfig{Concurrency: 8, FollowRedirects: true}
	o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: newTestScheduler(cfg), Fetcher: NewFetcher(DefaultFetcherConfig()), Progress: ProgressOptions{ClosedFrontier: true}})
	got := o.StartingConcurrency()
	if !strings.Contains(got, "1 page at a time") || !strings.Contains(got, "redirects") || !strings.Contains(got, "retries") {
		t.Fatal(got)
	}
}

func TestRedirectCookieScope(t *testing.T) {
	var starts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") == "" {
			starts.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "consent", Value: "private", Path: "/"})
			http.Redirect(w, r, "/", 302)
			return
		}
		fmt.Fprint(w, "<html>Welcome</html>")
	}))
	defer srv.Close()
	f := NewFetcher(FetcherConfig{})
	for range 2 {
		r := f.Fetch(t.Context(), srv.URL+"/")
		if r.StatusCode != 200 || strings.Contains(fmt.Sprint(r.Hops), "private") {
			t.Fatal(r)
		}
	}
	if starts.Load() != 2 {
		t.Fatal("cookie carried to another page")
	}
}

func TestRedirectCookiesNeverCrossPorts(t *testing.T) {
	const start = "https://shop.test/"
	s := NewScheduler(seo.RuntimeConfig{SeedURL: start, CrawlExternal: true}, nil)
	f := NewFetcher(FetcherConfig{})
	f.client.Transport = s.PageTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "" {
			t.Fatal("cookie crossed origin")
		}
		resp := &http.Response{Request: req, StatusCode: 200, Header: http.Header{}, Body: http.NoBody}
		if req.URL.Port() == "" {
			resp.StatusCode = 302
			resp.Header.Set("Set-Cookie", "session=private")
			resp.Header.Set("Location", "https://shop.test:8443/")
		}
		return resp, nil
	}))
	if got := f.Fetch(t.Context(), start); got.StatusCode != 200 {
		t.Fatal(got)
	}
}

func TestCorruptGzipIsNotRetried(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "gzip")
		fmt.Fprint(w, "\x1f\x8b\x08\x00not_valid_gzip_stream_at_all")
	}))
	defer srv.Close()
	got := NewFetcher(FetcherConfig{Retries: 1}).Fetch(t.Context(), srv.URL)
	if got.StatusCode != 200 || got.ErrorType != "decoding_error" || len(got.Hops) != 1 || !got.BodyTruncated {
		t.Fatal(got)
	}
}
func TestRobotsRetryOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true}, nil)
		hits := 0
		s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits++
			if hits == 1 {
				resp := batchResponse(r, 429)
				resp.Header.Set("Retry-After", "2")
				return resp, nil
			}
			resp := batchResponse(r, 200)
			resp.Body = io.NopCloser(strings.NewReader("User-agent: *\nCrawl-delay: 3600"))
			return resp, nil
		}))
		start := time.Now()
		rules, _ := s.robots.rulesFor(t.Context(), checkpointOrigin)
		if hits != 2 || rules.failure != "" || time.Since(start) != 2*time.Second {
			t.Error(hits, rules, time.Since(start))
		}
	})
}

func TestUnreadableResponse(t *testing.T) {
	for _, coding := range []string{"deflate", "br", "zstd", "gzip, br"} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true}, nil)
		serve := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp := batchResponse(r, 200)
			resp.Header.Set("Content-Encoding", coding)
			return resp, nil
		})
		s.setAuxTransport(serve)
		rules, _ := s.robots.rulesFor(t.Context(), checkpointOrigin)
		if rules.failure != "invalid_encoding" {
			t.Error(coding, rules)
		}
		f := NewFetcher(FetcherConfig{})
		f.client.Transport = serve
		a := f.Fetch(t.Context(), checkpointOrigin)
		if a.Status != seo.AttemptDecodingError || a.IsHTML() || a.ErrorMessage == "" {
			t.Error(coding, a)
		}
	}
}

func TestPreferredWithinAuditBudget(t *testing.T) {
	const base = "https://site.test"
	for _, limit := range []int{1, 2, 3, 4} {
		cfg := seo.RuntimeConfig{Audit: true, SeedURL: base + "/docs/", MaxURLs: limit, MaxDepth: 3}
		s := newTestScheduler(cfg)
		if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
			t.Fatal(err)
		}
		f := NewFetcher(FetcherConfig{})
		var paths []string
		f.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			paths = append(paths, r.URL.Path)
			return batchResponse(r, 200), nil
		})
		store := newTestStore()
		d := seo.PageExtraction{CanonicalURL: base + "/docs/right"}
		for _, path := range []string{"/blog", "/docs/screen.WEBP?q=2", "/docs/topic"} {
			d.Links = append(d.Links, seo.ExtractedLink{URL: base + path, IsInternal: true})
		}
		o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Extractor: mapExtractor{byPath: map[string]seo.PageExtraction{"/docs/": d}}})
		_, err := o.Run(t.Context(), 1)
		if err != nil || len(store.links) != 3 || fmt.Sprint(paths) != fmt.Sprint([]string{"/docs/", "/docs/right", "/docs/topic", "/blog"}[:limit]) {
			t.Error(limit, paths, store.links, err)
		}
	}
}

func TestRecoverySpacingAndFinalSignIn(t *testing.T) {
	var paths []string
	for j := range 52 {
		paths = append(paths, fmt.Sprintf("https://site.test/%d", j))
	}
	o, _ := testBatch(t, paths, func(r *http.Request) (*http.Response, error) { return batchResponse(r, 200), nil })
	o.config.MaxURLs = 52
	o.scheduler.config.MaxURLs = 52
	o.extractor = mapExtractor{byPath: map[string]seo.PageExtraction{"/51": {Links: []seo.ExtractedLink{{URL: "https://site.test/login?token=private", IsInternal: true}}}}}
	var points []int
	o.progress.RecoveryPoint = func(_ int64, cp seo.CrawlCheckpoint, m seo.RunMetrics, v seo.CrawlCoverage) error {
		if strings.Contains(string(cp.Payload), "token=private") {
			t.Error("sign-in link saved")
		}
		points = append(points, m.Attempted)
		return nil
	}
	o.finalize = func(context.Context) error { return nil }
	stats, err := o.Run(t.Context(), 1)
	if err != nil || fmt.Sprint(points) != "[1 11 21 31 41 51 52]" || stats.QueueLen != 0 {
		t.Fatal(stats, err, points)
	}
}
