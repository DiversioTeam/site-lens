package crawl

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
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
	policies := make([]seo.AICrawlerPolicy, 0, len(DefaultAICrawlers))
	for _, bot := range DefaultAICrawlers {
		allowed, matched := rules.decision(target, bot.UserAgent)
		reason := rules.simulationFailure()
		switch {
		case reason != "":
		case rules.allowAll:
			reason = "missing"
		case matched == "":
			reason = "no_matching_rule"
		case allowed:
			reason = "allow"
		default:
			reason = "disallow"
		}
		policies = append(policies, seo.AICrawlerPolicy{
			UserAgent: bot.UserAgent, Role: bot.Role, Allowed: allowed,
			Unknown: rules.simulationFailure() != "", Reason: reason, Target: redactedTarget(target), MatchedRule: redactedRule(matched, target),
		})
	}
	llmsURL := origin + "/llms.txt"
	status, body, err := fetchPlainResource(ctx, s.aux, llmsURL, s.robots.defaultUserAgent())
	if ctx.Err() != nil {
		return seo.SiteAIReadiness{}, ctx.Err()
	}
	size := 0
	kind := ""
	if err != nil {
		status = 0
	} else if status >= 200 && status < 300 {
		kind = guideKind(status, body)
		size = len(bytes.TrimSpace(body[:min(len(body), defaultAIReadinessMaxBytes)]))
	}
	return seo.SiteAIReadiness{
		BaseURL: origin, RobotsURL: robotsURL, RobotsStatus: rules.status, RobotsHasHTML: rules.hasHTML,
		LLMSTxtURL: llmsURL, LLMSTxtStatus: status, LLMSTxtBytes: size, LLMSTxtKind: kind,
		Crawlers: policies, CheckedAt: rules.fetchedAt.UTC().Format(time.RFC3339),
	}, nil
}

// CountPageAccess reuses the last robots observation for each saved origin.
func (s *Scheduler) CountPageAccess(check *seo.SiteAIReadiness, seed string, pages []string) {
	if len(pages) == 0 {
		return
	}
	start, _ := normalize.Normalize(seed)
	for _, agent := range []string{"Googlebot", "bingbot"} {
		check.Crawlers = append(check.Crawlers, seo.AICrawlerPolicy{UserAgent: agent, Role: seo.CrawlerRoleWeb, Unknown: true})
	}
	s.robots.mu.Lock()
	defer s.robots.mu.Unlock()
	for _, page := range pages {
		origin, _, target, ok := robotsRequestParts(page)
		rules := s.robots.rules[origin]
		for i := range check.Crawlers {
			p := &check.Crawlers[i]
			p.Pages++
			if !ok || rules == nil || rules.simulationFailure() != "" {
				p.UnknownPages++
				continue
			}
			allowed, matched := rules.decision(target, p.UserAgent)
			if !allowed {
				p.BlockedPages++
			}
			if page == start {
				p.StartBlocked = !allowed
				if p.Role == seo.CrawlerRoleWeb {
					p.Unknown = false
					p.Allowed = allowed
					p.Target = redactedTarget(target)
					p.MatchedRule = redactedRule(matched, target)
				}
			}
		}
	}
}

func redactedTarget(target string) string {
	if path, _, query := strings.Cut(target, "?"); query {
		return path + "?[redacted]"
	}
	return target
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

func fetchPlainResource(ctx context.Context, client *http.Client, targetURL, userAgent string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/plain,text/markdown,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultAIReadinessMaxBytes+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}
