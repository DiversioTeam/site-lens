package crawl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html/charset"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ────────────────────────────────────────────────────────────────
// Robots.txt in one picture
// ────────────────────────────────────────────────────────────────
//
// robots.txt is a politeness contract between crawlers and a website.
// It is not an authentication system. Its job is simple:
//
//	"Before fetching /some/page, ask the site's /robots.txt whether this
//	 crawler is allowed there, and whether it should slow down."
//
// The scheduler calls this file before the HTTP fetcher runs:
//
//	Scheduler.Next()
//	  │
//	  ├─ URL: https://example.com/private/page
//	  │
//	  ├─ robotsCache.authorize(ctx, url, false)
//	  │    ├─ cache key: https://example.com        (scheme + host + port)
//	  │    ├─ cache miss: GET https://example.com/robots.txt
//	  │    ├─ parse matching User-agent group
//	  │    └─ apply longest Allow/Disallow rule
//	  │
//	  ├─ if denied: return errRobotsDenied
//	  │             orchestrator records url_attempts.error_type=robots_denied
//	  │
//	  └─ if allowed: reserve Crawl-delay immediately before each HTTP request
//
// First-principles rules used here:
//   - Cache per origin. A robots file belongs to exactly one scheme+host+port.
//   - A missing file allows crawling. An unreachable file defers requests.
//   - Combine matching product groups, falling back to the wildcard.
//   - Prefer the longest matching path rule. "Allow: /admin/help" beats
//     "Disallow: /admin" for /admin/help.
//   - If Allow and Disallow tie at the same length, Allow wins.
//   - Only allowed URLs reserve crawl-delay slots; denied URLs are never fetched.
//
// See docs/crawler-robots.md for examples, test commands, and maintenance notes.

// Tuning parameters for robots.txt handling.
const (
	defaultRobotsTTL          = 24 * time.Hour
	defaultRobotsFetchTimeout = 10 * time.Second
	defaultRobotsMaxSize      = 512 * 1024 // Exceeds the 500 KiB RFC 9309 minimum.
)

// robotsCache is the in-memory robots.txt brain for one crawl scheduler.
//
// It intentionally has no storage dependency. The crawl package decides what
// may be fetched; the orchestrator decides how to persist the result.
//
// The mutex protects three things that change over time:
//   - rules: downloaded and parsed robots.txt files
//   - policy refreshes (paceMu guards dispatch times separately)
//   - test overrides such as client/now when tests configure them before use
//
// Cache key choice matters. We use the full origin, not just the domain:
//
//	http://example.com      != https://example.com
//	https://example.com     != https://example.com:8443
//
// That mirrors how browsers and servers scope /robots.txt.
type robotsCache struct {
	policy    *requestPolicy
	mu        sync.Mutex
	paceMu    sync.Mutex
	last      map[string]time.Time
	rules     map[string]*robotsRules
	ttl       time.Duration
	client    *http.Client
	userAgent string
	now       func() time.Time
}

// robotsRules holds one parsed robots.txt response.
//
// An unavailable response is retained briefly so a queue of thousands of
// pending URLs cannot hammer an unreachable origin.
type robotsRules struct {
	sitemaps  []string
	hasHTML   bool
	status    int
	failure   string
	detail    string // The kind of network error behind "unreachable".
	cause     error
	maxAge    time.Duration
	fetchedAt time.Time
	allowAll  bool
	groups    []robotsGroup
	origin    string
}

// robotsGroup is one robots.txt record:
//
//	User-agent: SiteLens
//	Disallow: /private
//	Allow: /private/help
//	Crawl-delay: 1.5
//
// Multiple User-agent lines before rules share the same rules.
type robotsGroup struct {
	agents        []string
	rules         []robotsRule
	crawlDelay    time.Duration
	hasCrawlDelay bool
}

// robotsRule is one Allow or Disallow path rule.
//
// Plain rules use prefix matching. Rules containing '*' or ending with '$' are
// compiled to a tiny regular expression that mirrors Google's robots syntax.
// specificity is the number of non-wildcard characters and implements the
// "longest matching rule wins" rule.
type robotsRule struct {
	pattern     string
	allow       bool
	regex       *regexp.Regexp
	specificity int
}

// selectedRobotsRules is the merged view for the best user-agent match.
//
// If a robots file has two equally specific groups for the same crawler, Google
// merges them. This struct is that temporary merged result.
type selectedRobotsRules struct {
	rules         []robotsRule
	crawlDelay    time.Duration
	hasCrawlDelay bool
	named         bool // a group names this agent, not only the wildcard
}

// newRobotsCache creates a cache for one scheduler.
//
// The optional user agent is used by WaitUntil, which does not receive a
// user-agent argument from Scheduler.Next. IsAllowed still accepts an explicit
// user agent so tests and future callers can ask "what would this bot do?".
func newRobotsCache(userAgents ...string) *robotsCache {
	ua := defaultUserAgent
	if len(userAgents) > 0 && strings.TrimSpace(userAgents[0]) != "" {
		ua = strings.TrimSpace(userAgents[0])
	}

	return &robotsCache{
		last:      make(map[string]time.Time),
		rules:     make(map[string]*robotsRules),
		ttl:       defaultRobotsTTL,
		client:    &http.Client{Timeout: defaultRobotsFetchTimeout},
		userAgent: ua,
		now:       time.Now,
	}
}

// IsAllowed is the boolean form of authorize. Unknown policy prevents fetching.
func (c *robotsCache) IsAllowed(rawURL, userAgent string) bool {
	if strings.TrimSpace(userAgent) == "" {
		userAgent = c.defaultUserAgent()
	}
	rules, target := c.rulesFor(context.Background(), rawURL)
	return rules.isAllowed(target, userAgent)
}

// deniedNow looks only at rules that were read already. It never waits: while
// another goroutine reads a robots.txt, nothing is known.
func (c *robotsCache) deniedNow(rawURL string) (denied, known bool) {
	origin, _, target, ok := robotsRequestParts(rawURL)
	if !ok || !c.mu.TryLock() {
		return false, false
	}
	defer c.mu.Unlock()
	rules := c.rules[origin]
	if rules == nil || rules.failure != "" {
		return false, false
	}
	return !rules.isAllowed(target, c.userAgent), true
}

// authorize allows the scheduler to record an explicit denial or an unavailable
// policy. The HTTP transport additionally paces redirects and retries.
func (c *robotsCache) authorize(ctx context.Context, rawURL string, pace bool) error {
	rules, target := c.rulesFor(ctx, rawURL)
	if err := c.checkRules(ctx, rules, target); err != nil {
		return err
	}
	if pace {
		delay := rules.crawlDelayFor(c.userAgent)
		for ctx.Err() == nil {
			wait := c.pace(rules.origin, delay, false)
			if wait == 0 {
				return nil
			}
			if err := waitWithNotice(ctx, wait, delay, "Waiting"); err != nil {
				return err
			}
		}
		return context.Cause(ctx)
	}
	return nil
}

func (c *robotsCache) checkRules(ctx context.Context, rules *robotsRules, target string) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if rules.failure != "" {
		if rules.cause != nil {
			return rules.cause
		}
		return rules.unavailable()
	}
	if !rules.isAllowed(target, c.userAgent) {
		return errRobotsDenied
	}
	return nil
}

func (c *robotsCache) WaitUntil(rawURL string) time.Duration {
	rules, _ := c.rulesFor(context.Background(), rawURL)
	return c.reserveDelay(rules, c.defaultUserAgent())
}

func (c *robotsCache) reserveDelay(rules *robotsRules, userAgent string) time.Duration {
	return c.pace(rules.origin, rules.crawlDelayFor(userAgent), true)
}

// Only explicit reservations may claim a future slot. A live request
// checks again after sleeping so cancellation never delays the next one.
func (c *robotsCache) pace(origin string, delay time.Duration, reserve bool) time.Duration {
	if delay <= 0 {
		return 0
	}

	c.paceMu.Lock()
	defer c.paceMu.Unlock()
	now := c.currentTime()
	wait := max(0, c.last[origin].Add(delay).Sub(now))
	if wait == 0 || reserve {
		c.last[origin] = now.Add(wait)
	}
	return wait
}

// rulesFor turns a page URL into the three pieces needed for a robots check:
//
//	page URL:    https://example.com:8443/a/b?x=1
//	origin:      https://example.com:8443
//	robots URL:  https://example.com:8443/robots.txt
//	target:      /a/b?x=1
//
// The target is what Allow/Disallow patterns match against.
func (c *robotsCache) rulesFor(ctx context.Context, rawURL string) (*robotsRules, string) {
	return c.rulesForRequest(ctx, rawURL, false)
}

func (c *robotsCache) rulesForRequest(ctx context.Context, rawURL string, yield bool) (*robotsRules, string) {
	origin, robotsURL, target, ok := robotsRequestParts(rawURL)
	if !ok {
		return &robotsRules{failure: "invalid_origin", cause: ErrOutOfScope}, ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.currentTime()
	previous := c.rules[origin]
	retrying := previous != nil && previous.failure == "retry_pending"
	if rules := previous; rules != nil && !retrying && !robotsRulesExpired(now, rules.fetchedAt, min(c.ttl, rules.maxAge)) {
		return rules, target
	}
	rules := c.fetchRulesLocked(ctx, robotsURL, now)
	// The shared transport waits for Retry-After before the second request.
	retryRate := rules.failure == "rate_limited" && rules.maxAge <= time.Minute
	if retryRate && !retrying && yield {
		// No page was sent. Make the scheduler try a different site first.
		rules.failure, rules.cause = "retry_pending", errRetryRobots
		rules.maxAge = defaultRobotsTTL
	} else if !retrying && (rules.failure == "partial_response" || retryRate) && ctx.Err() == nil {
		if retryRate && c.policy != nil {
			c.policy.mu.Lock()
			until := c.policy.retryAt[origin]
			c.policy.mu.Unlock()
			if err := retryCountdown(ctx, until, 2, 2); err != nil {
				return rules, target
			}
		}
		rules = c.fetchRulesLocked(ctx, robotsURL, c.currentTime())
	}
	if rules.failure == "rate_limited" {
		rules.cause = errors.Join(ErrRobotsUnavailable, errDeferred)
		// The transport owns retry timing and records only real header values.
	}
	if ctx.Err() == nil {
		if rules.selectRules(c.userAgent).crawlDelay > 30*time.Second {
			log.Printf("%s asks for a Crawl-delay longer than 30 seconds. Using 30 seconds.", origin)
		}
		rules.origin = origin
		c.rules[origin] = rules
	}
	return rules, target
}

func (c *robotsCache) fetchRulesLocked(ctx context.Context, robotsURL string, now time.Time) *robotsRules {
	defer readingRobots(ctx)()
	result := &robotsRules{fetchedAt: now, maxAge: time.Minute, failure: "unreachable"}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, robotsURL, nil)
	if err != nil {
		return result
	}
	req.Header.Set("User-Agent", c.defaultUserAgent())
	req.Header.Set("Accept", "text/plain,*/*;q=0.8")
	resp, err := c.client.Do(req)
	if err != nil {
		result.recordFailure(err)
		return result
	}
	defer resp.Body.Close()
	result.status = resp.StatusCode
	switch {
	case resp.StatusCode == http.StatusPartialContent || resp.StatusCode == 200 && resp.Header.Get("Content-Range") != "":
		result.failure = "partial_response"
		return result
	case asksToWait(resp):
		result.failure = "rate_limited"
		result.maxAge = retryAfter(resp.Header.Get("Retry-After"), now)
		return result
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		// RFC 9309, 2.3.1.3: "unavailable" means that there are no rules.
		// File hosts answer 403 for a file that does not exist.
		result.allowAll = true
		result.failure = ""
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return result
	default:
		body, err := io.ReadAll(io.LimitReader(resp.Body, defaultRobotsMaxSize+1))
		if err != nil {
			result.recordFailure(err)
			return result
		}
		if len(body) > defaultRobotsMaxSize {
			// RFC 9309, 2.5 allows to stop here. The last line may be half of one.
			body = body[:defaultRobotsMaxSize]
			end := bytes.LastIndexAny(body, "\r\n") + 1
			if comment := bytes.IndexByte(body[end:], '#'); comment >= 0 {
				end += comment
			}
			body = body[:end]
		}
		if bytes.IndexByte(body, 0) >= 0 {
			result.failure = "invalid_encoding" // UTF-16, or no text at all.
			return result
		}
		// Keep raw path bytes for comparison with percent escapes.
		_, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		label := params["charset"]
		if label == "" || strings.EqualFold(label, "utf-8") {
			label = "windows-1252"
		}
		result = parseRobotsEncoding(body, now, label)
		if result.hasHTML && cleanContentType(resp.Header.Get("Content-Type")) == "text/html" {
			result = &robotsRules{fetchedAt: now, hasHTML: true, allowAll: true}
		}
		result.status = resp.StatusCode
	}
	result.maxAge = robotsMaxAge(resp.Header.Get("Cache-Control"))
	return result
}

// unavailable names the answer, or the network error when there was none.
func (r *robotsRules) unavailable() error {
	if r.status == 0 && r.detail != "" {
		return fmt.Errorf("%w: %s (%s)", ErrRobotsUnavailable, r.failure, r.detail)
	}
	return fmt.Errorf("%w: %s (HTTP %d)", ErrRobotsUnavailable, r.failure, r.status)
}

func (r *robotsRules) recordFailure(err error) {
	r.detail = string(classifyFetchError(err))
	switch {
	case errors.Is(err, errEncoding):
		r.failure = "invalid_encoding"
	case errors.Is(err, ErrOriginBudget):
		r.failure = "origin_budget"
		r.cause = ErrOriginBudget
	case errors.Is(err, ErrRequestBudget):
		r.failure = "budget"
		r.cause = ErrRequestBudget
	case errors.Is(err, ErrOutOfScope):
		r.failure = "scope"
		r.cause = fmt.Errorf("robots.txt: %w", err)
	case errors.Is(err, context.DeadlineExceeded):
		r.failure = "timeout"
	case strings.Contains(err.Error(), "stopped after 10 redirects"): // http.Client has no error value for it.
		r.detail = string(seo.AttemptRedirectLimit)
	}
}

func robotsMaxAge(header string) time.Duration {
	maxAge := defaultRobotsTTL
	for _, item := range strings.Split(header, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(strings.ToLower(item)), "=")
		switch key {
		case "no-cache", "no-store":
			return 0
		case "max-age":
			if n, err := strconv.ParseUint(strings.Trim(value, `" `), 10, 32); err == nil {
				maxAge = min(maxAge, time.Duration(n)*time.Second)
			}
		}
	}
	return maxAge
}

func (c *robotsCache) defaultUserAgent() string {
	ua := strings.TrimSpace(c.userAgent)
	if ua == "" {
		return defaultUserAgent
	}
	return ua
}

func (c *robotsCache) currentTime() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

func robotsRulesExpired(now, fetchedAt time.Time, ttl time.Duration) bool {
	if fetchedAt.IsZero() || ttl <= 0 {
		return true
	}
	return !now.Before(fetchedAt.Add(ttl))
}

// robotsRequestParts keeps the original escaped path and query for matching.
func robotsRequestParts(rawURL string) (origin, robotsURL, target string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", "", false
	}
	normalize.PreserveEncodedPath(u)
	origin, err = requestOrigin(u)
	if err != nil {
		return "", "", "", false
	}
	robotsURL = origin + "/robots.txt"
	target = u.EscapedPath()
	if target == "" {
		target = "/"
	}
	if u.RawQuery != "" || u.ForceQuery {
		target += "?" + u.RawQuery
	}

	return origin, robotsURL, target, true
}

// A user-agent line starts another group only after a rule. Unknown records
// (including Sitemap) cannot change grouping under RFC 9309 section 2.2.4.
func parseRobotsTxt(body []byte, fetchedAt time.Time) *robotsRules {
	return parseRobotsEncoding(body, fetchedAt, "windows-1252")
}
func parseRobotsEncoding(body []byte, fetchedAt time.Time, label string) *robotsRules {
	rules := &robotsRules{fetchedAt: fetchedAt, hasHTML: htmlDocumentLine.Match(body)}
	var current robotsGroup
	var hasGroup bool
	var seenDirective bool

	flush := func() {
		if hasGroup && len(current.agents) > 0 {
			rules.groups = append(rules.groups, current)
		}
		current = robotsGroup{}
		hasGroup = false
		seenDirective = false
	}

	for _, rawLine := range strings.FieldsFunc(string(body), func(r rune) bool { return r == '\r' || r == '\n' }) {
		line := stripRobotsComment(rawLine)
		if line == "" {
			// Blank lines are not semantic separators in Google's parser;
			// skip them and let the next User-agent directive end the group.
			continue
		}

		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}

		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)

		switch key {
		case "sitemap":
			if value != "" {
				rules.sitemaps = append(rules.sitemaps, value)
			}
		case "user-agent":
			if value == "" {
				continue
			}
			if hasGroup && seenDirective {
				flush()
			}
			current.agents = append(current.agents, normalizeRobotsAgent(value))
			hasGroup = true
		case "allow":
			if !hasGroup || len(current.agents) == 0 {
				continue
			}
			seenDirective = true
			if strings.HasPrefix(value, "/") {
				current.rules = append(current.rules, newRobotsRule(value, true))
			}
		case "disallow":
			if !hasGroup || len(current.agents) == 0 {
				continue
			}
			seenDirective = true
			// Empty Disallow means "allow all" for this group.
			if strings.HasPrefix(value, "/") {
				current.rules = append(current.rules, newRobotsRule(value, false))
				// Preserve byte escapes and also deny the spelling produced by HTML decoding.
				if !utf8.ValidString(value) {
					enc, name := charset.Lookup(label)
					if enc == nil || name == "replacement" || strings.HasPrefix(name, "utf-16") {
						return &robotsRules{failure: "invalid_encoding", fetchedAt: fetchedAt}
					}
					decoded, err := enc.NewDecoder().String(value)
					if err != nil {
						return &robotsRules{failure: "invalid_encoding", fetchedAt: fetchedAt}
					}
					current.rules = append(current.rules, newRobotsRule(decoded, false))
				}
			}
		case "crawl-delay":
			if !hasGroup || len(current.agents) == 0 {
				continue
			}
			if delay, ok := parseCrawlDelay(value); ok {
				current.crawlDelay = delay
				current.hasCrawlDelay = true
			}
		}
	}
	flush()

	return rules
}

func stripRobotsComment(line string) string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
	if idx := strings.Index(line, "#"); idx >= 0 {
		line = line[:idx]
	}
	return strings.TrimSpace(line)
}

func normalizeRobotsAgent(agent string) string {
	return strings.ToLower(strings.TrimSpace(agent))
}

// parseCrawlDelay accepts integer or decimal seconds.
//
// Examples:
//
//	Crawl-delay: 1    -> 1s
//	Crawl-delay: 0.5  -> 500ms
//
// Keep long values for reporting. Apply the cap when selecting a delay.
func parseCrawlDelay(value string) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0, false
	}

	const maxDuration = time.Duration(1<<63 - 1)
	if seconds > float64(maxDuration)/float64(time.Second) {
		return maxDuration, true
	}
	return time.Duration(seconds * float64(time.Second)), true
}

func newRobotsRule(pattern string, allow bool) robotsRule {
	pattern = normalizeRobotsOctets(strings.TrimSpace(pattern))
	rule := robotsRule{
		pattern:     pattern,
		allow:       allow,
		specificity: robotsRuleSpecificity(pattern),
	}

	if pattern == "" {
		return rule
	}
	if strings.Contains(pattern, "*") || strings.HasSuffix(pattern, "$") {
		rule.regex = compileRobotsPattern(pattern)
	}
	return rule
}

func robotsRuleSpecificity(pattern string) int {
	pattern = strings.TrimSuffix(pattern, "$")
	pattern = strings.ReplaceAll(pattern, "*", "")
	return len(pattern)
}

// compileRobotsPattern converts the small robots wildcard language to regexp.
//
// Robots paths are not full regular expressions. Only two special forms are
// supported here:
//   - * means "any characters"
//   - trailing $ means "end of target"
//
// Everything else is quoted, so a rule like /docs?.pdf matches a literal '?'.
func compileRobotsPattern(pattern string) *regexp.Regexp {
	endAnchored := strings.HasSuffix(pattern, "$")
	if endAnchored {
		pattern = strings.TrimSuffix(pattern, "$")
	}

	var b strings.Builder
	b.WriteString("^")
	parts := strings.Split(pattern, "*")
	for i, part := range parts {
		if i > 0 {
			b.WriteString(".*")
		}
		b.WriteString(regexp.QuoteMeta(part))
	}
	if endAnchored {
		b.WriteString("$")
	}

	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	return re
}

func (r robotsRule) matches(target string) bool {
	if r.pattern == "" {
		return false
	}
	if r.regex != nil {
		return r.regex.MatchString(target)
	}
	return strings.HasPrefix(target, r.pattern)
}

// Decode only unreserved ASCII octets. Canonicalize percent hex case, keep
// encoded delimiters distinct from literal delimiters, and compare UTF-8 bytes.
func normalizeRobotsOctets(s string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				i += 2
				b = byte(v)
				if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("-._~", rune(b)) {
					out.WriteByte(b)
					continue
				}
				out.WriteByte('%')
				out.WriteByte(hex[b>>4])
				out.WriteByte(hex[b&15])
				continue
			}
		}
		if b >= 0x7f || b <= ' ' || b == '%' {
			out.WriteByte('%')
			out.WriteByte(hex[b>>4])
			out.WriteByte(hex[b&15])
		} else {
			out.WriteByte(b)
		}
	}
	return out.String()
}

func (r *robotsRules) isAllowed(target, userAgent string) bool {
	allowed, _ := r.decision(target, userAgent)
	return allowed
}

func (r *robotsRules) decision(target, userAgent string) (bool, string) {
	if r == nil || r.failure != "" {
		return false, ""
	}
	target = normalizeRobotsOctets(target)
	if r.allowAll || target == "/robots.txt" {
		return true, ""
	}
	var best *robotsRule
	for _, rule := range r.selectRules(userAgent).rules {
		if rule.matches(target) && (best == nil || rule.specificity > best.specificity || rule.specificity == best.specificity && rule.allow) {
			best = &rule
		}
	}
	if best == nil {
		return true, ""
	}
	return best.allow, best.pattern
}

func (r *robotsRules) crawlDelayFor(userAgent string) time.Duration {
	if r == nil || r.allowAll {
		return 0
	}
	return min(30*time.Second, r.selectRules(userAgent).crawlDelay)
}

// selectRules picks the rules that apply to a crawler.
//
// Selection has two layers:
//
//  1. Pick the most specific matching User-agent token.
//     SiteLens beats * because length("sitelens") > 0.
//
//  2. Merge all groups tied at that same specificity.
//     That follows Google's behavior for duplicate matching groups.
func (r *robotsRules) selectRules(userAgent string) selectedRobotsRules {
	var selected selectedRobotsRules
	bestScore := -1
	for _, group := range r.groups {
		groupScore := -1
		for _, agent := range group.agents {
			if ok, score := robotsAgentMatches(agent, userAgent); ok && score > groupScore {
				groupScore = score
			}
		}
		if groupScore < 0 {
			continue
		}
		if groupScore > bestScore {
			bestScore = groupScore
			selected = selectedRobotsRules{named: groupScore > 0}
		}
		if groupScore == bestScore {
			selected.rules = append(selected.rules, group.rules...)
			if group.hasCrawlDelay && (!selected.hasCrawlDelay || group.crawlDelay > selected.crawlDelay) {
				selected.crawlDelay = group.crawlDelay
				selected.hasCrawlDelay = true
			}
		}
	}
	return selected
}

// robotsAgentMatches answers whether a User-agent line applies to our crawler.
//
// The returned score is used for specificity. Wildcard '*' matches everything
// with score 0. Named agents match case-insensitively against the product token
// before '/' so similarly named products cannot acquire each other’s rules.
func robotsAgentMatches(agent, userAgent string) (bool, int) {
	agent = strings.ToLower(strings.TrimSpace(agent))
	if agent == "" {
		return false, -1
	}
	if agent == "*" {
		return true, 0
	}

	agentToken := userAgentProduct(agent)
	product := userAgentProduct(userAgent)

	if agentToken == "" || product == "" {
		return false, -1
	}
	if agentToken == product {
		return true, len(agentToken)
	}
	return false, -1
}

func userAgentProduct(userAgent string) string {
	userAgent = strings.ToLower(strings.TrimSpace(userAgent))
	if userAgent == "" {
		return ""
	}
	if fields := strings.Fields(userAgent); len(fields) > 0 {
		userAgent = fields[0]
	}
	if idx := strings.Index(userAgent, "/"); idx >= 0 {
		userAgent = userAgent[:idx]
	}
	return strings.TrimSpace(userAgent)
}

// RobotsSitemaps returns the supplied origin's declarations in published
// order. Normal sitemap scope and redirect checks apply before any fetch.
func (s *Scheduler) RobotsSitemaps(ctx context.Context, rawURL string) ([]string, error) {
	if err := s.policy.checkURL(rawURL, true); err != nil {
		return nil, err
	}
	rules, _ := s.robots.rulesFor(ctx, rawURL)
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if rules.cause != nil {
		return nil, rules.cause
	}
	if rules.failure != "" {
		return nil, rules.unavailable()
	}
	return slices.Clone(rules.sitemaps), nil
}

// A saved digest identifies a request but cannot stand in for its target.
// Preserve the retrieval facts without matching any rule against the digest.
func simulationRules(r *robotsRules, target string) *robotsRules {
	if r == nil {
		return &robotsRules{failure: "no_robots_observation"}
	}
	if redactedToken.MatchString(target) {
		return &robotsRules{failure: "redacted_target", status: r.status, fetchedAt: r.fetchedAt}
	}
	return r
}

func (r *robotsRules) simulationFailure() string {
	if r.hasHTML && r.allowAll {
		return "html_fallback"
	}
	if r.allowAll && r.status != 404 && r.status != 410 && r.status >= 400 {
		return fmt.Sprintf("client_error_%d", r.status)
	}
	return r.failure
}
