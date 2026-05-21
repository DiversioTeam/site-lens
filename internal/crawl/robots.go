package crawl

import (
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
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
//	  ├─ robotsCache.IsAllowed(url, "SiteLens/1.0")
//	  │    ├─ cache key: https://example.com        (scheme + host + port)
//	  │    ├─ cache miss: GET https://example.com/robots.txt
//	  │    ├─ parse matching User-agent group
//	  │    └─ apply longest Allow/Disallow rule
//	  │
//	  ├─ if denied: return errRobotsDenied
//	  │             orchestrator records url_attempts.error_type=robots_denied
//	  │
//	  └─ if allowed: robotsCache.WaitUntil(url)
//	                applies Crawl-delay before the fetcher touches the page
//
// First-principles rules used here:
//   - Cache per origin. A robots file belongs to exactly one scheme+host+port.
//   - Fail open. Missing, broken, or unreachable robots.txt allows crawling.
//     A missing politeness file should not make the whole crawl unusable.
//   - Prefer the most specific User-agent group. "SiteLens" beats "*".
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
	defaultRobotsMaxSize      = 512 * 1024 // 512 KiB is more than enough for real-world robots.txt files.
)

// robotsCache is the in-memory robots.txt brain for one crawl scheduler.
//
// It intentionally has no storage dependency. The crawl package decides what
// may be fetched; the orchestrator decides how to persist the result.
//
// The mutex protects three things that change over time:
//   - rules: downloaded and parsed robots.txt files
//   - each rules.lastRequest: the last reserved Crawl-delay slot
//   - test overrides such as client/now when tests configure them before use
//
// Cache key choice matters. We use the full origin, not just the domain:
//
//	http://example.com      != https://example.com
//	https://example.com     != https://example.com:8443
//
// That mirrors how browsers and servers scope /robots.txt.
type robotsCache struct {
	mu        sync.RWMutex
	rules     map[string]*robotsRules
	ttl       time.Duration
	client    *http.Client
	userAgent string
	now       func() time.Time
}

// robotsRules holds one parsed robots.txt response.
//
// allowAll is used for fail-open cases such as 404, timeout, DNS failure, or
// malformed requests. We still cache that decision for ttl so a missing robots
// file is not re-fetched before every URL.
type robotsRules struct {
	fetchedAt   time.Time
	allowAll    bool
	groups      []robotsGroup
	lastRequest time.Time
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
		rules:     make(map[string]*robotsRules),
		ttl:       defaultRobotsTTL,
		client:    &http.Client{Timeout: defaultRobotsFetchTimeout},
		userAgent: ua,
		now:       time.Now,
	}
}

// IsAllowed checks whether the given URL is allowed by robots.txt for the user agent.
// Returns true if robots.txt is missing, unavailable, or the URL cannot be parsed (fail-open).
func (c *robotsCache) IsAllowed(rawURL, userAgent string) bool {
	if strings.TrimSpace(userAgent) == "" {
		userAgent = c.defaultUserAgent()
	}

	rules, target, ok := c.rulesFor(rawURL, userAgent)
	if !ok {
		return true
	}
	return rules.isAllowed(target, userAgent)
}

// WaitUntil returns the duration to wait before the next request to the URL's origin,
// based on the selected robots.txt crawl-delay. Returns 0 if no delay is needed.
func (c *robotsCache) WaitUntil(rawURL string) time.Duration {
	userAgent := c.defaultUserAgent()
	rules, _, ok := c.rulesFor(rawURL, userAgent)
	if !ok {
		return 0
	}

	delay := rules.crawlDelayFor(userAgent)
	if delay <= 0 {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.currentTime()
	if rules.lastRequest.IsZero() {
		rules.lastRequest = now
		return 0
	}

	elapsed := now.Sub(rules.lastRequest)
	if elapsed >= delay {
		rules.lastRequest = now
		return 0
	}

	wait := delay - elapsed
	// Reserve the next request slot. This keeps concurrent callers from all
	// receiving the same short wait and then stampeding the origin together.
	rules.lastRequest = now.Add(wait)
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
func (c *robotsCache) rulesFor(rawURL, userAgent string) (*robotsRules, string, bool) {
	origin, robotsURL, target, ok := robotsRequestParts(rawURL)
	if !ok {
		return nil, "", false
	}
	return c.ensureRules(origin, robotsURL, userAgent), target, true
}

// ensureRules returns fresh-enough rules for an origin.
//
// The method uses a double-check pattern:
//   - RLock fast path for normal cache hits
//   - Lock slow path for misses/expired entries
//   - re-check under Lock so two goroutines do not both fetch robots.txt
func (c *robotsCache) ensureRules(origin, robotsURL, userAgent string) *robotsRules {
	now := c.currentTime()

	c.mu.RLock()
	if rules, ok := c.rules[origin]; ok && !robotsRulesExpired(now, rules.fetchedAt, c.ttl) {
		c.mu.RUnlock()
		return rules
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()

	now = c.currentTime()
	if rules, ok := c.rules[origin]; ok && !robotsRulesExpired(now, rules.fetchedAt, c.ttl) {
		return rules
	}

	rules := c.fetchRulesLocked(robotsURL, userAgent, now)
	c.rules[origin] = rules
	return rules
}

// fetchRulesLocked downloads and parses one /robots.txt file.
//
// Caller must hold c.mu. Keeping the fetch under the lock is intentional for
// V1: it guarantees one fetch per origin on cache miss. If crawler concurrency
// becomes high, this can be changed to per-origin singleflight without changing
// the public scheduler behavior.
func (c *robotsCache) fetchRulesLocked(robotsURL, userAgent string, fetchedAt time.Time) *robotsRules {
	req, err := http.NewRequest(http.MethodGet, robotsURL, nil)
	if err != nil {
		return newAllowAllRobotsRules(fetchedAt)
	}

	if strings.TrimSpace(userAgent) == "" {
		userAgent = c.defaultUserAgent()
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/plain,*/*;q=0.8")

	client := c.client
	if client == nil {
		client = &http.Client{Timeout: defaultRobotsFetchTimeout}
		c.client = client
	}

	resp, err := client.Do(req)
	if err != nil {
		return newAllowAllRobotsRules(fetchedAt)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return newAllowAllRobotsRules(fetchedAt)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultRobotsMaxSize+1))
	if err != nil {
		return newAllowAllRobotsRules(fetchedAt)
	}
	if len(body) > defaultRobotsMaxSize {
		body = body[:defaultRobotsMaxSize]
	}

	return parseRobotsTxt(body, fetchedAt)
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

func newAllowAllRobotsRules(fetchedAt time.Time) *robotsRules {
	return &robotsRules{fetchedAt: fetchedAt, allowAll: true}
}

// robotsRequestParts parses a crawl URL for robots.txt lookup.
//
// It fails closed from a parsing perspective but fail-open from a crawl-policy
// perspective: callers treat ok=false as "do not block this URL". That avoids
// robots code becoming a second URL validator. URL normalization and fetching
// own malformed-URL handling elsewhere.
func robotsRequestParts(rawURL string) (origin, robotsURL, target string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", "", false
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", false
	}

	host := strings.ToLower(u.Host)
	origin = scheme + "://" + host
	robotsURL = origin + "/robots.txt"

	target = u.EscapedPath()
	if target == "" {
		target = "/"
	}
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}

	return origin, robotsURL, target, true
}

// parseRobotsTxt turns text into groups without trying to be a general config parser.
//
// Important parser behavior:
//   - comments and blank lines are ignored
//   - User-agent starts a new group only after the previous group saw rules or
//     another directive
//   - unknown directives are ignored, but still count as group content so a
//     later User-agent does not accidentally merge into the previous group
//   - Sitemap is intentionally ignored here; sitemap discovery is separate work
func parseRobotsTxt(body []byte, fetchedAt time.Time) *robotsRules {
	rules := &robotsRules{fetchedAt: fetchedAt}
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

	for _, rawLine := range strings.Split(string(body), "\n") {
		line := stripRobotsComment(rawLine)
		if line == "" {
			// Blank lines are not semantic separators in Google's parser;
			// skip them and let the next User-agent directive end the group.
			continue
		}

		key, value, ok := strings.Cut(line, ":")
		if !ok {
			if hasGroup && len(current.agents) > 0 {
				seenDirective = true
			}
			continue
		}

		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)

		switch key {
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
			if value != "" {
				current.rules = append(current.rules, newRobotsRule(value, true))
			}
		case "disallow":
			if !hasGroup || len(current.agents) == 0 {
				continue
			}
			seenDirective = true
			// Empty Disallow means "allow all" for this group.
			if value != "" {
				current.rules = append(current.rules, newRobotsRule(value, false))
			}
		case "crawl-delay":
			if !hasGroup || len(current.agents) == 0 {
				continue
			}
			seenDirective = true
			if delay, ok := parseCrawlDelay(value); ok {
				current.crawlDelay = delay
				current.hasCrawlDelay = true
			}
		default:
			// Unknown directives (including Sitemap, which is intentionally
			// not parsed in V1) are ignored, but once a non-User-agent line
			// appears, a later User-agent starts a new group.
			if hasGroup && len(current.agents) > 0 {
				seenDirective = true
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
// Bad values are ignored. That is safer than treating a malformed delay as an
// infinite wait or as a hard crawl failure.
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
		return 0, false
	}

	return time.Duration(seconds * float64(time.Second)), true
}

func newRobotsRule(pattern string, allow bool) robotsRule {
	pattern = strings.TrimSpace(pattern)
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

func (r *robotsRules) isAllowed(target, userAgent string) bool {
	if r == nil || r.allowAll {
		return true
	}

	selected := r.selectRules(userAgent)
	bestSpecificity := -1
	allowed := true
	for _, rule := range selected.rules {
		if !rule.matches(target) {
			continue
		}
		if rule.specificity > bestSpecificity || (rule.specificity == bestSpecificity && rule.allow) {
			bestSpecificity = rule.specificity
			allowed = rule.allow
		}
	}
	return allowed
}

func (r *robotsRules) crawlDelayFor(userAgent string) time.Duration {
	if r == nil || r.allowAll {
		return 0
	}
	return r.selectRules(userAgent).crawlDelay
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
			selected = selectedRobotsRules{}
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
// before '/', and also against the full user-agent string for practical sites
// that list "SiteLens" while we send "SiteLens/1.0 (...)".
func robotsAgentMatches(agent, userAgent string) (bool, int) {
	agent = strings.ToLower(strings.TrimSpace(agent))
	if agent == "" {
		return false, -1
	}
	if agent == "*" {
		return true, 0
	}

	agentToken := userAgentProduct(agent)
	fullUA := strings.ToLower(strings.TrimSpace(userAgent))
	product := userAgentProduct(userAgent)

	if agentToken == "" || product == "" {
		return false, -1
	}
	if agentToken == product || strings.Contains(product, agentToken) || strings.Contains(fullUA, agentToken) {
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
