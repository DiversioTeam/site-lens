package crawl

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const defaultAIReadinessMaxBytes = 512 * 1024

// A proxy can prepend real policy lines to a site's HTML fallback. Some
// error pages omit the html and head tags and start with the document title.
// This diagnostic leaves robots permissions unchanged.
var htmlDocumentLine = regexp.MustCompile(`(?im)(?:^|[\r\n])(?:\x{feff})?[\t ]*<(?:!doctype\s+html|html|head|body|title)(?:[\s>]|$)`)

func guideKind(status int, body []byte) string {
	if status < 200 || status >= 300 {
		return ""
	}
	if status == http.StatusPartialContent || len(body) > defaultAIReadinessMaxBytes {
		return "partial"
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) != -1 {
		return "non_text"
	}
	// Only inspect the start of the guide. A fenced HTML example in
	// Markdown is not a fallback document.
	start := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	for bytes.HasPrefix(start, []byte("<!--")) {
		_, rest, ok := bytes.Cut(start, []byte("-->"))
		if !ok {
			return "empty"
		}
		start = bytes.TrimSpace(rest)
	}
	if len(start) == 0 {
		return "empty"
	}
	if match := htmlDocumentLine.FindIndex(start[:min(256, len(start))]); match != nil && match[0] == 0 {
		return "html"
	}
	return "text"
}

// DefaultAICrawlers lists well-known AI search/retrieval and model-training
// crawlers evaluated against a site's /robots.txt.
var DefaultAICrawlers = []struct {
	UserAgent string
	Role      seo.AICrawlerRole
}{
	{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "ChatGPT-User", Role: seo.AICrawlerRoleUser},
	{UserAgent: "Claude-User", Role: seo.AICrawlerRoleUser},
	{UserAgent: "Perplexity-User", Role: seo.AICrawlerRoleUser},
	{UserAgent: "PerplexityBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "Claude-SearchBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "GPTBot", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "ClaudeBot", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "Google-Extended", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "Applebot-Extended", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "CCBot", Role: seo.AICrawlerRoleTraining},
}

// CheckSiteAIReadiness checks the supplied path without impersonating a
// provider. The optional client supplies a transport for independent checks.
func CheckSiteAIReadiness(ctx context.Context, rawBaseURL string, client *http.Client) (seo.SiteAIReadiness, error) {
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: true}, nil)
	if client != nil {
		s.setAuxTransport(client.Transport)
		if client.Timeout > 0 {
			s.robots.client.Timeout = min(s.robots.client.Timeout, client.Timeout)
			s.aux.Transport.(*policyTransport).timeout = min(defaultSitemapFetchTimeout, client.Timeout)
		}
		s.robots.client.CheckRedirect = client.CheckRedirect
		s.aux.CheckRedirect = client.CheckRedirect
	}
	return s.CheckSiteAIReadiness(ctx, rawBaseURL)
}

// CheckSiteAIReadiness reuses the scheduler's policy evidence and remaining
// run budget. Failed retrieval is unknown for every simulated provider.
func (s *Scheduler) CheckSiteAIReadiness(ctx context.Context, rawBaseURL string) (seo.SiteAIReadiness, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.policy.checkURL(rawBaseURL, true); err != nil {
		return seo.SiteAIReadiness{}, err
	}
	origin, robotsURL, _, _ := robotsRequestParts(rawBaseURL)
	rules, target := s.robots.rulesFor(ctx, rawBaseURL)
	if err := ctx.Err(); err != nil {
		return seo.SiteAIReadiness{}, err
	}
	s.rememberPrivateAccess(rawBaseURL)
	policies := crawlerPolicies(rules, target, false)
	llmsURL := origin + "/llms.txt"
	phase(ctx, "Reading the optional guide at /llms.txt", 0)
	status, kind, size := fetchGuide(ctx, s.aux, llmsURL, s.robots.defaultUserAgent())
	if ctx.Err() != nil {
		return seo.SiteAIReadiness{}, ctx.Err()
	}
	return seo.SiteAIReadiness{
		BaseURL: origin, RobotsURL: robotsURL, RobotsStatus: rules.status, RobotsHasHTML: rules.hasHTML,
		LLMSTxtURL: llmsURL, LLMSTxtStatus: status, LLMSTxtBytes: size, LLMSTxtKind: kind,
		Crawlers: policies, CheckedAt: rules.fetchedAt.UTC().Format(time.RFC3339),
	}, nil
}

// Standalone checks cover AI crawlers. A crawl also checks web search.
func crawlerPolicies(rules *robotsRules, target string, web bool) []seo.AICrawlerPolicy {
	policies := make([]seo.AICrawlerPolicy, 0, len(DefaultAICrawlers)+2)
	for _, bot := range DefaultAICrawlers {
		policies = append(policies, seo.AICrawlerPolicy{UserAgent: bot.UserAgent, Role: bot.Role})
	}
	if web {
		for _, agent := range []string{"Googlebot", "bingbot"} {
			policies = append(policies, seo.AICrawlerPolicy{UserAgent: agent, Role: seo.CrawlerRoleWeb})
		}
	}
	safeTarget := redactedTarget(target)
	rules = simulationRules(rules, target)
	failure := rules.simulationFailure()
	for i := range policies {
		p := &policies[i]
		p.Target = safeTarget
		if failure != "" {
			p.Unknown, p.Reason = true, failure
			continue
		}
		allowed, matched := rules.decision(target, p.UserAgent)
		p.Allowed, p.MatchedRule = allowed, redactedRule(matched, target)
		p.Named = rules.selectRules(p.UserAgent).named
		switch {
		case rules.allowAll:
			p.Reason = "missing"
		case matched == "":
			p.Reason = "no_matching_rule"
		case allowed:
			p.Reason = "allow"
		default:
			p.Reason = "disallow"
		}
	}
	return policies
}

// Remember decisions only for requests that lose information on disk.
// The raw target never enters the map or a checkpoint.
func (s *Scheduler) rememberPrivateAccess(raw string) {
	safe := normalize.RedactURL(raw)
	if safe == raw {
		return
	}
	s.robots.mu.Lock()
	defer s.robots.mu.Unlock()
	origin, _, _, _ := robotsRequestParts(raw)
	if s.robots.rules[origin] == nil {
		return
	}
	if s.privateAccess == nil {
		s.privateAccess = make(map[string][]seo.AICrawlerPolicy)
	}
	if _, seen := s.privateAccess[safe]; !seen {
		s.privateAccess[safe] = s.pageAccess(raw)
	}
}

// Caller holds the robots lock. Saved addresses retain the request spelling,
// except for private values. After a resume those decisions stay unknown.
func (s *Scheduler) pageAccess(raw string) []seo.AICrawlerPolicy {
	if policies := s.privateAccess[raw]; policies != nil {
		return policies
	}
	origin, _, target, _ := robotsRequestParts(raw)
	return crawlerPolicies(s.robots.rules[origin], target, true)
}

// CountPageAccess checks the starting response, and each address in via that
// forwards to it, independently of the saved
// page count. Any allowed copy makes the page available. A refusal is
// conclusive only when all addresses are known to be blocked.
func (s *Scheduler) CountPageAccess(check *seo.SiteAIReadiness, start string, pages [][]string, via ...string) {
	s.robots.mu.Lock()
	defer s.robots.mu.Unlock()
	check.Crawlers = slices.Clone(s.pageAccess(start))
	for _, address := range slices.Concat(s.seedVia, via) {
		// A crawler that may not open one of them never learns where it leads.
		for i, d := range s.pageAccess(address) {
			if d.Blocked() && !check.Crawlers[i].Blocked() {
				check.Crawlers[i] = d
			}
		}
	}
	for i := range check.Crawlers {
		p := &check.Crawlers[i]
		p.StartBlocked = p.Blocked()
		p.Pages = len(pages)
	}
	for _, group := range pages {
		best := slices.Clone(s.pageAccess(group[0]))
		for _, page := range group[1:] {
			for i, d := range s.pageAccess(page) {
				if d.Allowed || d.Unknown && !best[i].Allowed {
					best[i] = d
				} else if best[i].Blocked() {
					best[i].Named = best[i].Named && d.Named
				}
			}
		}
		for i, decision := range best {
			switch {
			case decision.Unknown:
				check.Crawlers[i].UnknownPages++
			case !decision.Allowed:
				// Every block must be named. One wildcard block may be an accident.
				p := &check.Crawlers[i]
				p.Named = decision.Named && (p.Named || p.BlockedPages == 0 && !p.StartBlocked)
				p.BlockedPages++
			}
		}
	}
}

func redactedTarget(target string) string {
	if path, _, query := strings.Cut(target, "?"); query {
		return normalize.RedactURL(path) + "?[redacted]"
	}
	return normalize.RedactURL(target)
}

// A wildcard can span the query delimiter, including when it is absent
// from the rule itself. Never export an ambiguous suffix from such a match.
func redactedRule(rule, target string) string {
	rule = redactedTarget(rule)
	if strings.Contains(target, "?") {
		if prefix, suffix, wildcard := strings.Cut(rule, "*"); wildcard && suffix != "" {
			rule = prefix + "*[redacted]"
		}
	}
	if len(rule) > 1024 {
		rule = rule[:1024] + "[truncated]"
	}
	return rule
}

func fetchGuide(ctx context.Context, client *http.Client, targetURL, userAgent string) (int, string, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, "", 0
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/plain,text/markdown,*/*;q=0.8")

	c := *client
	first := 0
	wrongTarget := false
	c.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if first == 0 {
			first = next.Response.StatusCode
		}
		if !strings.HasSuffix(next.URL.Path, "/llms.txt") {
			wrongTarget = true
			return http.ErrUseLastResponse
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(next, via)
		}
		if len(via) >= 10 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return first, "", 0
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if first == 0 {
		first = status
	}
	if wrongTarget || status == 404 || status == 410 {
		return first, "empty", 0
	}
	if status < 200 || status >= 300 {
		return first, "", 0
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultAIReadinessMaxBytes+1))
	if err != nil {
		return first, "partial", 0
	}
	kind := guideKind(status, body)
	media, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if strings.EqualFold(media, "text/html") || strings.EqualFold(media, "application/xhtml+xml") {
		kind = "html"
	}
	return first, kind, len(bytes.TrimSpace(body[:min(len(body), defaultAIReadinessMaxBytes)]))
}
