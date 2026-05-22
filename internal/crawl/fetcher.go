package crawl

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Tuning parameters for the HTTP fetcher.
//
// These defaults balance politeness (15s timeout, 3 retries) with
// completeness (10 MB body limit, 10 redirect hops). Adjust per-run
// via FetcherConfig or the CLI --max-urls/--depth/--delay flags.
const (
	defaultTimeout      = 15 * time.Second       // total request timeout
	defaultMaxFileSize  = 10 * 1024 * 1024       // 10 MB max response body
	defaultMaxRedirects = 10                     // max redirects to follow
	defaultRetries      = 3                      // retry count for network/5xx
	defaultRetryBase    = 500 * time.Millisecond // base delay between retries
	defaultUserAgent    = "SiteLens/1.0 (Site Lens)"
	defaultAcceptLang   = "en-US,en;q=0.9"
	defaultDialTimeout  = 10 * time.Second // TCP dial timeout
	defaultTLSHandshake = 10 * time.Second // TLS handshake timeout
	defaultIdleConnTTL  = 90 * time.Second // idle connection keep-alive
)

// ────────────────────────────────────────────────────────────────
// HTTP Fetcher — makes HTTP requests and classifies results
// ────────────────────────────────────────────────────────────────
//
// The fetcher is the only component that makes outbound HTTP calls.
// Every URL the orchestrator wants to crawl goes through Fetch().
//
// # What the fetcher does
//
//  1. Build an HTTP GET request with configurable headers
//  2. Execute the request (with retries on network/5xx errors)
//  3. Classify the outcome into one of the seo.AttemptStatus values
//  4. Read the response body (HTML only, size-limited)
//  5. Return a FetchResult with everything the orchestrator needs
//
// # What the fetcher does NOT do
//
//   - It does NOT store results (the orchestrator does that via Store)
//   - It does NOT discover links (the extraction pipeline does that)
//   - It does NOT respect robots.txt (the scheduler handles that)
//   - It does NOT track per-domain state (the backoffTracker handles that)
//
// # Error classification strategy (two-pass)
//
// Network errors in Go come wrapped in multiple layers. For example, a
// DNS failure might be:
//
//	*url.Error → *net.OpError → *net.DNSError
//
// We can't just check the top-level error type. Instead, we use a two-pass
// approach:
//
//	Pass 1 (typed): Walk the error chain (via Unwrap/Cause) and check
//	                each error against known types:
//	                  *net.DNSError          → dns_error
//	                  net.Error.Timeout()    → timeout
//	                  connection refused     → conn_refused
//	                  *tls.RecordHeaderError → ssl_error
//
//	Pass 2 (message): If no typed match, inspect the error message string
//	                  for keywords like "no such host", "timeout", "refused",
//	                  "certificate", etc.
//
// This mirrors LibreCrawl's classify_fetch_error() which does the same
// chain-walk + message-fallback pattern for urllib3/requests/Playwright errors.

// Fetcher is an HTTP client specialized for crawl workloads.
type Fetcher struct {
	client       *http.Client
	userAgent    string
	acceptLang   string
	maxSize      int64 // max response body bytes (0 = unlimited)
	maxRedirects int
	retries      int
}

// FetcherConfig configures the HTTP fetcher.
type FetcherConfig struct {
	Timeout        time.Duration // total request timeout (including redirects)
	Retries        int           // retry count for network/5xx errors (0 = no retries)
	UserAgent      string        // User-Agent header
	AcceptLanguage string        // Accept-Language header
	MaxFileSize    int64         // max response body bytes (0 = no limit)
	MaxRedirects   int           // max redirects to follow (0 = default)
}

// DefaultFetcherConfig returns sensible crawl defaults (see package constants).
func DefaultFetcherConfig() FetcherConfig {
	return FetcherConfig{
		Timeout:        defaultTimeout,
		Retries:        defaultRetries,
		UserAgent:      defaultUserAgent,
		AcceptLanguage: defaultAcceptLang,
		MaxFileSize:    defaultMaxFileSize,
		MaxRedirects:   defaultMaxRedirects,
	}
}

// NewFetcher creates a new Fetcher with the given configuration.
//
// Redirects are followed automatically by Go's http.Client. The
// CheckRedirect callback enforces the max redirect limit and
// carries forward our custom headers to redirect targets.
//
// Note: Go's http.Response does not expose the full redirect chain.
// We track FinalURL (the URL after all redirects) but the intermediate
// hops are not recorded. When the extraction pipeline needs the full
// chain, we'll add a custom RoundTripper.
func NewFetcher(cfg FetcherConfig) *Fetcher {
	if cfg.MaxRedirects <= 0 {
		cfg.MaxRedirects = defaultMaxRedirects
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}

	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   defaultDialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   defaultTLSHandshake,
		ResponseHeaderTimeout: cfg.Timeout,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       defaultIdleConnTTL,
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   cfg.Timeout,
	}

	f := &Fetcher{
		client:       client,
		userAgent:    cfg.UserAgent,
		acceptLang:   cfg.AcceptLanguage,
		maxSize:      cfg.MaxFileSize,
		maxRedirects: cfg.MaxRedirects,
		retries:      cfg.Retries,
	}

	// Configure redirect handling: enforce max redirects,
	// carry forward our headers to redirect targets.
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= cfg.MaxRedirects {
			return fmt.Errorf("stopped after %d redirects", cfg.MaxRedirects)
		}
		req.Header.Set("User-Agent", cfg.UserAgent)
		req.Header.Set("Accept-Language", cfg.AcceptLanguage)
		return nil
	}

	return f
}

// FetchResult holds the outcome of a single URL fetch.
//
// Every fetch produces a FetchResult, even if no HTTP response was
// received (e.g., DNS failure, timeout). In those cases, StatusCode
// is 0 and Status/ErrorType carry the classification.
type FetchResult struct {
	// The URL that was requested (before any redirects).
	RawURL string `json:"raw_url"`

	// NormalizedURL is NOT set by Fetch(). The orchestrator tracks
	// the normalized URL from the scheduler separately. This field
	// exists so the orchestrator can attach it if needed.
	NormalizedURL string `json:"normalized_url,omitempty"`

	// HTTP status code. 0 means no HTTP response was received
	// (the request failed at the network level).
	StatusCode int `json:"status_code"`

	// Coarse outcome classification. Always set, even for errors.
	Status seo.AttemptStatus `json:"status"`

	// Content-Type header value (parameters stripped).
	ContentType string `json:"content_type,omitempty"`

	// Content length from headers or actual body size.
	ContentLength int64 `json:"content_length"`

	// Error classification. Empty string on success.
	// Maps directly to seo.AttemptStatus values.
	ErrorType    string `json:"error_type,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`

	// Request duration in milliseconds.
	ResponseTimeMs int `json:"response_time_ms"`

	// Response body. Only populated for successful HTML fetches
	// that fit within MaxFileSize. nil for non-HTML, errors, and
	// truncated responses (the truncated prefix is stored).
	Body []byte `json:"-"`

	// True if the response body exceeded MaxFileSize and was truncated.
	BodyTruncated bool `json:"body_truncated,omitempty"`

	// Final URL after all redirects. Differs from RawURL if redirects
	// were followed.
	FinalURL string `json:"final_url,omitempty"`

	// Redirect chain: intermediate URLs visited (excluding final).
	// Currently not populated — Go's http.Response doesn't expose
	// the chain. Will be implemented via a custom RoundTripper
	// when the extraction pipeline needs it.
	RedirectChain []string `json:"redirect_chain,omitempty"`
}

// Fetch fetches a URL. Returns a FetchResult with Status/ErrorType always set.
//
// # Retry policy
//
// The fetcher retries on:
//   - Network errors (DNS, timeout, connection refused, SSL, etc.)
//   - Server errors (5xx)
//
// It does NOT retry on:
//   - Success (2xx) — no need
//   - Redirect (3xx) — already followed by the HTTP client
//   - Client errors (4xx) — retrying a 404 won't help
//
// Retries use escalating backoff: 500ms, 1s, 2s, ... per retry attempt.
// This is separate from the per-domain backoff in backoffTracker.
//
// # Content-type filtering
//
// Only text/html and application/xhtml+xml responses have their body
// read and stored. Other content types (PDFs, images, CSS, JS, etc.)
// produce a FetchResult with Status=AttemptSuccess but an empty Body.
// The orchestrator records these as attempts but does NOT create saved
// pages for them.
//
// # Size limiting
//
// Bodies larger than MaxFileSize are truncated. The first MaxFileSize
// bytes are stored, BodyTruncated is set to true, and Status becomes
// AttemptFileTooLarge. This prevents a single large file from consuming
// all available memory.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) *FetchResult {
	var lastResult *FetchResult
	maxAttempts := f.retries + 1

	for attempt := 0; attempt < maxAttempts; attempt++ {
		result := f.fetchOnce(ctx, rawURL)

		if result.Status == seo.AttemptSuccess || result.Status == seo.AttemptClientError {
			return result
		}

		if result.Status == seo.AttemptRedirect {
			return result
		}

		lastResult = result
		if attempt < maxAttempts-1 {
			backoff := defaultRetryBase * time.Duration(attempt+1)
			select {
			case <-ctx.Done():
				result.Status = seo.AttemptTimeout
				result.ErrorType = string(seo.AttemptTimeout)
				result.ErrorMessage = ctx.Err().Error()
				return result
			case <-time.After(backoff):
			}
		}
	}
	return lastResult
}

// fetchOnce performs a single HTTP request without retries.
// Extracted so the retry loop in Fetch() is clean and testable.
func (f *Fetcher) fetchOnce(ctx context.Context, rawURL string) *FetchResult {
	start := time.Now()

	result := &FetchResult{
		RawURL: rawURL,
		Status: seo.AttemptSuccess,
	}

	// Build the request. If the URL is malformed, classify and return.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		result.Status = classifyFetchError(err)
		result.ErrorType = string(result.Status)
		result.ErrorMessage = err.Error()
		result.ResponseTimeMs = int(time.Since(start).Milliseconds())
		return result
	}

	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", f.acceptLang)

	// Execute the request. Network errors are classified here.
	resp, err := f.client.Do(req)
	if err != nil {
		result.Status = classifyFetchError(err)
		result.ErrorType = string(result.Status)
		result.ErrorMessage = err.Error()
		result.ResponseTimeMs = int(time.Since(start).Milliseconds())
		return result
	}
	defer resp.Body.Close()

	// Populate response metadata
	result.StatusCode = resp.StatusCode
	result.ContentType = cleanContentType(resp.Header.Get("Content-Type"))
	result.ContentLength = resp.ContentLength
	result.FinalURL = resp.Request.URL.String()

	// Map HTTP status to AttemptStatus
	result.Status = classifyHTTPStatus(resp.StatusCode)

	// Only read the body for HTML content types.
	// Non-HTML responses are recorded as attempts but produce
	// no saved page — the orchestrator won't call SavePage for them.
	if isHTMLContent(result.ContentType) {
		var reader io.Reader = resp.Body
		if f.maxSize > 0 {
			// Read one extra byte to detect truncation.
			// If we read maxSize+1 bytes, the body was truncated.
			reader = io.LimitReader(resp.Body, f.maxSize+1)
		}

		body, readErr := io.ReadAll(reader)
		if readErr != nil {
			result.Status = classifyFetchError(readErr)
			result.ErrorType = string(result.Status)
			result.ErrorMessage = readErr.Error()
			result.ResponseTimeMs = int(time.Since(start).Milliseconds())
			return result
		}

		if f.maxSize > 0 && int64(len(body)) > f.maxSize {
			// Body was larger than maxSize. Store the truncated prefix
			// and mark the result as too-large.
			result.Status = seo.AttemptFileTooLarge
			result.ErrorType = string(seo.AttemptFileTooLarge)
			result.ErrorMessage = fmt.Sprintf("response body exceeds max size (%d bytes)", f.maxSize)
			result.BodyTruncated = true
			result.Body = body[:f.maxSize]
		} else {
			result.Body = body
			result.ContentLength = int64(len(body))
		}
	}

	result.ResponseTimeMs = int(time.Since(start).Milliseconds())
	return result
}

// RedirectChainJSON marshals the redirect chain to a JSON string for storage.
func (r *FetchResult) RedirectChainJSON() string {
	if len(r.RedirectChain) == 0 {
		return ""
	}
	data, _ := json.Marshal(r.RedirectChain)
	return string(data)
}

// IsHTML returns true if the result represents an HTML page that
// should be persisted as a saved page.
//
// Three conditions must be met:
//  1. The HTTP status was a success (2xx)
//  2. The Content-Type is HTML (text/html or application/xhtml+xml)
//  3. The body was NOT truncated (truncated bodies are incomplete)
func (r *FetchResult) IsHTML() bool {
	return r.Status == seo.AttemptSuccess && isHTMLContent(r.ContentType) && !r.BodyTruncated
}

// isHTMLContent returns true for content types that should be parsed as HTML.
//
// We accept both text/html (standard) and application/xhtml+xml (XHTML).
// Other XML variants (application/xml, text/xml) are NOT treated as HTML
// because they may be sitemaps, RSS feeds, or other structured data.
func isHTMLContent(ct string) bool {
	if ct == "" {
		return false
	}
	return strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/xhtml+xml")
}

// cleanContentType strips parameters (e.g., charset) from Content-Type.
//
//	"text/html; charset=utf-8" → "text/html"
//	"application/json"         → "application/json"
func cleanContentType(ct string) string {
	if idx := strings.Index(ct, ";"); idx != -1 {
		return strings.TrimSpace(ct[:idx])
	}
	return strings.TrimSpace(ct)
}

// classifyHTTPStatus maps an HTTP status code to AttemptStatus.
//
//	2xx → AttemptSuccess     (the page loaded)
//	3xx → AttemptRedirect    (shouldn't happen; redirects are followed)
//	4xx → AttemptClientError (broken link, permission denied, etc.)
//	5xx → AttemptServerError (server is down or overloaded)
func classifyHTTPStatus(code int) seo.AttemptStatus {
	switch {
	case code >= 200 && code < 300:
		return seo.AttemptSuccess
	case code >= 300 && code < 400:
		return seo.AttemptRedirect
	case code >= 400 && code < 500:
		return seo.AttemptClientError
	case code >= 500:
		return seo.AttemptServerError
	default:
		return seo.AttemptSuccess
	}
}

// ────────────────────────────────────────────────────────────────
// Error classification — two-pass strategy
// ────────────────────────────────────────────────────────────────
//
// Go network errors are wrapped in multiple layers. A DNS failure
// might look like:
//
//	*url.Error{Op: "Get", URL: "...", Err: *net.OpError{
//	    Op: "dial", Err: *net.DNSError{...}}}
//
// We can't just type-assert the top-level error. Instead we:
//
//	Pass 1: Walk the error chain (unwrap recursively) and type-assert
//	        each link against known error types.
//
//	Pass 2: If no typed match, inspect the error message string for
//	        keywords as a fallback.

// classifyFetchError walks an error chain to classify network-level
// failures. Mirrors LibreCrawl's classify_fetch_error() logic.
//
// Two-pass strategy (see package doc above for details):
//
//	Pass 1: walk the error chain, check known types
//	Pass 2: fall back to error message keyword inspection
func classifyFetchError(err error) seo.AttemptStatus {
	if err == nil {
		return seo.AttemptSuccess
	}

	// Pass 1: walk the error chain, check each link against known types
	errChain := walkErrorChain(err)
	for _, e := range errChain {
		if isDNSError(e) {
			return seo.AttemptDNSError
		}
		if isTimeoutError(e) {
			return seo.AttemptTimeout
		}
		if isConnRefused(e) {
			return seo.AttemptConnRefused
		}
		if isSSLError(e) {
			return seo.AttemptSSLError
		}
	}

	// Pass 2: inspect the error message for keywords
	msg := strings.ToLower(err.Error())

	dnsMarkers := []string{
		"no such host", "dns", "name resolution",
		"nodename nor servname", "name does not resolve",
		"temporary failure in name resolution",
		"nxdomain", "getaddrinfo",
	}
	for _, m := range dnsMarkers {
		if strings.Contains(msg, m) {
			return seo.AttemptDNSError
		}
	}

	timeoutMarkers := []string{"timeout", "timed out", "deadline exceeded", "context deadline"}
	for _, m := range timeoutMarkers {
		if strings.Contains(msg, m) {
			return seo.AttemptTimeout
		}
	}

	if strings.Contains(msg, "refused") || strings.Contains(msg, "reset") {
		return seo.AttemptConnRefused
	}

	if strings.Contains(msg, "ssl") || strings.Contains(msg, "tls") ||
		strings.Contains(msg, "certificate") {
		return seo.AttemptSSLError
	}

	if strings.Contains(msg, "connection") || strings.Contains(msg, "connect") ||
		strings.Contains(msg, "eof") {
		return seo.AttemptConnError
	}

	// If nothing matched, default to a generic connection error
	return seo.AttemptConnError
}

// walkErrorChain returns all errors in the chain, from outermost to
// innermost. Uses Unwrap() (Go 1.13+) and Cause() (legacy) to traverse.
// Prevents infinite loops with a seen set.
func walkErrorChain(err error) []error {
	var chain []error
	seen := make(map[error]bool)

	for err != nil && !seen[err] {
		seen[err] = true
		chain = append(chain, err)

		unwrapped := unwrapError(err)
		if unwrapped != nil {
			err = unwrapped
			continue
		}
		break
	}
	return chain
}

// unwrapError tries both Unwrap() (standard) and Cause() (legacy pkg/errors).
func unwrapError(err error) error {
	type unwrapper interface{ Unwrap() error }
	type causer interface{ Cause() error }

	if u, ok := err.(unwrapper); ok {
		return u.Unwrap()
	}
	if c, ok := err.(causer); ok {
		return c.Cause()
	}
	return nil
}

// isDNSError returns true if the error or any wrapped cause is a *net.DNSError.
// Walks the chain because DNS errors are often wrapped in *url.Error or *net.OpError.
func isDNSError(err error) bool {
	for {
		if _, ok := err.(*net.DNSError); ok {
			return true
		}
		unwrapped := unwrapError(err)
		if unwrapped == nil {
			break
		}
		err = unwrapped
	}
	return false
}

// isTimeoutError returns true if the error implements net.Error with Timeout()==true,
// or if it is context.DeadlineExceeded (which doesn't implement net.Error).
func isTimeoutError(err error) bool {
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return true
	}
	if err == context.DeadlineExceeded {
		return true
	}
	return false
}

// isConnRefused checks for "connection refused" errors.
//
// Special case: if the error is a *net.OpError wrapping a
// *tls.CertificateVerificationError, we return false because
// certificate errors are SSL errors, not connection refusals.
// The SSL classifier (isSSLError) will catch those.
func isConnRefused(err error) bool {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection refused") {
		return true
	}
	// Dive into the inner error of *net.OpError
	if oe, ok := err.(*net.OpError); ok {
		// Certificate errors are SSL, not connection-refused.
		// isSSLError handles them separately.
		if _, isCert := oe.Err.(*tls.CertificateVerificationError); isCert {
			return false
		}
		msg = strings.ToLower(oe.Err.Error())
	}
	return strings.Contains(msg, "refused")
}

// isSSLError checks for TLS/SSL errors by type assertion AND message inspection.
//
// Two detection paths:
//  1. Type assertion: *tls.RecordHeaderError (the only concrete TLS error type Go exposes)
//  2. Message keywords: "tls:", "ssl:", "x509:", "certificate", "handshake"
//
// The chain is walked (via unwrapError) so wrapped TLS errors are detected.
// Note: we check *tls.RecordHeaderError, not tls.RecordHeaderError, because
// the Error() method is defined on the pointer receiver, so only *RecordHeaderError
// satisfies the error interface.
func isSSLError(err error) bool {
	for {
		if _, ok := err.(*tls.RecordHeaderError); ok {
			return true
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "tls:") || strings.Contains(msg, "ssl:") ||
			strings.Contains(msg, "x509:") || strings.Contains(msg, "certificate") ||
			strings.Contains(msg, "handshake") {
			return true
		}
		unwrapped := unwrapError(err)
		if unwrapped == nil {
			break
		}
		err = unwrapped
	}
	return false
}
