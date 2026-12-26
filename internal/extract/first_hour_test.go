package extract

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func catalogTable() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Rule version `%s`\n\n| Code | Category | Severity | Check |\n|---|---|---|---|\n", DefaultIssueRuleVersion)
	for _, d := range IssueRuleDefinitions() {
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", d.Code, d.Category, d.Severity, d.Title)
	}
	return b.String()
}
func TestCurrentCatalog(t *testing.T) {
	raw, err := os.ReadFile("../../docs/extraction-issue-rules.md")
	if err != nil || !strings.Contains(string(raw), catalogTable()+"\n### Check a successful response") {
		t.Errorf("update the catalog\n%s", catalogTable())
	}
}

func TestSchemaTypes(t *testing.T) {
	for body, want := range map[string]bool{
		`<div vocab="https://schema.org/"><span typeof="Article"></span></div>`:    true,
		`<meta itemscope itemtype="https://schema.org/Article">`:                   true,
		`<div typeof="schema:Article"></div>`:                                      true,
		`<div prefix="schema: https://other.test/" typeof="schema:Article"></div>`: false,
		`<div itemtype="https://schema.org.other.test/Article"></div>`:             false,
	} {
		page, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil || page.Indexing.Markup.SchemaOrg != want {
			t.Error(body, err)
		}
	}
}
