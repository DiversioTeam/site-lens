package crawl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	errEncoding          = errors.New("unsupported Content-Encoding. Send plain text or gzip")
	errRetryRobots       = errors.New("retry robots.txt after the wait")
	errDowngrade         = errors.New("The redirect leaves HTTPS. Check the destination.")
	errDeferred          = errors.New("site asked for a longer wait")
	ErrOutOfScope        = errors.New("destination outside crawl scope")
	ErrOriginBudget      = fmt.Errorf("%w: per-origin request count", ErrRequestBudget)
	ErrRequestBudget     = errors.New("crawl request budget exhausted")
	ErrRobotsUnavailable = errors.New("robots.txt policy unavailable")
)

// requestPolicy belongs to one crawl. All network paths share the same
// origin selection, deadline and counters, including auxiliary resources.
type requestPolicy struct {
	lookupUntil    time.Time // Set only during the single-threaded seed lookup.
	mu             sync.Mutex
	origin         string
	external       bool
	deadline       time.Time
	remaining      int
	perOrigin      int
	requests       map[string]int
	remainingBytes int64
	deferred       map[string]string
	retryAt        map[string]time.Time
}

func newRequestPolicy(cfg seo.RuntimeConfig) *requestPolicy {
	if cfg.MaxRequests <= 0 {
		cfg.MaxRequests = config.DefaultMaxRequests
	}
	if cfg.MaxRequestsPerOrigin <= 0 {
		cfg.MaxRequestsPerOrigin = config.DefaultMaxRequestsPerOrigin
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = config.DefaultMaxBytes
	}
	if cfg.MaxDurationSeconds <= 0 || int64(cfg.MaxDurationSeconds) > (1<<63-1)/1_000_000_000 {
		cfg.MaxDurationSeconds = config.DefaultMaxDurationSeconds
	}
	p := &requestPolicy{
		external:       cfg.CrawlExternal,
		deadline:       time.Now().Add(time.Duration(cfg.MaxDurationSeconds) * time.Second),
		remaining:      cfg.MaxRequests,
		perOrigin:      cfg.MaxRequestsPerOrigin,
		remainingBytes: cfg.MaxBytes,
		requests:       make(map[string]int),
		deferred:       make(map[string]string),
		retryAt:        make(map[string]time.Time),
	}
	if cfg.SeedURL != "" {
		// Bind the configured origin even if the first seed is filtered.
		_ = p.checkURL(cfg.SeedURL, true)
	}
	return p
}

func (s *Scheduler) Deadline() time.Time { return s.policy.deadline }

// Origin checks deliberately preserve subdomains and non-default ports.
func requestOrigin(u *url.URL) (string, error) {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		u.Hostname() == "" || strings.Contains(u.Hostname(), "%") {
		return "", ErrOutOfScope
	}
	host, err := normalize.ASCIIHost(u.Hostname())
	if err != nil || host == "" {
		return "", ErrOutOfScope
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", ErrOutOfScope
		}
	}
	if port != "" && !(u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80") {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, nil
}

func loopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

func defaultUpgrade(from string, to *url.URL, origin string) bool {
	return to.Scheme == "https" && (to.Port() == "" || to.Port() == "443") && from == "http://"+strings.TrimPrefix(origin, "https://")
}

var errPrivateNetwork = fmt.Errorf("%w: this address is on a private network. Site Lens reads public sites, and previews at localhost", ErrOutOfScope)

// Only an operator-supplied seed can establish a local preview origin. A
// discovered link, redirect or sitemap member cannot expand its authority.
func (p *requestPolicy) check(u *url.URL, seed bool) (string, error) {
	origin, err := requestOrigin(u)
	if err != nil {
		return "", err
	}
	local := loopbackHost(u.Hostname())
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !local && !publicDestination(ip) {
		if seed {
			return "", errPrivateNetwork
		}
		return "", ErrOutOfScope
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.origin == "" && seed {
		p.origin = origin
	}
	if origin == p.origin {
		return origin, nil
	}
	upgrade := defaultUpgrade(p.origin, u, origin)
	if p.origin != "" && (!local && p.external || upgrade) {
		return origin, nil
	}
	return "", ErrOutOfScope
}

// Some sites keep their robots.txt on a sister host. RFC 9309, 2.3.1.2 asks to
// follow it there and to use the rules for the first host. This allows that one
// file and no page. A local preview stays on this computer.
func (p *requestPolicy) checkRulesElsewhere(u *url.URL) (string, error) {
	origin, err := requestOrigin(u)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	seed, err := url.Parse(p.origin)
	p.mu.Unlock()
	if err != nil || seed.Hostname() == "" || loopbackHost(seed.Hostname()) || loopbackHost(u.Hostname()) {
		return "", ErrOutOfScope
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicDestination(ip) {
		return "", ErrOutOfScope
	}
	return origin, nil
}

func (p *requestPolicy) checkURL(raw string, seed bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return ErrOutOfScope
	}
	_, err = p.check(u, seed)
	return err
}

// IsGlobalUnicast includes private and special-use prefixes. Keep those
// outside the crawler's public address space as well.
var specialUse = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicDestination(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	// IPv6 public global unicast allocation. Exclude embedded IPv4
	// translation and other special-use space outside this prefix.
	if ip.Is6() && ip.As16()[0]>>5 != 1 {
		return false
	}
	for _, block := range specialUse {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

type localPreviewKey struct{}

// Resolve and dial the validated numeric address in one step. No second DNS
// lookup or proxy may change a destination after validation.
func policyDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, ErrOutOfScope
	}
	ctx, cancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer cancel()
	if strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), ".localhost") {
		host = "127.0.0.1"
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	local, _ := ctx.Value(localPreviewKey{}).(bool)
	for _, ip := range ips {
		if !local && ip.Unmap().IsLoopback() {
			return nil, fmt.Errorf("%w: this name points to this computer. Use localhost or 127.0.0.1", ErrOutOfScope)
		}
		if !(local && ip.Unmap().IsLoopback() || !local && publicDestination(ip)) {
			return nil, errPrivateNetwork
		}
	}
	var dial net.Dialer
	err = ErrOutOfScope
	for _, ip := range ips {
		var conn net.Conn
		conn, err = dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// A custom non-HTTP RoundTripper is an injectable synthetic transport for tests.
func boundedTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		return base
	}
	clone := t.Clone()
	clone.Proxy = nil
	clone.DialContext = policyDial
	clone.DialTLS = nil
	clone.DialTLSContext = nil
	clone.MaxResponseHeaderBytes = 1 << 20
	return clone
}

// RoundTrip runs once per redirect and retry, including those issued by
// net/http internally when following Location headers.
// A jar belongs to one redirect chain and one exact origin. The standard
// jar handles paths, expiry and Secure, but would otherwise share ports.
type redirectCookies struct {
	origin string
	jar    *cookiejar.Jar
}

func (c *redirectCookies) apply(req *http.Request) {
	origin, err := requestOrigin(req.URL)
	if err != nil || origin != c.origin || c.jar == nil {
		return
	}
	for _, cookie := range c.jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
}
func (c *redirectCookies) state(u *url.URL) string {
	r := &http.Request{URL: u, Header: http.Header{}}
	c.apply(r)
	return r.Header.Get("Cookie")
}

type policyTransport struct {
	backoff     *backoffTracker
	cookies     *redirectCookies
	timeout     time.Duration
	s           *Scheduler
	base        http.RoundTripper
	robotsFile  bool
	renderAsset bool
	lookup      bool
	yieldRobots bool
}

// IsAttachment conservatively refuses to replay a download as inline content.
func IsAttachment(h http.Header) bool {
	for _, value := range h.Values("Content-Disposition") {
		kind, _, _ := strings.Cut(value, ";")
		if !strings.EqualFold(strings.TrimSpace(kind), "inline") {
			return true
		}
	}
	return false
}

// RenderTransport applies the same filter as the page queue before robots
// authorisation or any requests. It never adds an asset to the frontier.
func (s *Scheduler) RenderTransport(base http.RoundTripper) http.RoundTripper {
	return &policyTransport{s: s, base: boundedTransport(base), renderAsset: true}
}

// PageTransport wraps the fetcher's transport while preserving its TLS and
// connection pool settings. Install it once before starting a crawl.
func (s *Scheduler) PageTransport(base http.RoundTripper) http.RoundTripper {
	return &policyTransport{s: s, base: boundedTransport(base)}
}

func (p *requestPolicy) budgetLocked(origin string) error {
	if !time.Now().Before(p.retryAt[origin]) {
		delete(p.deferred, origin)
	}
	switch {
	case !time.Now().Before(p.deadline):
		return fmt.Errorf("%w: duration", ErrRequestBudget)
	case p.remaining <= 0:
		return fmt.Errorf("%w: request count", ErrRequestBudget)
	case p.requests[origin] >= p.perOrigin:
		return ErrOriginBudget
	case p.remainingBytes <= 0:
		return fmt.Errorf("%w: response bytes", ErrRequestBudget)
	case p.deferred[origin] != "":
		return errDeferred
	}
	return nil
}

func (p *requestPolicy) available(origin string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.budgetLocked(origin)
}

func (p *requestPolicy) reserve(ctx context.Context, origin string, robots *robotsCache, delay time.Duration) error {
	for {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		p.mu.Lock()
		if err := p.budgetLocked(origin); err != nil {
			p.mu.Unlock()
			return err
		}
		until := p.retryAt[origin]
		wait := time.Until(until)
		spacing := time.Duration(0)
		if wait <= 0 && delay > 0 {
			spacing = delay
			wait = robots.pace(origin, delay, false)
		}
		if wait <= 0 {
			p.remaining--
			p.requests[origin]++
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		// A previous address on this host can still be under Retry-After.
		// This is a new request, not another retry of the previous address.
		if spacing == 0 {
			if err := retryCountdown(ctx, until, 0, 0); err != nil {
				return err
			}
			continue
		}
		if err := waitWithNotice(ctx, wait, spacing, "Waiting"); err != nil {
			return err
		}
	}
}

func waitForRequest(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return context.Cause(ctx)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return nil
	}
}

// Accept both forms of Retry-After. A single origin cannot hold the whole
// run indefinitely through an unbounded wait.
// A 503 is temporary evidence only when the server supplies a retry time.
func asksToWait(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	raw := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if _, err := strconv.ParseUint(raw, 10, 64); err == nil {
		return true
	}
	_, err := http.ParseTime(raw)
	return err == nil
}

// A longer wait than this is a mistake of the server.
const maxRetryAfter = 7 * 24 * time.Hour

func retryAfter(header string, now time.Time) time.Duration {
	delay := time.Second
	if seconds, err := strconv.ParseUint(strings.TrimSpace(header), 10, 64); err == nil {
		delay = time.Duration(min(seconds, uint64(maxRetryAfter/time.Second))) * time.Second
	} else if until, err := http.ParseTime(header); err == nil {
		delay = until.Sub(now)
	}
	return max(time.Second, min(maxRetryAfter, delay))
}

func (t *policyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p := t.s.policy
	if normalize.EmailPath(req.URL) {
		return nil, ErrOutOfScope
	}
	if (t.renderAsset || t.lookup) && (req.Method != http.MethodGet || !t.s.filterMatch(req.URL.String(), req.URL.String())) {
		return nil, ErrOutOfScope
	}
	// During the seed lookup no unrelated host is asked. The seed's own rules may
	// be kept on one: a robots.txt that redirects is followed there.
	rulesElsewhere := t.robotsFile && req.Response != nil
	if seed, ok := req.Context().Value(lookupOrigin{}).(*url.URL); ok && !rulesElsewhere && !SeedPartner(seed, req.URL) {
		return nil, ErrOutOfScope
	}
	origin, err := p.check(req.URL, false)
	if err != nil && rulesElsewhere {
		origin, err = p.checkRulesElsewhere(req.URL)
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadlineCause(req.Context(), p.deadline, ErrRequestBudget)
	ctx = context.WithValue(ctx, localPreviewKey{}, loopbackHost(req.URL.Hostname()))
	fail := func(err error) (*http.Response, error) {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		cancel()
		return nil, err
	}
	if t.backoff != nil {
		if wait := t.backoff.WaitUntil(extractDomain(req.URL.String())); wait > 0 {
			if err := waitWithNotice(ctx, wait, 0, "Retrying in"); err != nil {
				return fail(err)
			}
		}
	}
	if !t.lookup && !t.robotsFile {
		if err := waitWithNotice(ctx, time.Until(p.lookupUntil), 0, "Waiting between requests for"); err != nil {
			return fail(err)
		}
	}
	if (t.renderAsset || t.lookup) && t.s.config.Delay > 0 {
		if err := waitWithNotice(ctx, time.Duration(t.s.config.Delay*float64(time.Second)), 0, "Waiting between requests for"); err != nil {
			return fail(err)
		}
	}
	var delay time.Duration
	if !t.robotsFile && t.s.config.RespectRobots {
		c := t.s.robots
		rules, target := c.rulesForRequest(ctx, req.URL.String(), t.yieldRobots)
		delay = rules.crawlDelayFor(c.userAgent)
		if err := c.checkRules(ctx, rules, target); err != nil {
			if t.renderAsset && errors.Is(err, errRobotsDenied) {
				return fail(ErrOutOfScope)
			}
			if errors.Is(err, errRobotsDenied) {
				t.s.rememberPrivateAccess(req.URL.String())
			}
			return fail(err)
		}
	}
	if err := p.reserve(ctx, origin, t.s.robots, delay); err != nil {
		return fail(err)
	}
	if t.timeout > 0 {
		outer := cancel
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, t.timeout)
		cancel = func() { stop(); outer() }
	}
	r := req.Clone(ctx)
	if t.s.config.RespectRobots || t.s.config.UserAgent != "" {
		r.Header.Set("User-Agent", t.s.robots.defaultUserAgent())
	}
	// Redirected requests do not need the preceding URL or credentials.
	// Let the HTTP transport advertise and decode gzip itself.
	r.Header.Del("Accept-Encoding")
	r.Header.Del("Referer")
	r.Header.Del("Authorization")
	r.Header.Del("Cookie")
	if t.cookies != nil {
		t.cookies.apply(r)
	}
	if t.lookup {
		p.lookupUntil = time.Now().Add(time.Duration(t.s.config.Delay * float64(time.Second)))
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return fail(err)
	}
	if c := t.cookies; c != nil && redirectStatus(resp.StatusCode) {
		if c.origin != origin {
			c.origin = origin
			c.jar, _ = cookiejar.New(nil)
		}
		c.jar.SetCookies(r.URL, resp.Cookies())
	}
	if asksToWait(resp) || (t.lookup && resp.StatusCode >= 500 && resp.StatusCode < 600) {
		now := time.Now()
		until := now.Add(retryAfter(resp.Header.Get("Retry-After"), now))
		p.mu.Lock()
		if until.Sub(now) > time.Minute {
			p.deferred[origin] = resp.Header.Get("Retry-After")
		}
		if until.After(p.retryAt[origin]) {
			p.retryAt[origin] = until
		}
		p.mu.Unlock()
	}
	if resp.Body == nil {
		resp.Body = http.NoBody
	}
	if unreadableEncoding(resp.Header) {
		resp.Body.Close()
		if t.robotsFile || t.renderAsset || t.lookup || t.cookies == nil {
			return fail(errEncoding)
		}
		resp.Body = http.NoBody
	}
	resp.Body = &budgetBody{ReadCloser: resp.Body, p: p, cancel: cancel, ctx: ctx}
	return resp, nil
}

func unreadableEncoding(h http.Header) bool {
	for _, value := range h.Values("Content-Encoding") {
		if value != "" && !strings.EqualFold(strings.TrimSpace(value), "identity") {
			return true
		}
	}
	return false
}

// Reserve bytes during each read so even concurrent clients cannot exceed
// the shared decoded body budget. Return the unused part after a short read.
type budgetBody struct {
	io.ReadCloser
	p      *requestPolicy
	cancel context.CancelFunc
	ctx    context.Context
}

func (b *budgetBody) Read(buf []byte) (int, error) {
	if err := context.Cause(b.ctx); err != nil {
		return 0, err
	}
	b.p.mu.Lock()
	size := min(int64(len(buf)), b.p.remainingBytes)
	b.p.remainingBytes -= size
	b.p.mu.Unlock()
	if size == 0 && len(buf) > 0 {
		return 0, fmt.Errorf("%w: response bytes", ErrRequestBudget)
	}
	n, err := b.ReadCloser.Read(buf[:size])
	b.p.mu.Lock()
	b.p.remainingBytes += size - int64(n)
	b.p.mu.Unlock()
	if cause := context.Cause(b.ctx); cause != nil {
		err = cause
	}
	return n, err
}

func (b *budgetBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

// DeferredOrigins returns the requested waits after the crawl has stopped.
func (s *Scheduler) longestWait() (last time.Time) {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	for origin := range s.policy.deferred {
		if until := s.policy.retryAt[origin]; until.After(last) {
			last = until
		}
	}
	return last
}

func (s *Scheduler) DeferredOrigins() map[string]string {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	for origin := range s.policy.deferred {
		if !time.Now().Before(s.policy.retryAt[origin]) {
			delete(s.policy.deferred, origin)
		}
	}
	return maps.Clone(s.policy.deferred)
}

// RemainingPageRequests accounts for the requests already spent on redirects,
// retries, robots and discovery. It is an upper bound for the starting site.
func (s *Scheduler) RemainingPageRequests() int {
	p := s.policy
	p.mu.Lock()
	defer p.mu.Unlock()
	return min(p.remaining, p.perOrigin-p.requests[p.origin])
}

// PageDelay is the pause between two pages of the starting site.
func (s *Scheduler) PageDelay() time.Duration {
	done, cancel := context.WithCancel(context.Background())
	cancel() // Use only the rules that were read. Never ask again.
	rules, _ := s.robots.rulesFor(done, s.config.SeedURL)
	return max(time.Duration(s.config.Delay*float64(time.Second)), rules.crawlDelayFor(s.robots.userAgent))
}

func (s *Scheduler) canResume() bool {
	for _, item := range s.queue.Snapshot() {
		if unsafeCheckpointValue(item.RawURL) {
			continue
		}
		origin, _, _, _ := robotsRequestParts(item.RawURL)
		if err := s.policy.available(origin); err == nil || err == errDeferred {
			return true
		}
	}
	return false
}

// ResumeAfter returns the first deadline for a pending host with requests left.
func (s *Scheduler) ResumeAfter() time.Time {
	pending := s.PendingURLs()
	p := s.policy
	p.mu.Lock()
	defer p.mu.Unlock()
	var first time.Time
	for _, raw := range pending {
		origin, _, _, _ := robotsRequestParts(raw)
		if p.budgetLocked(origin) == errDeferred && (first.IsZero() || p.retryAt[origin].Before(first)) {
			first = p.retryAt[origin]
		}
	}
	return first
}
