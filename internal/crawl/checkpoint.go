package crawl

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Leave room in the enclosing checkpoint for attempt and backoff state.
// Checkpoints are local, versioned data, never a source of crawl authority.
const maxFrontierBytes = 240 << 20

type frontierCheckpoint struct {
	SampleSeed     string                      `json:"sample_seed,omitempty"`
	Version        int                         `json:"version"`
	Frontier       *ResumeState                `json:"frontier"`
	Discovery      seo.Discovery               `json:"discovery"`
	ManifestsSeen  []string                    `json:"manifests_seen"`
	Remaining      int                         `json:"remaining_requests"`
	RemainingBytes int64                       `json:"remaining_bytes"`
	RemainingTime  time.Duration               `json:"remaining_time_ns"`
	Requests       map[string]int              `json:"origin_requests"`
	Deferred       map[string]string           `json:"deferred,omitempty"`
	RetryAt        map[string]time.Time        `json:"retry_at"`
	Robots         map[string]checkpointPolicy `json:"robots"`
}

// Persist only parsed directives. Never serialize response headers, comments,
// compiled regexes, arbitrary errors, a client's transport or cookies.
type checkpointPolicy struct {
	FetchedAt   time.Time         `json:"fetched_at"`
	LastRequest time.Time         `json:"last_request"`
	MaxAge      time.Duration     `json:"max_age_ns"`
	Status      int               `json:"status"`
	Failure     string            `json:"failure,omitempty"`
	Sitemaps    []string          `json:"sitemaps,omitempty"`
	Groups      []checkpointGroup `json:"groups,omitempty"`
}

type checkpointGroup struct {
	Agents []string         `json:"agents"`
	Rules  []checkpointRule `json:"rules,omitempty"`
	Delay  *time.Duration   `json:"delay_ns,omitempty"`
}

type checkpointRule struct {
	Pattern string `json:"pattern"`
	Allow   bool   `json:"allow"`
}

var (
	errUnsafeFrontier  = errors.New("cannot resume frontier with credential-bearing, redacted or invalid request data")
	errQueueTooLong    = errors.New("too many addresses are waiting to save the place")
	errInvalidFrontier = errors.New("invalid or incompatible scheduler checkpoint")
	redactedToken      = regexp.MustCompile(`(?i)redacted-[0-9a-f]{32}`)
)

// A digest in a query parameter is an evidence identifier, never a request
// credential. Check the raw spelling and decoded parameter names.
func unsafeCheckpointValue(raw string) bool {
	if !utf8.ValidString(raw) || normalize.Redact(raw) != raw || redactedToken.MatchString(raw) {
		return true
	}
	i := strings.IndexAny(raw, "?#")
	return i >= 0 && (secretField(raw[:i], true) || secretField(raw[i+1:], true))
}

// secretField finds what Redact had to leave alone. It works on addresses in
// text, where a quote or a second question mark can end a match. An identifier
// must fill its field, because the rest may belong to the secret. With empty,
// the name of a secret is enough.
func secretField(query string, empty bool) bool {
	for _, field := range strings.FieldsFunc(query, func(r rune) bool { return strings.ContainsRune("&#;", r) }) {
		// The value can be an address with a query of its own.
		if name, value, ok := strings.Cut(field, "="); ok && strings.Contains(value, "?") && normalize.SecretField(name, value) {
			return true
		}
		for part := range strings.SplitSeq(field, "?") {
			name, value, ok := strings.Cut(part, "=")
			if len(value) == len("redacted-")+32 && redactedToken.MatchString(value) && strings.HasSuffix(field, value) {
				continue
			}
			if ok && (empty || value != "") && (redactedToken.MatchString(value) || normalize.SecretField(name, value)) {
				return true
			}
		}
	}
	return false
}

// The discovered set is used only for counting distinct input spellings.
// Hash sensitive spellings before adding them, so a discarded link or a
// completed request cannot leak a secret or prevent a later pause. The
// queue separately checks the original URL before it can be persisted.
func discoveryIdentity(raw string) string {
	const marker = "sha256:"
	if !strings.HasPrefix(raw, marker) && !unsafeCheckpointValue(raw) {
		return raw
	}
	sum := sha256.Sum256([]byte(raw))
	return marker + hex.EncodeToString(sum[:])
}

// Comparison keys and provenance pointers are never used as requests. They
// may contain stable redaction identifiers but never raw URL credentials.
func unsafeCheckpointReference(key string) bool {
	if !utf8.ValidString(key) || normalize.Redact(key) != key {
		return true
	}
	i := strings.IndexAny(key, "?#")
	return i >= 0 && secretField(key[i+1:], false)
}

func (s *Scheduler) snapshotPolicies() map[string]checkpointPolicy {
	s.robots.mu.Lock()
	defer s.robots.mu.Unlock()
	s.robots.paceMu.Lock()
	defer s.robots.paceMu.Unlock()
	now := s.robots.currentTime()
	out := make(map[string]checkpointPolicy, len(s.robots.rules))
	for origin, r := range s.robots.rules {
		// Do not store no-store/expired policies. Keep the last reserved
		// slot so the first revalidation cannot reset Crawl-delay.
		entry := checkpointPolicy{LastRequest: s.robots.last[origin]}
		if r.fetchedAt.After(now) || robotsRulesExpired(now, r.fetchedAt, min(r.maxAge, s.robots.ttl)) {
			out[origin] = entry
			continue
		}
		entry.FetchedAt, entry.MaxAge, entry.Status, entry.Failure = r.fetchedAt, min(r.maxAge, s.robots.ttl), r.status, r.failure
		entry.Sitemaps = slices.Clone(r.sitemaps)
		refresh := r.hasHTML || slices.ContainsFunc(r.sitemaps, unsafeCheckpointValue)
		for _, g := range r.groups {
			group := checkpointGroup{Agents: slices.Clone(g.agents)}
			refresh = refresh || slices.ContainsFunc(g.agents, unsafeCheckpointValue)
			if g.hasCrawlDelay {
				group.Delay = &g.crawlDelay
			}
			for _, rule := range g.rules {
				refresh = refresh || unsafeCheckpointValue(rule.pattern)
				group.Rules = append(group.Rules, checkpointRule{Pattern: rule.pattern, Allow: rule.allow})
			}
			entry.Groups = append(entry.Groups, group)
		}
		// Never remove just the sensitive rules. A partial allow/disallow
		// set could accidentally authorize a previously denied request.
		if refresh {
			entry = checkpointPolicy{LastRequest: s.robots.last[origin]}
		}
		out[origin] = entry
	}
	return out
}

const signInSkip = "sign_in"

// At a pause boundary no worker can add or remove requests. Keep only
// redacted identities for omitted links so rediscovery cannot queue them.
func (s *Scheduler) omitSignInLinks() {
	items := s.queue.Snapshot()
	safe := slices.DeleteFunc(items, func(q queueItem) bool {
		if !unsafeCheckpointValue(q.RawURL) {
			return false
		}
		s.unschedule(q.NormURL, signInSkip)
		return true
	})
	if len(safe) != len(items) {
		s.queue.Restore(safe)
	}
}

// Snapshot must run at a quiescent attempt boundary after the document,
// links and any browser resources have completed. It performs no I/O.
func (s *Scheduler) Snapshot() (json.RawMessage, error) {
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	state := s.ResumeState()
	slices.Sort(state.Discovered)
	slices.Sort(state.Seen)
	slices.Sort(state.OwnerSeeds)
	cp := frontierCheckpoint{Version: 1, Frontier: state, Discovery: s.discovery, ManifestsSeen: copyStringSet(s.manifestsSeen), Robots: s.snapshotPolicies()}
	if s.config.Audit && s.queue.seed != s.config.SeedURL {
		cp.SampleSeed = s.queue.seed
	}
	slices.Sort(cp.ManifestsSeen)
	p := s.policy
	p.mu.Lock()
	cp.Remaining, cp.RemainingBytes = p.remaining, p.remainingBytes
	cp.RemainingTime = max(0, time.Until(p.deadline))
	cp.Deferred = maps.Clone(p.deferred)
	cp.Requests, cp.RetryAt = maps.Clone(p.requests), maps.Clone(p.retryAt)
	p.mu.Unlock()
	if err := cp.validate(s); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxFrontierBytes {
		return nil, errQueueTooLong
	}
	return raw, nil
}

func uniqueSorted(values []string) bool {
	for i, value := range values {
		if i > 0 && values[i-1] >= value {
			return false
		}
	}
	return true
}

func (cp *frontierCheckpoint) validate(s *Scheduler) error {
	f := cp.Frontier
	if cp.Version != 1 || f == nil || cp.Requests == nil || cp.RetryAt == nil || cp.Robots == nil || f.Origin == "" ||
		f.Discovered == nil || f.Seen == nil || f.Queue == nil || f.TotalDiscovered != len(f.Discovered) || len(f.Seen) > len(f.Discovered) ||
		!uniqueSorted(f.Discovered) || !uniqueSorted(f.Seen) || !uniqueSorted(cp.ManifestsSeen) {
		return errInvalidFrontier
	}
	started := time.Now()
	limits := newRequestPolicy(s.config)
	if limits.origin == "" || limits.origin != f.Origin {
		return ErrOutOfScope
	}
	validOrigin := func(key string, budget bool) bool {
		u, err := url.Parse(key)
		if err != nil {
			return false
		}
		origin, err := limits.check(u, false)
		// Redirects for robots may spend requests elsewhere. Only the
		// counters get this exception. Cached permissions stay in scope.
		if err != nil && budget {
			origin, err = limits.checkRulesElsewhere(u)
		}
		return err == nil && key == origin
	}
	if cp.Remaining < 0 || cp.Remaining > limits.remaining || cp.RemainingBytes < 0 || cp.RemainingBytes > limits.remainingBytes ||
		cp.RemainingTime < 0 || cp.RemainingTime > limits.deadline.Sub(started) {
		return errInvalidFrontier
	}
	used := limits.remaining - cp.Remaining
	for origin, n := range cp.Requests {
		if !validOrigin(origin, true) || n < 1 || n > limits.perOrigin || n > used {
			return errInvalidFrontier
		}
		used -= n
	}
	if used != 0 {
		return errInvalidFrontier
	}
	for origin := range cp.Deferred {
		if cp.RetryAt[origin].IsZero() {
			return errInvalidFrontier
		}
	}
	for origin, at := range cp.RetryAt {
		if cp.Requests[origin] < 1 || at.IsZero() || at.After(started.Add(maxRetryAfter)) {
			return errInvalidFrontier
		}
	}
	for origin := range cp.Robots {
		if !validOrigin(origin, false) {
			return ErrOutOfScope
		}
	}
	if slices.ContainsFunc(f.Discovered, unsafeCheckpointValue) || slices.ContainsFunc(cp.ManifestsSeen, unsafeCheckpointValue) {
		return errUnsafeFrontier
	}
	seen := make(map[string]bool, len(f.Seen))
	for _, key := range f.Seen {
		norm, err := normalize.Normalize(key)
		if unsafeCheckpointReference(key) {
			return errUnsafeFrontier
		}
		if err != nil || key != norm || limits.checkURL(key, false) != nil {
			return errInvalidFrontier
		}
		seen[key] = true
	}
	if cp.SampleSeed != "" && (!s.config.Audit || !seen[cp.SampleSeed] || unsafeCheckpointReference(cp.SampleSeed) || limits.checkURL(cp.SampleSeed, false) != nil) {
		return errInvalidFrontier
	}
	for key, reason := range f.Skipped {
		if unsafeCheckpointReference(key) {
			return errUnsafeFrontier
		}
		if seen[key] || (reason != signInSkip && reason != "budget" && reason != "request_limit" && reason != "evaluated" && reason != "scope" && reason != "filter" && reason != "depth" && !growthSkipped(reason)) {
			return errInvalidFrontier
		}
	}
	for _, q := range f.Queue {
		if unsafeCheckpointValue(q.RawURL) || unsafeCheckpointReference(q.Parent) {
			return errUnsafeFrontier
		}
		norm, err := normalize.Normalize(q.RawURL)
		_, discovered := slices.BinarySearch(f.Discovered, q.RawURL)
		if err != nil || !discovered || norm != q.NormURL || !seen[norm] || q.Depth < 0 || depthExceedsLimit(s.config.MaxDepth, q.Depth) ||
			!s.filterMatch(q.RawURL, norm) || limits.checkURL(q.RawURL, false) != nil {
			return errInvalidFrontier
		}
		if q.Parent != "" {
			parent, err := normalize.Normalize(q.Parent)
			if err != nil || parent != q.Parent || q.Depth == 0 || limits.checkURL(parent, false) != nil {
				return errInvalidFrontier
			}
		}
		delete(seen, norm) // a queue identity must occur exactly once
	}
	if cp.Discovery.Version != 1 || len(cp.Discovery.Manifests) > maxRunManifests || len(cp.Discovery.Memberships) > maxRunMemberships {
		return errInvalidFrontier
	}
	for _, m := range cp.Discovery.Memberships {
		if m.Manifest < 0 || m.Manifest >= len(cp.Discovery.Manifests) || m.Position < 1 || unsafeCheckpointReference(m.URL) {
			return errInvalidFrontier
		}
		for _, a := range m.Alternates {
			if unsafeCheckpointReference(a.URL) {
				return errUnsafeFrontier
			}
		}
	}
	for _, m := range cp.Discovery.Manifests {
		if unsafeCheckpointReference(m.URL) || unsafeCheckpointReference(m.Parent) || unsafeCheckpointReference(m.FinalURL) {
			return errUnsafeFrontier
		}
	}
	for _, r := range cp.Discovery.Inventory {
		if unsafeCheckpointReference(r.URL) || unsafeCheckpointReference(r.Preferred) || unsafeCheckpointReference(r.MigrationTarget) || slices.ContainsFunc(r.Aliases, unsafeCheckpointReference) {
			return errUnsafeFrontier
		}
	}
	return nil
}

func (entry checkpointPolicy) restore(now time.Time) (*robotsRules, error) {
	r := &robotsRules{failure: "expired"}
	// reserveDelay records the next slot *before* waiting for it. A request
	// timeout can leave that slot in the future. Keep the reservation even if
	// the corresponding policy expires and must be fetched again.
	const maxDuration = time.Duration(1<<63 - 1)
	if entry.MaxAge < 0 || entry.MaxAge > defaultRobotsTTL || entry.LastRequest.After(now.Add(maxDuration)) {
		return nil, errInvalidFrontier
	}
	// A clock rollback or stale timestamp is never grounds for extending
	// a robots permission. rulesFor re-fetches before making a decision.
	if now.Before(entry.FetchedAt) || robotsRulesExpired(now, entry.FetchedAt, entry.MaxAge) {
		return r, nil
	}
	r.status, r.fetchedAt, r.failure, r.maxAge = entry.Status, entry.FetchedAt, entry.Failure, entry.MaxAge
	if r.status == 206 && r.failure == "" {
		r.failure = "partial_response"
	}
	switch r.failure {
	case "":
		r.allowAll = r.status >= 400 && r.status < 500 && r.status != 429
		if !r.allowAll && (r.status < 200 || r.status >= 300) {
			return nil, errInvalidFrontier
		}
	case "origin_budget":
		r.cause = ErrOriginBudget
	case "budget":
		r.cause = ErrRequestBudget
	case "scope":
		r.cause = ErrOutOfScope
	case "retry_pending", "partial_response", "unreachable", "timeout", "oversize", "invalid_encoding", "rate_limited":
	default:
		return nil, errInvalidFrontier
	}
	if slices.ContainsFunc(entry.Sitemaps, unsafeCheckpointValue) {
		return nil, errUnsafeFrontier
	}
	r.sitemaps = entry.Sitemaps
	remaining := 3 * defaultRobotsMaxSize // each path octet can become a percent escape
	for _, item := range entry.Groups {
		if len(item.Agents) == 0 || slices.ContainsFunc(item.Agents, unsafeCheckpointValue) {
			return nil, errInvalidFrontier
		}
		group := robotsGroup{agents: item.Agents}
		if item.Delay != nil {
			if *item.Delay < 0 || *item.Delay > maxDuration-max(0, entry.LastRequest.Sub(now)) {
				return nil, errInvalidFrontier
			}
			group.crawlDelay, group.hasCrawlDelay = *item.Delay, true
		}
		for _, rule := range item.Rules {
			remaining -= len(rule.Pattern)
			if remaining < 0 || !strings.HasPrefix(rule.Pattern, "/") || unsafeCheckpointValue(rule.Pattern) {
				return nil, errInvalidFrontier
			}
			group.rules = append(group.rules, newRobotsRule(rule.Pattern, rule.Allow))
		}
		r.groups = append(r.groups, group)
	}
	return r, nil
}

// Restore accepts only a fresh scheduler bound to the operator's original
// seed. The caller must verify the effective configuration hash first. All
// data is validated before publishing any state. Active time resumes with
// the remaining duration, but server deadlines continue to age while paused.
func (s *Scheduler) Restore(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > maxFrontierBytes || !utf8.Valid(raw) {
		return errInvalidFrontier
	}
	var cp frontierCheckpoint
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&cp) != nil || dec.Decode(new(any)) != io.EOF {
		return errInvalidFrontier
	}
	if err := cp.validate(s); err != nil {
		return err
	}
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	if s.Metrics() != (SchedulerMetrics{}) || len(s.manifestsSeen) > 0 || len(s.discovery.Inventory) > 0 || s.discovery.Declared || len(s.policy.requests) > 0 || len(s.robots.rules) > 0 {
		return errors.New("restore requires a fresh scheduler")
	}
	now := s.robots.currentTime()
	rules := make(map[string]*robotsRules, len(cp.Robots))
	for origin, entry := range cp.Robots {
		r, err := entry.restore(now)
		if err != nil {
			return err
		}
		r.origin = origin
		rules[origin] = r
	}
	growth := newGrowthTracker(s.config.Growth)
	if !uniqueSorted(cp.Frontier.OwnerSeeds) || !growth.replay(cp.Frontier) {
		return errInvalidFrontier
	}
	s.restoreState(cp.Frontier, growth)
	if cp.SampleSeed != "" {
		s.queue.seed = cp.SampleSeed
	}
	s.discovery = cp.Discovery
	for _, key := range cp.ManifestsSeen {
		s.manifestsSeen[key] = true
	}
	s.robots.rules = rules
	for origin, entry := range cp.Robots {
		s.robots.last[origin] = entry.LastRequest
	}
	p := s.policy
	p.remaining, p.remainingBytes = cp.Remaining, cp.RemainingBytes
	maps.Copy(p.deferred, cp.Deferred)
	p.requests, p.retryAt = cp.Requests, cp.RetryAt
	p.deadline = time.Now().Add(cp.RemainingTime)
	return nil
}

// ChargeRequests counts requests that a site received after the restored
// point. Reading those pages again must not lift the limits of the crawl.
func (s *Scheduler) ChargeRequests(urls []string) (charged int) {
	p := s.policy
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		origin, err := p.check(u, false)
		if err != nil {
			continue
		}
		cost := 1
		if s.config.RespectRobots {
			s.robots.mu.Lock()
			if s.robots.rules[origin] == nil {
				cost = 2 // The site wants robots.txt read again each time.
			}
			s.robots.mu.Unlock()
		}
		p.mu.Lock()
		if n := min(cost, p.remaining, p.perOrigin-p.requests[origin]); n > 0 {
			p.requests[origin] += n
			p.remaining -= n
			if n == cost {
				charged++
			}
		}
		p.mu.Unlock()
	}
	return charged
}
