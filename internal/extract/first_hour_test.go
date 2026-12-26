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

func TestDisplayWidthAndWordBoundaries(t *testing.T) {
	for lang, body := range map[string]string{"ko": "한글로 쓴 안내입니다", "zh": "图书馆使用指南", "ja": "図書館の使い方", "th": "ห้องสมุด"} {
		if DetectLocale(body, lang).Segmentation == "whitespace" {
			t.Errorf("%s counted", lang)
		}
	}
	for raw, want := range map[string]int{"図書館の使い方": 14, "한글": 4, "ＡB": 3, "a  b": 3, "e\u0301": 1} {
		if got := normalizedTextLength(raw); got != want {
			t.Errorf("%s = %d want %d", raw, got, want)
		}
	}
}
