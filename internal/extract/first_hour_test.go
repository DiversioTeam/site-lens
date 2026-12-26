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

func TestSpokenHeadings(t *testing.T) {
	body := `<h1 aria-hidden="true">Ignore</h1><h1><a href="/"><img alt="Site"></a><span hidden>Secret</span><span style="display: none">Hidden</span></h1>
<h3 aria-label="Jump">Other</h3><h1 aria-labelledby="a b">Fallback</h1><p id="a">One</p><span id="b"><img alt="Two"></span>
<h2 aria-labelledby="a b"></h2><h1><img src="empty"></h1><a href="/go" aria-labelledby="b"></a><button><span aria-label="Go"></span></button>`
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
	if err != nil || p.H1 != "Site" || p.H1Count != 2 || fmt.Sprint(p.H2) != "[One Two]" || fmt.Sprint(p.H3) != "[Jump]" || fmt.Sprint(p.Accessibility.HeadingLevelSkips) != "[h1->h3]" || p.Accessibility.UnlabelledLinksCount != 0 || p.Accessibility.Controls.UnnamedButtons != 0 {
		t.Error(err, p.H1, p.H1Count, p.H2, p.H3, p.Accessibility)
	}
}

func TestNoindexPeers(t *testing.T) {
	a := completeIssuePage(1, "https://site.test/", "Short", "Short")
	b := a
	b.URL += "private"
	b.RobotsHeader = ParseRobotsDirectives("noindex")
	b.H1 = ""
	b.CanonicalURL = ""
	b.JSONLD = nil
	b.OGTags = nil
	b.TwitterTags = nil
	for _, pages := range [][]IssuePage{{a, b}, {b}} {
		var flagged []string
		for _, i := range NewIssueRuleEngine().AnalyzePages(pages) {
			if i.Code == "duplicate_title" || i.Code == "duplicate_meta_description" {
				t.Error(i.Code)
			}
			if i.URL == b.URL {
				flagged = append(flagged, i.Code)
			}
		}
		if fmt.Sprint(flagged) != "[missing_h1 x_robots_noindex]" {
			t.Error(flagged)
		}
	}
}
func TestBoundExamples(t *testing.T) {
	var body strings.Builder
	for i := range 205 {
		fmt.Fprintf(&body, "<a href='/%d'>page</a>", i)
	}
	page, _ := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body.String()+"<main><h1>A</h1><h3>B</h3><h5>C</h5></main><label><input><span><button>Help</button></span></label>"))
	a := page.Accessibility
	if len(a.LinkElements) != 200 || len(page.Links) != 205 {
		t.Error(len(a.LinkElements))
	}
	if len(a.Elements[IssueCodeMultipleH1])+len(a.Elements[IssueCodeMultipleMainLandmarks]) != 0 || !strings.Contains(fmt.Sprint(a.Elements[IssueCodeHeadingLevelSkip]), "h5") {
		t.Error(a.Elements)
	}
	if a.Controls.UnlabelledFields != 1 {
		t.Error(a.Controls)
	}
}
func TestImageNameAndExample(t *testing.T) {
	p, _ := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<a href="/a"><img src="/i" title="Home"></a><button><img title="Search"></button><p>Neighbour <a href="/b"></a></p>`))
	a := p.Accessibility
	if a.UnlabelledLinksCount != 1 || a.Controls.UnnamedButtons != 0 {
		t.Error(a)
	}
	if strings.Contains(a.LinkElements["https://site.test/b"], "> Neighbour") {
		t.Error(a.LinkElements)
	}
}
func TestCycleViaExcludedPage(t *testing.T) {
	a, b := "https://site.test/a", "https://site.test/b"
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{RunID: 1, URL: a, CanonicalURL: b, StatusCode: 200, ContentType: "text/html"}, {RunID: 1, URL: b, CanonicalURL: a, StatusCode: 200, ContentType: "text/html", RobotsMeta: "noindex"}})
	for _, i := range issues {
		if i.Code == IssueCodeCanonicalCycle && i.URL == a {
			return
		}
	}
	t.Error("missed loop")
}
func TestReportedHeadings(t *testing.T) {
	for body, skip := range map[string]bool{
		`<div role="heading" aria-level="2">Setup</div><h3>Install</h3>`: false,
		`<h4 aria-level="2">Setup</h4>`:                                  false,
		`<h3 role="presentation">Ignored</h3>`:                           false,
		`<h3 role="none">Ignored</h3>`:                                   false,
		`<h3 role="none" tabindex="-1">Focusable</h3>`:                   true,
		`<h3 role="presentation" aria-label="Named">Visible</h3>`:        true,
	} {
		p, _ := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<h1>Guide</h1>"+body))
		if (len(p.Accessibility.HeadingLevelSkips) > 0) != skip {
			t.Error(body, p.Accessibility.HeadingLevelSkips)
		}
	}
	p, _ := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<head><img src="/pixel"><svg><title>Icon</title></svg><title>Page</title><dialog><h1>Cookies</h1></dialog><main><h1>Pricing</h1></main>`))
	if p.Title != "Page" {
		t.Error(p.Title)
	}
	if p.H1Count != 1 || p.H1 != "Pricing" || strings.Contains(p.MainText, "Cookies") {
		t.Error(p.H1, p.MainText)
	}
}
func TestGraphemeWidths(t *testing.T) {
	for s, n := range map[string]int{"👨‍👩‍👧‍👦": 2, "도서관": 6, "a‍b": 2, "👩🏽‍🔧": 2} {
		if got := normalizedTextLength(s); got != n {
			t.Error(s, got, n)
		}
	}
}

func TestPassageVisibility(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<body><title>Page</title><dialog><h2>Cookies</h2><a href="/cookie">Confirm</a></dialog><dialog open><p>Welcome</p></dialog><p>Pricing</p>`))
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, item := range p.Passages.Items {
		text = append(text, item.Text)
		if item.Section != "" || len(item.Links) != 0 {
			t.Errorf("closed dialog left a section or link in %+v", item)
		}
	}
	if strings.Join(text, " ") != "Welcome Pricing" || p.MainText != "Welcome Pricing" || p.Title != "Page" {
		t.Fatal(text, p.MainText, p.Title)
	}
}

func TestOutlineRoleFallback(t *testing.T) {
	for role, want := range map[string]bool{
		"tab": false, "button heading": false, "custom TREEGRID": false, "unknown meter": false,
		"other none": false, "other presentation": false, "custom heading button": true,
		"unknown": true, "widget heading": true,
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<h1>Guide</h1><h3 role="`+role+`">Details</h3><div role="custom heading">More</div>`))
		if err != nil {
			t.Fatal(err)
		}
		if (len(p.H3) > 0) != want || (len(p.Accessibility.HeadingLevelSkips) > 0) != want || strings.Join(p.H2, "") != "More" {
			t.Error(role, p.H2, p.H3, p.Accessibility.HeadingLevelSkips)
		}
	}
}
