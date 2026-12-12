package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestProviderSummaryBoundedAndEscaped(t *testing.T) {
	var s seo.ProviderPolicySnapshot
	s.ReviewRecommended = true
	for range 60 {
		s.Decisions = append(s.Decisions, seo.ProviderDecision{URL: "https://example.test/", Verdict: "review", State: "unknown"})
	}
	s.Decisions = append(s.Decisions, seo.ProviderDecision{URL: "https://example.test/article/", MatchedRule: "<script>leak()</script>", Source: "javascript:alert(1)", Verdict: "unexpected_denial"})
	h := string(ProviderPolicyHTML(&s))
	md := ProviderPolicyMarkdown(&s)
	for _, text := range []string{h, md} {
		for _, needle := range []string{"1 additional decisions", "unexpected_denial", "Recheck provider guidance", "60 unknown"} {
			if !strings.Contains(text, needle) {
				t.Errorf("missing %q", needle)
			}
		}
		if strings.Contains(text, "<script>") || strings.Contains(text, "javascript:") {
			t.Error("unsafe policy report")
		}
	}
}
