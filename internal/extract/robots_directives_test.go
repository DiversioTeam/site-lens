package extract

import (
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGenericRobotsDirectives(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		want   RobotsDirectives
	}{
		{"restrictive wins", []string{"NOINDEX, follow", "index, Max-Snippet: 0", "max-snippet:50"}, RobotsDirectives{"noindex", "max-snippet:0"}},
		{"none", []string{"none"}, RobotsDirectives{NoIndex: "none"}},
		{"image none", []string{"max-image-preview: none, max-video-preview:0, max-snippet:-1"}, RobotsDirectives{}},
		{"agent applies to list", []string{"Googlebot: noindex, nosnippet", "OtherBot: all, none"}, RobotsDirectives{}},
		{"agent applies to one field", []string{"otherbot: noindex, nosnippet", "index; NoSnippet"}, RobotsDirectives{NoSnippet: "nosnippet"}},
		{"agent after generic", []string{"noindex, otherbot: nosnippet"}, RobotsDirectives{NoIndex: "noindex"}},
		{"named max snippet", []string{"googlebot: max-snippet:0, none"}, RobotsDirectives{}},
		{"date with colon", []string{"unavailable_after: 25 Jun 2027 15:00:00 PST, noindex"}, RobotsDirectives{NoIndex: "noindex"}},
		{"similar spelling", []string{"noimageindex, nosnippets, max-snippet:100, max-snippet:00x"}, RobotsDirectives{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseRobotsDirectives(tc.values...); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCombinedMetaAndHeaderEvidence(t *testing.T) {
	page := completeIssuePage(1, "https://example.org/", "Product guide", "A detailed overview of this product.")
	page.RobotsHeader = ParseRobotsDirectives("noindex, max-snippet:0")
	page.RobotsMeta = "index"
	page.MetaTags = []seo.MetaTag{
		{Name: "robots", Content: "index"},
		{Name: "Googlebot", Content: "noindex"},
		{Name: " ROBOTS ", Content: "none, nosnippet"},
	}
	got := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	if !slices.Equal(issueCodes(got), []string{IssueCodeNoindexRobotsMeta, IssueCodeNoSnippet}) ||
		got[0].Details != "robots_meta=none x_robots_tag=noindex" || got[1].Details != "robots_meta=nosnippet x_robots_tag=max-snippet:0" {
		t.Fatalf("expected one finding per restriction, each with both sources: %+v", got)
	}

	// The old scalar still supports positive evidence with no repeated tags.
	page.MetaTags = nil
	page.RobotsHeader = RobotsDirectives{}
	page.RobotsMeta = "none"
	if got := NewIssueRuleEngine().AnalyzePages([]IssuePage{page}); !slices.Equal(issueCodes(got), []string{IssueCodeNoindexRobotsMeta}) {
		t.Fatalf("missing scalar evidence: %+v", got)
	}
}
