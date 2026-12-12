package seo

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// Version dates the interpretation rules as well as the registry. New
// interpretations need a new version even if none of the tokens changed.
const (
	ProviderRegistryVersion  = "2026-12-11.1"
	ProviderRegistryVerified = "2026-12-11"
	ProviderRegistryReview   = "2027-01-11"
	BingTransitionOpens      = "2026-12-15"
	BingPreferencesBegin     = "2027-02-01"
	BingLegacyEnds           = "2027-03-01"
	BingTransitionEnds       = "2027-09-30"
	SharedTrainingToken      = "__usage_ai-training"
)

// ProviderRegistry returns a fresh copy. Supplemental controls document
// precedence and lifecycle, without inventing additional request agents.
func ProviderRegistry() []ProviderDefinition {
	const (
		openai     = "https://developers.openai.com/api/docs/bots"
		claude     = "https://support.claude.com/en/articles/8896518-does-anthropic-crawl-data-from-the-web-and-how-can-site-owners-block-the-crawler"
		perplexity = "https://docs.perplexity.ai/docs/resources/perplexity-crawlers"
		google     = "https://developers.google.com/search/docs/fundamentals/gen-ai-controls"
		apple      = "https://support.apple.com/en-us/119829"
		bing       = "https://blogs.bing.com/search/2026/10/your-content-your-choice-clearer-preferences-for-training-and-grounding/"
	)
	var out []ProviderDefinition
	add := func(product, purpose, token, kind, source, precedence string) {
		out = append(out, ProviderDefinition{Product: product, Purpose: purpose, Token: token, Type: kind, Source: source, Precedence: precedence, Status: "published"})
	}
	request := func(product, purpose, token, source string) {
		add(product, purpose, token, "request_agent", source, "Exact product groups precede wildcard rules.")
	}
	request("chatgpt", "search", "OAI-SearchBot", openai)
	request("chatgpt", "training", "GPTBot", openai)
	add("chatgpt", "user", "ChatGPT-User", "request_agent", openai, "User actions may fall outside robots conventions.")
	request("claude", "search", "Claude-SearchBot", claude)
	request("claude", "training", "ClaudeBot", claude)
	request("claude", "user", "Claude-User", claude)
	request("perplexity", "search", "PerplexityBot", perplexity)
	request("perplexity", "user", "Perplexity-User", perplexity)
	request("common_crawl", "dataset", "CCBot", "https://commoncrawl.org/ccbot")
	add("apple", "search", "Applebot", "request_agent", apple, "Applebot groups take precedence over Googlebot fallback.")
	add("apple", "training", "Applebot-Extended", "policy_token", apple, "A training choice independent of Apple search.")
	add("google_search", "search", "Googlebot", "request_agent", google, "Robots access and effective Googlebot index directives.")
	add("google_search", "grounding", "Googlebot", "request_agent", google, "Search controls, snippet restrictions and Search Console inclusion.")
	for _, purpose := range []string{"training", "grounding"} {
		add("google_extended", purpose, "Google-Extended", "policy_token", google, "The provider token precedes the proposed shared training preference.")
	}
	add("bing", "search", "Bingbot", "request_agent", "https://www.bing.com/webmasters/help/bing-webmaster-guidelines-30fba23a", "Robots access and Bingbot index directives.")
	add("bing", "training", "Bingbot", "request_agent", bing, "Page preference before shared policy, subject to the transition date.")
	add("bing", "grounding", "Bingbot", "request_agent", bing, "Page grounding control and temporary transition preference.")
	return append(out,
		ProviderDefinition{Product: "google_search", Purpose: "grounding", Token: "google_search_console", Type: "owner_control", Status: "published", Source: "https://support.google.com/webmasters/answer/16908024?hl=en", Precedence: "Most specific observation or explicitly inherited parent."},
		ProviderDefinition{Product: "shared", Purpose: "training", Token: SharedTrainingToken, Type: "shared_preference", Status: "experimental", Source: "https://datatracker.ietf.org/doc/html/draft-kelley-aipref-training-preference-signal-01", Precedence: "Only named groups apply. Never infer a preference from wildcard."},
		ProviderDefinition{Product: "google_extended", Purpose: "training", Token: SharedTrainingToken, Type: "shared_preference", Status: "planned", Source: "https://developers.google.com/search/blog/2026/10/ai-training-control", Precedence: "Preview only, when Google-Extended has no explicit preference."},
		ProviderDefinition{Product: "bing", Purpose: "training", Token: SharedTrainingToken, Type: "shared_preference", Status: "planned", Source: bing, Effective: BingPreferencesBegin, Precedence: "Page-level AI training overrides the site preference."},
		ProviderDefinition{Product: "bing", Purpose: "grounding", Token: "bing_webmaster_tools", Type: "owner_control", Status: "planned", Source: bing, Effective: BingTransitionOpens, Retired: BingTransitionEnds, Precedence: "Temporary for eligible pages until a new page setting is recrawled or the transition ends."},
		ProviderDefinition{Product: "bing", Purpose: "training,grounding", Token: "noarchive,nocache", Type: "legacy", Status: "published", Source: "https://blogs.bing.com/webmaster/2023/9/Announcing-new-options-for-webmasters-to-control-usage-of-their-content-in-Bing-Chat/", Effective: "2023-09-22", Retired: BingLegacyEnds, Precedence: "Nocache limits use to metadata. New controls supersede legacy preferences."},
	)
}

func ProviderRegistryHash(registry []ProviderDefinition) string {
	b, _ := json.Marshal(registry)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
