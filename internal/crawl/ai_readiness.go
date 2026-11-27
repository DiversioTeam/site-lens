package crawl

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const defaultAIReadinessMaxBytes = 512 * 1024

// DefaultAICrawlers lists well-known AI search/retrieval and model-training
// crawlers evaluated against a site's /robots.txt.
var DefaultAICrawlers = []struct {
	UserAgent string
	Role      seo.AICrawlerRole
}{
	{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "ChatGPT-User", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "PerplexityBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "Claude-SearchBot", Role: seo.AICrawlerRoleSearch},
	{UserAgent: "GPTBot", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "ClaudeBot", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "Google-Extended", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "Applebot-Extended", Role: seo.AICrawlerRoleTraining},
	{UserAgent: "CCBot", Role: seo.AICrawlerRoleTraining},
}

// CheckSiteAIReadiness fetches /robots.txt and /llms.txt for the target site
// origin and deterministically evaluates whether common AI search and training
// crawlers are allowed to crawl "/".
//
// It keeps crawl/storage boundaries intact: callers choose whether to persist
// the returned seo.SiteAIReadiness snapshot or pass it to extract's rule engine.
func CheckSiteAIReadiness(ctx context.Context, rawBaseURL string, client *http.Client) (seo.SiteAIReadiness, error) {
	origin, robotsURL, _, ok := robotsRequestParts(rawBaseURL)
	if !ok {
		return seo.SiteAIReadiness{}, fmt.Errorf("invalid base URL %q", rawBaseURL)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = &http.Client{Timeout: defaultRobotsFetchTimeout}
	}

	llmsURL := origin + "/llms.txt"
	now := time.Now().UTC()

	robotsStatus, robotsBody, _ := fetchPlainResource(ctx, client, robotsURL, defaultUserAgent)
	var parsedRules *robotsRules
	if robotsStatus >= http.StatusOK && robotsStatus < http.StatusMultipleChoices {
		parsedRules = parseRobotsTxt(robotsBody, now)
	} else {
		parsedRules = newAllowAllRobotsRules(now)
	}

	policies := make([]seo.AICrawlerPolicy, 0, len(DefaultAICrawlers))
	for _, bot := range DefaultAICrawlers {
		policies = append(policies, seo.AICrawlerPolicy{
			UserAgent: bot.UserAgent,
			Role:      bot.Role,
			Allowed:   parsedRules.isAllowed("/", bot.UserAgent),
		})
	}

	llmsStatus, llmsBody, _ := fetchPlainResource(ctx, client, llmsURL, defaultUserAgent)
	llmsBytes := 0
	if llmsStatus >= http.StatusOK && llmsStatus < http.StatusMultipleChoices {
		llmsBytes = len(strings.TrimSpace(string(llmsBody)))
	}

	parsedOrigin, _ := url.Parse(origin)
	baseURL := origin
	if parsedOrigin != nil {
		baseURL = parsedOrigin.String()
	}

	return seo.SiteAIReadiness{
		BaseURL:       baseURL,
		RobotsURL:     robotsURL,
		RobotsStatus:  robotsStatus,
		LLMSTxtURL:    llmsURL,
		LLMSTxtStatus: llmsStatus,
		LLMSTxtBytes:  llmsBytes,
		Crawlers:      policies,
		CheckedAt:     now.Format(time.RFC3339),
	}, nil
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

	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultAIReadinessMaxBytes))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}
