package crawl

import (
	"math"
	"math/rand"
	"sync"
	"time"
)

// Tuning parameters for adaptive per-domain backoff.
//
// These control how aggressively the crawler backs off after errors.
// The values are chosen to be polite to servers while still making
// progress: start at 1s, double on each failure, cap at 5min.
// The ±25% jitter prevents synchronized retry storms across workers.
const (
	defaultBaseBackoff  = 1 * time.Second // starting backoff before first error
	defaultMaxBackoff   = 5 * time.Minute // upper cap on backoff duration
	defaultJitterFactor = 0.25            // ±25% random jitter to prevent retry storms
)

// ────────────────────────────────────────────────────────────────
// Adaptive per-domain backoff
// ────────────────────────────────────────────────────────────────
//
// Why backoff exists:
//
// When a server returns 429 (Too Many Requests) or 5xx (Server Error),
// hammering it with retries makes the problem worse. Backoff gives the
// server time to recover by waiting longer between retries.
//
// We track backoff PER DOMAIN, not globally. A 500 on example.com
// should not slow down requests to other-site.com.
//
// # How the algorithm works
//
// Each domain tracks two things:
//   - consecutiveErrors: how many failures in a row
//   - backoffUntil:      the time until we can try again
//
// On each error, the backoff doubles (exponential):
//
//   Error 1 → wait ~1s  (base)
//   Error 2 → wait ~2s  (base × 2)
//   Error 3 → wait ~4s  (base × 4)
//   ... capped at 5 minutes
//
// A ±25% jitter is added so multiple crawlers don't synchronize
// their retry schedules (the "thundering herd" problem).
//
// On a successful request, the error count resets to zero and
// backoff is cleared immediately.
//
// # Why this lives in the orchestrator, not the fetcher
//
// The fetcher handles retries for a single URL. Backoff is about
// the relationship between the crawler and a domain across many
// URLs. The orchestrator owns the backoff tracker so it can apply
// the same policy to all URLs on the same domain, even across
// different fetcher invocations.

// backoffTracker tracks per-domain backoff state for adaptive rate limiting.
type backoffTracker struct {
	mu          sync.Mutex
	domains     map[string]*domainBackoff
	maxBackoff  time.Duration
	baseBackoff time.Duration
}

// domainBackoff holds backoff state for a single domain.
type domainBackoff struct {
	consecutiveErrors int
	backoffUntil      time.Time
	lastRequest       time.Time
}

// newBackoffTracker creates a backoff tracker with defaults (see package constants).
func newBackoffTracker() *backoffTracker {
	return &backoffTracker{
		domains:     make(map[string]*domainBackoff),
		maxBackoff:  defaultMaxBackoff,
		baseBackoff: defaultBaseBackoff,
	}
}

// WaitUntil returns how long to wait before the next request to domain.
// Returns 0 if no backoff is active or the backoff period has expired.
//
// The caller should sleep for the returned duration before making
// the next request to this domain.
func (b *backoffTracker) WaitUntil(domain string) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	db, ok := b.domains[domain]
	if !ok {
		return 0
	}

	if time.Now().After(db.backoffUntil) {
		return 0
	}
	return time.Until(db.backoffUntil)
}

// RecordSuccess clears backoff for the domain and records the request time.
// Call this after ANY successful request (2xx or 3xx) to reset the error count.
func (b *backoffTracker) RecordSuccess(domain string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	db := b.ensureDomainLocked(domain)
	db.consecutiveErrors = 0
	db.backoffUntil = time.Time{}
	db.lastRequest = time.Now()
}

// RecordError records a failure and sets/extends backoff for the domain.
//
// Each call doubles the backoff duration (exponential backoff):
//
//	Error 1: wait ~1s   (base)
//	Error 2: wait ~2s   (base × 2)
//	Error 3: wait ~4s   (base × 4)
//	...
//	Capped at defaultMaxBackoff (5 minutes).
//
// ±25% jitter is added to prevent synchronized retry storms.
func (b *backoffTracker) RecordError(domain string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	db := b.ensureDomainLocked(domain)
	db.consecutiveErrors++
	db.lastRequest = time.Now()

	// Exponential backoff: base * 2^(errors-1), capped at maxBackoff
	multiplier := math.Pow(2, float64(db.consecutiveErrors-1))
	duration := time.Duration(float64(b.baseBackoff) * multiplier)
	if duration > b.maxBackoff {
		duration = b.maxBackoff
	}

	// Apply ±25% jitter so multiple crawlers don't sync up.
	// Formula: jitter ∈ [-jitterFactor, +jitterFactor] of the computed duration.
	// Cap after jitter so the configured maxBackoff remains a hard upper bound.
	jitter := time.Duration(float64(duration) * defaultJitterFactor * (rand.Float64()*2 - 1))
	duration += jitter
	if duration > b.maxBackoff {
		duration = b.maxBackoff
	}
	if duration < 0 {
		duration = 0
	}
	db.backoffUntil = time.Now().Add(duration)
}

// LastRequest returns the time of the last request to the domain.
// Returns the zero time if no request has been made.
func (b *backoffTracker) LastRequest(domain string) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()

	db, ok := b.domains[domain]
	if !ok {
		return time.Time{}
	}
	return db.lastRequest
}

// ensureDomainLocked returns the backoff state for a domain,
// creating it if it doesn't exist. Caller must hold b.mu.
func (b *backoffTracker) ensureDomainLocked(domain string) *domainBackoff {
	db, ok := b.domains[domain]
	if !ok {
		db = &domainBackoff{}
		b.domains[domain] = db
	}
	return db
}
