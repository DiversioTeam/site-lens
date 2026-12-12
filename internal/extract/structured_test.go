package extract

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestTypedNodeCoverage(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		typed bool
	}{
		{`{}`, false}, {`null`, false}, {`"text"`, false}, {`[]`, false},
		{`{"@type":["  ",4]}`, false}, {`{"@context":{"value":{"@type":"@id"}}}`, false},
		{`{"@context":"https://schema.org","@graph":[]}`, false},
		{`{"@graph":[{},{"@type":["Article","NewsArticle"]}]}`, true},
		{`[{},{"@type":"Product"}]`, true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			p := completeIssuePage(1, "https://example.org/", "Example page title", "Example page description for a test.")
			p.JSONLD = []seo.JSONLDRecord{{Raw: tc.raw, Valid: true}}
			p.WordCount = 310
			p.H2, p.H3 = nil, nil
			if HasTypedJSONLD(p.JSONLD) != tc.typed {
				t.Fatal("unexpected typed node detection")
			}
			issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{p})
			found := map[string]bool{}
			for _, i := range issues {
				found[i.Code] = true
			}
			if found[IssueCodeStructuredDataMissing] == tc.typed || found[IssueCodeAnswerReadinessWeak] == tc.typed || found[IssueCodeJSONLDInvalid] {
				t.Fatalf("wrong coverage %v", found)
			}
		})
	}
}
