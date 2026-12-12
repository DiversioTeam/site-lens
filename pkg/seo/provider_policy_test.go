package seo

import (
	"fmt"
	"testing"
)

func TestProviderPolicyValidation(t *testing.T) {
	const site = "https://example.test"
	ok := ProviderIntent{Prefix: site, Product: "chatgpt", Purpose: "search", Intent: "wanted"}
	alias := ok
	alias.Prefix = "https://EXAMPLE.test:443/"
	for _, cfg := range []ProviderPolicyConfig{
		{PreviewDate: "2027-02-29"},
		{Intents: []ProviderIntent{ok, alias}},
		{Intents: []ProviderIntent{{Prefix: site, Product: "unknown", Purpose: "grounding", Intent: "wanted"}}},
		{Controls: []OwnerControl{{Prefix: site, Source: "google_search_console", Value: "inherit", ObservedAt: "yesterday"}}},
		{Controls: []OwnerControl{{Prefix: site, Source: "bing_webmaster_tools", Value: "allow", ObservedAt: "2027-10-01"}}},
		{Controls: []OwnerControl{{Prefix: site + "?token=hidden", Source: "google_search_console", Value: "include", ObservedAt: "2026-12-10"}}},
		{PriorityURLs: []string{"https://name:password@example.test/"}},
		{PriorityURLs: []string{"https://example.test:99999/"}},
		{PriorityURLs: []string{"/path"}},
	} {
		if cfg.Validate() == nil {
			t.Errorf("accepted invalid input %+v", cfg)
		}
	}
	cfg := ProviderPolicyConfig{PriorityURLs: []string{site}, Intents: []ProviderIntent{ok}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	combined := []string{site + "/#here", site + ":443/"}
	for i := 1; i < MaxProviderPriorityURLs; i++ {
		combined = append(combined, fmt.Sprintf("%s/path/%d", site, i))
	}
	if err := cfg.ValidateTargets(combined); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateTargets(append(combined, site+"/over-limit")); err == nil {
		t.Fatal("combined priority cap not enforced")
	}
}
