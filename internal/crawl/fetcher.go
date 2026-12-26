package crawl

import (
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Tuning parameters for the HTTP fetcher.
//
// These defaults balance politeness (15s timeout, 3 retries) with
// completeness (10 MB body limit, 10 redirect hops). Adjust per-run
// via FetcherConfig or the CLI --max-urls/--depth/--delay flags.
const (
	defaultTimeout      = 15 * time.Second       // HTTP timeout per dispatch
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
// Page fetches share the same request policy as auxiliary HTTP clients.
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
// The orchestrator owns persistence and site backoff. The extractor
// discovers links. The scheduler and transport enforce robots policy.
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
	client         *http.Client
	stopAtRedirect bool
	userAgent      string
	acceptLang     string
	maxSize        int64 // max response body bytes (0 = unlimited)
	maxRedirects   int
	retries        int
}

// FetcherConfig configures the HTTP fetcher.
type FetcherConfig struct {
	Transport      http.RoundTripper
	Timeout        time.Duration // HTTP timeout per dispatch after pacing
	Retries        int           // retry count for network/5xx errors (0 = no retries)
	UserAgent      string        // User-Agent header
	AcceptLanguage string        // Accept-Language header
	MaxFileSize    int64         // max response body bytes (0 = no limit)
	MaxRedirects   int           // max redirects to follow (0 = default)
	StopAtRedirect bool          // return the first redirect unchanged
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
// Each redirect is explicitly dispatched through the same policy transport.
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

	if cfg.Transport != nil {
		client.Transport = cfg.Transport
	}
	f := &Fetcher{
		client:         client,
		userAgent:      cfg.UserAgent,
		acceptLang:     cfg.AcceptLanguage,
		maxSize:        cfg.MaxFileSize,
		maxRedirects:   cfg.MaxRedirects,
		retries:        cfg.Retries,
		stopAtRedirect: cfg.StopAtRedirect,
	}

	return f
}

// FetchResult holds the outcome of a single URL fetch.
//
// Every fetch produces a FetchResult, even if no HTTP response was
// received (e.g., DNS failure, timeout). In those cases, StatusCode
// is 0 and Status/ErrorType carry the classification.
type FetchResult struct {
	originBudget bool
	rateLimited  bool
	retryRobots  bool
	Validator    string              `json:"-"`
	Reused       *seo.PageExtraction `json:"-"`
	// Ephemeral response policy, used only when replaying the document.
	CSP          []string `json:"-"`
	DocumentType string   `json:"-"`
	Attachment   bool     `json:"-"`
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

	// Body contains HTML or its bounded prefix for size-limit diagnostics.
	// Truncated responses cannot produce a saved page.
	Body []byte `json:"-"`

	// True if the response body exceeded MaxFileSize and was truncated.
	BodyTruncated bool `json:"body_truncated,omitempty"`

	// Final URL after all redirects. Differs from RawURL if redirects
	// were followed.
	FinalURL string `json:"final_url,omitempty"`

	// RedirectChain contains the redirect sources from the final try. Hops
	// retains all exchanges, including failed and retried requests.
	RedirectChain []string          `json:"redirect_chain,omitempty"`
	Hops          []seo.ResponseHop `json:"hops,omitempty"`
}

// Fetch emits a single logical result with one ordered history across retries.
// The transport is bound to the scheduler by NewOrchestrator. A standalone
// fetch gets its own scope and budgets, with the supplied URL as seed.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) *FetchResult {
	return f.fetch(ctx, rawURL, nil)
}

func (f *Fetcher) fetch(ctx context.Context, rawURL string, prior *PriorDocument) *FetchResult {
	transport := f.client.Transport
	if _, bound := transport.(*policyTransport); !bound {
		sched := NewScheduler(seo.RuntimeConfig{}, nil)
		if err := sched.AddSeed(rawURL, 0); err != nil {
			return &FetchResult{RawURL: rawURL, Status: seo.AttemptOutOfScope, ErrorType: string(seo.AttemptOutOfScope), ErrorMessage: normalize.Redact(err.Error())}
		}
		transport = sched.PageTransport(transport)
		// Only a standalone fetch owns this cloned connection pool.
		if pool, ok := transport.(*policyTransport).base.(*http.Transport); ok {
			defer pool.CloseIdleConnections()
		}
	}
	start := time.Now()
	var history []seo.ResponseHop
	tries := f.retries + 1
	for try := 1; ; try++ {
		result := f.fetchOnce(ctx, transport, rawURL, try, history, prior)
		// Only the initial request may carry this validator. In particular,
		// a rejected 304 followed by a transient failure of the full GET
		// must never resurrect the rejected condition on the next try.
		prior = nil
		history = result.Hops
		retry := result.StatusCode == http.StatusTooManyRequests || result.Status == seo.AttemptRateLimited && result.StatusCode == 503 || result.Status == seo.AttemptServerError || (result.Status.IsNetworkError() && result.Status != seo.AttemptFileTooLarge)
		if result.rateLimited && result.ErrorMessage != "" {
			retry = false
		}
		if policy, ok := transport.(*policyTransport); ok && result.rateLimited && policy.s.config.Audit {
			// Somebody is waiting for the sample. Other pages may still open.
			tries = min(tries, 2)
		}
		if !retry || try >= tries || ctx.Err() != nil {
			result.ResponseTimeMs = int(time.Since(start).Milliseconds())
			return result
		}
		delay := defaultRetryBase * time.Duration(try)
		var err error
		if result.rateLimited {
			p := transport.(*policyTransport).s.policy
			origin, _, _, _ := robotsRequestParts(result.FinalURL)
			p.mu.Lock()
			delay = max(delay, time.Until(p.retryAt[origin]))
			p.mu.Unlock()
			err = retryCountdown(ctx, time.Now().Add(delay), try+1, tries)
		} else {
			err = waitWithNotice(ctx, delay, 0, "Retrying in")
		}
		if err != nil {
			result.setError(err)
			result.ResponseTimeMs = int(time.Since(start).Milliseconds())
			return result
		}
	}
}

func (r *FetchResult) setError(err error) {
	switch {
	case errors.Is(err, errRetryRobots):
		r.retryRobots = true
		r.Status = seo.AttemptRobotsUnavailable
	case errors.Is(err, errDeferred):
		r.rateLimited = true
		r.Status = seo.AttemptRateLimited
		if errors.Is(err, ErrRobotsUnavailable) {
			r.Status = seo.AttemptRobotsUnavailable
		}
	case errors.Is(err, ErrRequestBudget):
		r.originBudget = errors.Is(err, ErrOriginBudget)
		r.Status = seo.AttemptBudgetExceeded
	case errors.Is(err, ErrOutOfScope):
		r.Status = seo.AttemptOutOfScope
	case errors.Is(err, ErrRobotsUnavailable):
		r.Status = seo.AttemptRobotsUnavailable
	case errors.Is(err, errRobotsDenied):
		r.Status = seo.AttemptRobotsDenied
	default:
		r.Status = classifyFetchError(err)
	}
	r.ErrorType = string(r.Status)
	r.ErrorMessage = normalize.Redact(err.Error())
}

func (f *Fetcher) fetchOnce(ctx context.Context, transport http.RoundTripper, rawURL string, try int, history []seo.ResponseHop, prior *PriorDocument) *FetchResult {
	policy := *transport.(*policyTransport)
	policy.cookies = &redirectCookies{}
	policy.timeout = f.client.Timeout
	transport = &policy
	result := &FetchResult{RawURL: rawURL, Hops: history}
	seen := make(map[string]bool)
	next := rawURL
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			result.setError(err)
			return result
		}
		normalize.PreserveEncodedPath(req.URL)
		req.URL.Fragment = ""
		req.URL.RawFragment = ""
		requestURL := req.URL.String()
		key, err := normalize.Normalize(requestURL)
		if err != nil {
			result.setError(err)
			return result
		}
		seen[key+"\x00"+policy.cookies.state(req.URL)] = true
		req.Header.Set("User-Agent", f.userAgent)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", f.acceptLang)

		start := time.Now()
		hop := seo.ResponseHop{Sequence: len(result.Hops) + 1, Parent: len(result.Hops), Try: try, RequestURL: normalize.RedactURL(requestURL)}
		if prior != nil && requestURL == prior.Headers.RequestURL && len(result.RedirectChain) == 0 {
			req.Header.Set("If-None-Match", prior.Tag)
			hop.Conditional = true
		}
		policy.yieldRobots = policy.yieldRobots && len(result.Hops) == 0 && policy.s.queue.Len() > 0
		resp, err := transport.RoundTrip(req)
		if policy.s != nil {
			// Decide with the full address. The saved one hides private values.
			policy.s.rememberPrivateAccess(requestURL)
		}
		if err != nil {
			result.setError(err)
			hop.Termination = string(result.Status)
			hop.ElapsedMs = time.Since(start).Milliseconds()
			result.Hops = append(result.Hops, hop)
			return result
		}
		result.FinalURL = requestURL
		result.CSP = resp.Header.Values("Content-Security-Policy")
		result.DocumentType = resp.Header.Get("Content-Type")
		result.Attachment = IsAttachment(resp.Header)
		result.StatusCode = resp.StatusCode
		result.rateLimited = asksToWait(resp)
		if result.rateLimited && retryAfter(resp.Header.Get("Retry-After"), time.Now()) > time.Minute {
			result.ErrorMessage = fmt.Sprintf("Try again later (HTTP %d). Retry-After: %s", resp.StatusCode, resp.Header.Get("Retry-After"))
		}
		result.Validator = reusableTag(resp.Header)
		result.ContentType = cleanContentType(result.DocumentType)
		result.ContentLength = resp.ContentLength
		result.Status = classifyHTTPStatus(resp.StatusCode)
		if result.rateLimited && resp.StatusCode == 503 {
			result.Status = seo.AttemptRateLimited
		}
		hop.StatusCode = resp.StatusCode
		hop.ContentType = result.ContentType
		for _, v := range resp.Header.Values("Content-Language") {
			hop.ContentLanguage = append(hop.ContentLanguage, normalize.Redact(v))
		}
		for _, v := range resp.Header.Values("X-Robots-Tag") {
			hop.RobotsTags = append(hop.RobotsTags, normalize.Redact(v))
		}
		for _, v := range resp.Header.Values("Link") {
			hop.Links = append(hop.Links, normalize.Redact(v))
		}
		hop.Location = normalize.RedactURL(resp.Header.Get("Location"))
		follow := false
		if resp.StatusCode == http.StatusNotModified {
			resp.Body.Close()
			hop.ElapsedMs = time.Since(start).Milliseconds()
			if hop.Conditional && result.Validator == prior.Tag && (hop.ContentType == "" || hop.ContentType == prior.Headers.ContentType) && hop.Location == "" {
				applyValidatedDocument(result, &hop, prior)
			} else if hop.Conditional {
				// Inconclusive validator. One full GET goes through the same
				// transport, robots and budget. Never send a validator on a redirect.
				hop.Termination = "validation_retry"
				result.Hops = append(result.Hops, hop)
				prior = nil
				result.Validator = ""
				result.StatusCode = 0
				result.ContentType = ""
				result.ContentLength = 0
				continue
			} else {
				hop.Termination = string(seo.AttemptUnusable304)
				result.Status, result.ErrorType = seo.AttemptUnusable304, hop.Termination
			}
			result.Hops = append(result.Hops, hop)
			return result
		}
		if redirectStatus(resp.StatusCode) && strings.TrimSpace(hop.Location) == "" {
			result.Status = seo.AttemptInvalidRedirect
			result.ErrorMessage = "The redirect has no destination. Set the Location header."
		} else if redirectStatus(resp.StatusCode) {
			location, locErr := url.Parse(resp.Header.Get("Location"))
			if locErr == nil {
				normalize.PreserveEncodedPath(location)
				location = req.URL.ResolveReference(location)
			}
			var destination string
			if locErr == nil {
				location.RawQuery = normalize.EscapeQuery(location.RawQuery)
				location.Fragment = ""
				next = location.String()
				hop.ResolvedURL = normalize.RedactURL(next)
				destination, locErr = normalize.Normalize(next)
			}
			downgrade := locErr == nil && req.URL.Scheme == "https" && location.Scheme == "http"
			// The seed itself may be HTTP. After an upgrade on the way, going back is refused.
			if start, ok := ctx.Value(lookupOrigin{}).(*url.URL); ok && downgrade && start.Scheme == "http" {
				locErr = errDowngrade
			}
			switch {
			case normalize.EmailPath(location):
				hop.Termination = "not_followed"
			case errors.Is(locErr, errDowngrade):
				result.Status = seo.AttemptOutOfScope
				result.ErrorMessage = errDowngrade.Error()
			case policy.lookup && locErr == nil && (!SeedPartner(req.URL, location) || !SeedPartner(ctx.Value(lookupOrigin{}).(*url.URL), location)):
				hop.Termination = "not_followed"
				result.FinalURL = next
			case f.stopAtRedirect:
				hop.Termination = "not_followed"
			case locErr != nil:
				result.Status = seo.AttemptInvalidRedirect
			case downgrade:
				result.Status = seo.AttemptOutOfScope
				result.ErrorMessage = errDowngrade.Error()
			case seen[destination+"\x00"+policy.cookies.state(location)]:
				result.Status = seo.AttemptRedirectLoop
			case len(result.RedirectChain) >= f.maxRedirects:
				result.Status = seo.AttemptRedirectLimit
			default:
				result.RedirectChain = append(result.RedirectChain, hop.RequestURL)
				follow = true
			}
		} else if unreadableEncoding(resp.Header) && result.Status == seo.AttemptSuccess {
			result.Status = seo.AttemptDecodingError
			result.ErrorMessage = errEncoding.Error()
			result.BodyTruncated = true
		} else if (isHTMLContent(result.ContentType) || result.DocumentType == "") && result.Status == seo.AttemptSuccess {
			f.readHTML(result, resp.Body, resp.Uncompressed)
			if result.DocumentType == "" && result.Status == seo.AttemptSuccess {
				result.ContentType = cleanContentType(http.DetectContentType(result.Body))
			}
		}
		resp.Body.Close()
		hop.ElapsedMs = time.Since(start).Milliseconds()
		hop.Truncated = result.BodyTruncated
		if hop.Termination == "" {
			hop.Termination = string(result.Status)
		}
		result.Hops = append(result.Hops, hop)
		if !follow {
			if result.Status != seo.AttemptSuccess {
				result.ErrorType = string(result.Status)
			}
			return result
		}
		// A failed destination has no terminal HTTP response. Its preceding 3xx
		// remains in the history, never masquerading as a response from the target.
		result.StatusCode = 0
		result.ContentType = ""
		result.ContentLength = 0
	}
}

func redirectStatus(code int) bool {
	return code == 301 || code == 302 || code == 303 || code == 307 || code == 308
}

func (f *Fetcher) readHTML(result *FetchResult, body io.Reader, compressed bool) {
	if f.maxSize > 0 {
		body = io.LimitReader(body, f.maxSize+1)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		var corrupt flate.CorruptInputError
		if errors.As(err, &corrupt) || errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) || compressed && errors.Is(err, io.ErrUnexpectedEOF) {
			result.Status = seo.AttemptDecodingError
			result.ErrorMessage = "The compressed response is damaged. Check the server’s gzip settings."
		} else {
			result.setError(err)
		}
		result.BodyTruncated = true
		return
	}
	if f.maxSize > 0 && int64(len(data)) > f.maxSize {
		result.Status = seo.AttemptFileTooLarge
		result.ErrorMessage = fmt.Sprintf("response body exceeds max size (%d bytes)", f.maxSize)
		result.BodyTruncated = true
		result.Body = data[:f.maxSize]
		return
	}
	result.Body = data
	result.ContentLength = int64(len(data))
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
//  1. The HTTP status represents a complete document (exclude 204, 205, 206)
//  2. The Content-Type is HTML (text/html or application/xhtml+xml)
//  3. The body was NOT truncated (truncated bodies are incomplete)
func (r *FetchResult) IsHTML() bool {
	switch r.StatusCode {
	case http.StatusNoContent, http.StatusResetContent, http.StatusPartialContent:
		return false
	}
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
	return strings.EqualFold(ct, "text/html") || strings.EqualFold(ct, "application/xhtml+xml")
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
//	3xx → AttemptRedirect    (recorded before following Location)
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
