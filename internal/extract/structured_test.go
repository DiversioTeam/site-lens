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
		{`{"@type":"Unknown"}`, false},
		{`{"@type":["  ",4]}`, false}, {`{"@context":{"value":{"@type":"@id"}}}`, false},
		{`{"@context":"https://schema.org","@graph":[]}`, false},
		{`{"@context":"https://schema.org","@graph":[{},{"@type":["Article","NewsArticle"]}]}`, true},
		{`{"@context":{"Product":"https://schema.org/Product"},"@type":"Product"}`, true},
		{`{"@context":"https://schema.org","@type":"schema:Product"}`, true},
		{`{"@context":{"Product":"https://other.test/Product"},"@type":"Product"}`, false},
		{`[{},{"@context":"https://schema.org","@type":"Product"}]`, true},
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
			invalid := tc.raw == "null" || tc.raw == `"text"`
			if found[IssueCodeStructuredDataMissing] == (tc.typed || invalid) || found[IssueCodeAnswerReadinessWeak] == tc.typed || found[IssueCodeJSONLDInvalid] != invalid {
				t.Fatalf("wrong coverage %v", found)
			}
		})
	}
}

func TestHistoricalJSONLDStats(t *testing.T) {
	records := []seo.JSONLDRecord{{Valid: true, Raw: "null"}, {Valid: true, Raw: `{"@type":"Unknown"}`}}
	if typed, bad := JSONLDStats(records, true); !typed || bad != 0 {
		t.Fatal(typed, bad)
	}
	if typed, bad := JSONLDStats(records, false); typed || bad != 1 {
		t.Fatal(typed, bad)
	}
}
