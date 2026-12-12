package seo

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxProviderPriorityURLs keeps the per-product cross product bounded.
const MaxProviderPriorityURLs = 250

// ProviderPolicyConfig is owner input. Priority URLs are evaluated against
// existing crawl evidence. Listing a URL does not schedule a request.
type ProviderPolicyConfig struct {
	PriorityURLs []string         `json:"priority_urls,omitempty"`
	PreviewDate  string           `json:"preview_date,omitempty"`
	Intents      []ProviderIntent `json:"intents,omitempty"`
	Controls     []OwnerControl   `json:"controls,omitempty"`
}

type ProviderIntent struct {
	Prefix  string `json:"prefix"`
	Product string `json:"product"`
	Purpose string `json:"purpose"`
	Intent  string `json:"intent"`
}

type OwnerControl struct {
	Prefix     string `json:"prefix"`
	Source     string `json:"source"`
	Value      string `json:"value"`
	ObservedAt string `json:"observed_at"`
}

type ProviderDefinition struct {
	Product    string `json:"product"`
	Purpose    string `json:"purpose"`
	Token      string `json:"token"`
	Type       string `json:"type"`
	Source     string `json:"source"`
	Precedence string `json:"precedence"`
	Status     string `json:"status"`
	Effective  string `json:"effective,omitempty"`
	Retired    string `json:"retired,omitempty"`
}

type ProviderDecision struct {
	IntentPrefix   string        `json:"intent_prefix,omitempty"`
	OwnerInherited bool          `json:"owner_inherited,omitempty"`
	OwnerFreshness string        `json:"owner_freshness,omitempty"`
	RobotsState    string        `json:"robots_state"`
	RegistryType   string        `json:"registry_type"`
	Index          string        `json:"index,omitempty"`
	Preview        string        `json:"snippet,omitempty"`
	PagePreference string        `json:"page_preference,omitempty"`
	URL            string        `json:"url"`
	Product        string        `json:"product"`
	Purpose        string        `json:"purpose"`
	Token          string        `json:"token"`
	Source         string        `json:"source"`
	RobotsStatus   int           `json:"robots_status"`
	CheckedAt      string        `json:"checked_at,omitempty"`
	MatchedRule    string        `json:"matched_rule,omitempty"`
	SharedRule     string        `json:"shared_rule,omitempty"`
	Owner          *OwnerControl `json:"owner,omitempty"`
	State          string        `json:"state"`
	Intent         string        `json:"intent"`
	Verdict        string        `json:"verdict"`
	Reason         string        `json:"reason"`
	PreviewState   string        `json:"preview_state,omitempty"`
	PreviewVerdict string        `json:"preview_verdict,omitempty"`
	PreviewReason  string        `json:"preview_reason,omitempty"`
}

type ProviderPolicySnapshot struct {
	RegistryVersion   string               `json:"registry_version"`
	RegistryHash      string               `json:"registry_hash"`
	AsOf              string               `json:"as_of"`
	PreviewDate       string               `json:"preview_date,omitempty"`
	Verified          string               `json:"verified"`
	ReviewDue         string               `json:"review_due"`
	ReviewRecommended bool                 `json:"review_recommended"`
	Registry          []ProviderDefinition `json:"registry"`
	Decisions         []ProviderDecision   `json:"decisions"`
}

func (c ProviderPolicyConfig) Validate() error {
	if len(c.Intents) > MaxProviderPriorityURLs || len(c.Controls) > MaxProviderPriorityURLs {
		return fmt.Errorf("provider_policy accepts at most %d intents and %d controls", MaxProviderPriorityURLs, MaxProviderPriorityURLs)
	}
	if err := c.ValidateTargets(nil); err != nil {
		return err
	}
	if c.PreviewDate != "" {
		if _, err := time.Parse(time.DateOnly, c.PreviewDate); err != nil {
			return fmt.Errorf("provider_policy.preview_date must be YYYY-MM-DD")
		}
	}
	known := make(map[string]bool)
	for _, def := range ProviderRegistry() {
		if def.Type == "request_agent" || def.Type == "policy_token" {
			known[def.Product+"/"+def.Purpose] = true
		}
	}
	seen := make(map[string]bool)
	for _, intent := range c.Intents {
		key := intent.Product + "/" + intent.Purpose
		family := key + " " + policyURLKey(intent.Prefix, true)
		if !known[key] || seen[family] {
			return fmt.Errorf("unknown or duplicate provider_policy product, purpose and prefix")
		}
		seen[family] = true
		if policyURLKey(intent.Prefix, true) == "" ||
			(intent.Intent != "wanted" && intent.Intent != "excluded" && intent.Intent != "unspecified") {
			return fmt.Errorf("invalid provider_policy intent")
		}
	}
	for _, control := range c.Controls {
		key := control.Source + " " + policyURLKey(control.Prefix, true)
		if seen[key] {
			return fmt.Errorf("duplicate provider_policy control")
		}
		seen[key] = true
		switch control.Source {
		case "google_search_console":
			if control.Value != "include" && control.Value != "exclude" && control.Value != "inherit" {
				return fmt.Errorf("invalid Search Console control")
			}
		case "bing_webmaster_tools":
			if control.Value != "allow" && control.Value != "disallow" && control.Value != "disallowextended" && control.Value != "recrawled" {
				return fmt.Errorf("invalid Bing transition control")
			}
			if control.ObservedAt < BingTransitionOpens || control.ObservedAt >= BingTransitionEnds {
				return fmt.Errorf("Bing transition control outside effective window")
			}
		default:
			return fmt.Errorf("unknown provider_policy control source")
		}
		_, err := time.Parse(time.DateOnly, control.ObservedAt)
		if err != nil || policyURLKey(control.Prefix, true) == "" {
			return fmt.Errorf("invalid provider_policy control date or prefix")
		}
	}
	return nil
}

// ValidateTargets checks the combined seed, inventory and configured targets
// before HTTP or loading a run's saved pages. Fragments from crawl inputs are
// ignored because they are never part of the HTTP request.
func (c ProviderPolicyConfig) ValidateTargets(urls []string) error {
	seen := make(map[string]bool)
	for i, group := range [][]string{c.PriorityURLs, urls} {
		for _, raw := range group {
			if i == 1 {
				raw, _, _ = strings.Cut(raw, "#")
			}
			key := policyURLKey(raw, false)
			if key == "" {
				return fmt.Errorf("provider_policy requires absolute HTTP(S) URLs up to 8192 bytes without credentials or fragments")
			}
			seen[key] = true
			if len(seen) > MaxProviderPriorityURLs {
				return fmt.Errorf("provider_policy accepts at most %d distinct URLs including seed and priority inventory", MaxProviderPriorityURLs)
			}
		}
	}
	return nil
}

func policyURLKey(raw string, prefix bool) string {
	if len(raw) > 8192 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.Contains(u.Hostname(), "%") || strings.Contains(raw, "#") || (prefix && strings.Contains(raw, "?")) {
		return ""
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return ""
		}
		if u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
			port = ""
		}
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if prefix {
		path = strings.TrimSuffix(path, "/")
	}
	if u.RawQuery != "" || u.ForceQuery {
		path += "?" + u.RawQuery
	}
	return u.Scheme + " " + strings.ToLower(u.Hostname()) + " " + port + " " + path
}
