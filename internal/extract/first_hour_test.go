package extract

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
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
		`<meta itemscope itemtype="https://www.schema.org/Article">`:               true,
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
		if got, _ := textLengths(raw); got != want {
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
		if got, _ := textLengths(s); got != n {
			t.Error(s, got, n)
		}
	}
}

func TestPreferredAddressAdvice(t *testing.T) {
	p := completeIssuePage(1, "https://site.test/a", "A long enough title", "Sample")
	p.CanonicalURL = "https://site.test/b"
	p.OutboundLinks = []IssueLink{{IsInternal: true, TargetURL: p.URL, TargetCanonicalURL: p.CanonicalURL, AnchorText: "Read"}}
	for final, want := range map[string]string{"": "", "https://site.test/a": "canonical_target_return", "https://site.test/c": "canonical_target_redirect"} {
		p.CanonicalFinal = final
		if final != "" {
			p.CanonicalRedirect = 301
			p.CanonicalStatus = new(200)
		}
		got := strings.Join(issueCodes(NewIssueRuleEngine().AnalyzePages([]IssuePage{p})), ",")
		if !strings.Contains(got, want) || strings.Contains(got, IssueCodeInternalLinkToNoncanonical) || strings.Contains(got, IssueCodeCanonicalDiffers) {
			t.Error(final, got)
		}
	}
}

func TestReachableFieldNames(t *testing.T) {
	doc, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`
 <label hidden for=q>Search</label><input id=q><input id=q placeholder="Quick search">
 <input aria-labelledby=x placeholder="ignored"><span hidden id=x>Term</span>
 <input aria-label="Phone" placeholder="ignored"><textarea title="Notes" placeholder="ignored"></textarea>
 <div hidden><input></div><input inert><div style="display:none"><input></div><input style="visibility: hidden">
 <input aria-hidden=true tabindex="-1"><input aria-hidden=true><input type=checkbox placeholder=ignored><input placeholder="" aria-placeholder="City">`))
	if err != nil {
		t.Fatal(err)
	}
	p := completeIssuePage(1, "https://site.test/", "Search", "Search")
	p.Accessibility = doc.Accessibility
	c := p.Accessibility.Controls
	got := strings.Join(issueCodes(NewIssueRuleEngine().AnalyzePages([]IssuePage{p})), ",")
	if c.Fields != 8 || c.UnlabelledFields != 2 || c.PlaceholderOnly != 2 || !strings.Contains(got, "placeholder_only_field") {
		t.Fatal(c, got)
	}
}

func TestDecidingExamples(t *testing.T) {
	doc, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<h1><img alt="Store"></h1><h4>Hours</h4><input name=q aria-labelledby=absent placeholder="Quick search" value=secret><a href="/go" aria-labelledby="ref"></a><span id=ref>Next</span>`))
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(doc.Accessibility.Elements, doc.Accessibility.LinkElements)
	for _, text := range []string{"Store", "Hours", `aria-labelledby="absent"`, `placeholder="Quick search"`, "Next"} {
		if !strings.Contains(got, text) {
			t.Error(text, got)
		}
	}
	if strings.Contains(got, "Nearby") || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
}

func TestOnlyTemplateSkipIsLighter(t *testing.T) {
	var pages []IssuePage
	for j := range 5 {
		p := completeIssuePage(int64(j+1), fmt.Sprintf("https://site.test/%d", j), "Page", "Description")
		body := `<h1>Title</h1><h4 id="notice">Cookies</h4>`
		if j == 4 {
			body = `<h1>Title</h1><h3>Content</h3>`
		}
		d, _ := NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(body))
		p.Accessibility = d.Accessibility
		pages = append(pages, p)
	}
	var levels []string
	for _, i := range NewIssueRuleEngine().AnalyzePages(pages) {
		if i.Code == "heading_level_skip" {
			levels = append(levels, string(i.Severity))
		}
	}
	if fmt.Sprint(levels) != "[info info info info warning]" {
		t.Fatal(levels)
	}
}

func TestPageAliases(t *testing.T) {
	a := contentSignalIssuePage(1, "https://site.test/", "Our full opening times", "Hours for the coming week", strings.Repeat("a", 64), 100, strings.Repeat("b", 64))
	for _, path := range []string{"index.html", "copy", "preferred", "other"} {
		b := a
		b.ID++
		b.URL += path
		b.CanonicalURL = b.URL
		if path == "preferred" {
			b.CanonicalURL = a.URL
		}
		if path == "copy" {
			b.CanonicalURL = ""
		}
		var got []string
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{a, b}) {
			if strings.HasPrefix(i.Code, "duplicate_") || i.Code == "page_alias" {
				got = append(got, i.Code)
			}
		}
		want := map[string]string{"copy": "[page_alias]", "other": "[duplicate_title duplicate_meta_description duplicate_content_normalized duplicate_title duplicate_meta_description duplicate_content_normalized]"}[path]
		if fmt.Sprint(got) != cmp.Or(want, "[]") {
			t.Error(path, got)
		}
	}
}

func TestCopiesNeedTheSameContent(t *testing.T) {
	base := PageIdentity{URL: "https://site.test/a", TextHash: strings.Repeat("a", 64), Title: "Chairs", Description: "Our chairs", TextUnits: 90,
		Images: []seo.ImageReference{{URL: "https://site.test/chair.jpg?w=200", Alt: "Chair"}}}
	for name, tc := range map[string]struct {
		change func(*PageIdentity)
		copies bool
	}{
		"address only": {func(*PageIdentity) {}, true},
		"image size": {func(p *PageIdentity) {
			p.Images = []seo.ImageReference{{URL: "https://site.test/chair.jpg?w=900", Alt: "Chair"}}
		}, true},
		"title":       {func(p *PageIdentity) { p.Title = "Tables" }, false},
		"description": {func(p *PageIdentity) { p.Description = "Our tables" }, false},
		"image": {func(p *PageIdentity) {
			p.Images = []seo.ImageReference{{URL: "https://site.test/table.jpg", Alt: "Chair"}}
		}, false},
		"image text": {func(p *PageIdentity) {
			p.Images = []seo.ImageReference{{URL: "https://site.test/chair.jpg", Alt: "Table"}}
		}, false},
		"names itself":        {func(p *PageIdentity) { p.Canonical = p.URL }, true},
		"names the other one": {func(p *PageIdentity) { p.Canonical = "https://site.test/a" }, true},
	} {
		other := base
		other.URL = "https://site.test/b"
		tc.change(&other)
		if keys := PageKeys([]PageIdentity{base, other}); (keys[base.URL] == keys[other.URL]) != tc.copies {
			t.Error(name, keys)
		}
	}

	// Two regions can share every word. Both name themselves on purpose.
	uk, us, plain := base, base, base
	uk.URL, us.URL, plain.URL = "https://site.test/uk/", "https://site.test/us/", "https://site.test/us/index.html"
	uk.Canonical, us.Canonical = uk.URL, us.URL
	keys := PageKeys([]PageIdentity{uk, us, plain, base})
	if keys[uk.URL] == keys[us.URL] || keys[us.URL] != keys[plain.URL] || keys[base.URL] != base.URL {
		t.Error(keys)
	}

	// The notice of a page built by a script is no evidence of a copy.
	base.TextUnits = 7
	other := base
	other.URL = "https://site.test/b"
	if keys := PageKeys([]PageIdentity{base, other}); keys[base.URL] == keys[other.URL] {
		t.Error("script notice", keys)
	}
}

func TestSharedTitleNeedsSeparatePages(t *testing.T) {
	list := contentSignalIssuePage(1, "https://site.test/news", "News", "Everything we wrote this year", strings.Repeat("a", 64), 100, strings.Repeat("b", 64))
	filter := contentSignalIssuePage(2, "https://site.test/news?topic=1", "News", "Everything we wrote this year", strings.Repeat("c", 64), 100, strings.Repeat("d", 64))
	filter.CanonicalURL = list.URL
	shared := func(pages ...IssuePage) bool {
		codes := issueCodes(NewIssueRuleEngine().AnalyzePages(pages))
		return slices.Contains(codes, "duplicate_title") || slices.Contains(codes, "duplicate_meta_description")
	}
	if shared(list, filter) {
		t.Error("a filtered list that names the full list")
	}
	filter.CanonicalStatus = new(404)
	if !shared(list, filter) {
		t.Error("the preferred address does not work")
	}
	filter.CanonicalURL, filter.CanonicalStatus = filter.URL, nil
	if !shared(list, filter) {
		t.Error("two separate pages")
	}
}

func TestUnrelatedCopyBesideDirectoryIndex(t *testing.T) {
	var pages []IssuePage
	for i, path := range []string{"", "index.html", "copy"} {
		p := contentSignalIssuePage(int64(i+1), "https://site.test/"+path, "Our full opening times", "Hours for the coming week", strings.Repeat("a", 64), 100, strings.Repeat("b", 64))
		p.CanonicalURL = ""
		if path == "index.html" {
			p.CanonicalURL = "https://site.test/"
		}
		pages = append(pages, p)
	}
	if got := issueCodes(NewIssueRuleEngine().AnalyzePages(pages)); !slices.Contains(got, "page_alias") {
		t.Fatal(got)
	}
}

func TestLengthIsAHint(t *testing.T) {
	for _, text := range []string{"", "Hi", strings.Repeat("A", 201)} {
		p := completeIssuePage(1, "https://site.test/", text, text)
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			if strings.Contains(i.Code, "too_") && i.Severity != "info" || (i.Code == "missing_title" || i.Code == "missing_meta_description") && i.Severity != "warning" {
				t.Error(i)
			}
		}
	}
}

// Website builders keep such texts in the page and hide them with a style
// sheet. Only a title, a description and the main heading are beyond doubt.
func TestBuilderDefaults(t *testing.T) {
	for html, want := range map[string]bool{
		"<title>Your Custom Text Here</title>":                         true,
		"<meta name=description content='Lorem ipsum dolor sit amet'>": true,
		"<h1>Your <b>Title</b> Here</h1>":                              true,
		"<h5>Add Your Heading Text Here</h5>":                          false,
		"<p>Your Custom Text Here</p>":                                 false,
		"<h1>About “Your Custom Text Here”</h1>":                       false,
	} {
		d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(html))
		if err != nil {
			t.Fatal(err)
		}
		_, tokens := detectTemplateVariableLeaks(IssuePage{Title: d.Title, MetaDescription: d.MetaDescription, H1: d.H1, ContentSignals: d.ContentSignals})
		if (len(tokens) > 0) != want {
			t.Error(html, tokens)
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

func TestAdviceUsesPageEvidence(t *testing.T) {
	wide := strings.Repeat("本", 119) + "abcdefghij"
	p := completeIssuePage(1, "https://site.test/", wide, wide)
	p.CanonicalURL = ""
	p.WordCount = 12
	for _, tc := range []struct {
		body       string
		empty      bool
		link, thin string
	}{
		{`<a href="/a"></a><a href="https://site.test/a">Read</a>`, false, "info", "info"},
		{`<a href="/a"></a><a href="/a">Read</a><a href="/b"></a>`, false, "warning", "info"},
		{"", true, "warning", "warning"},
	} {
		doc, err := NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		p.Accessibility = doc.Accessibility
		if tc.empty {
			p.Accessibility.LinkTargetsObserved = false
			p.Accessibility.UnlabelledLinksCount = 1
		}
		p.ContentSignals.EmptyBody = tc.empty
		want := map[string]string{"canonical_missing": "info", "thin_content": tc.thin, "unlabelled_link_element": tc.link, "title_too_long": "info", "meta_description_too_long": "info"}
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			if w, ok := want[i.Code]; ok {
				if string(i.Severity) != w {
					t.Errorf("%s: %s want %s", i.Code, i.Severity, w)
				}
				if strings.HasSuffix(i.Code, "too_long") && !strings.Contains(i.Details, "length 248 (129 characters, wide ones count double)") {
					t.Error(i.Details)
				}
				delete(want, i.Code)
			}
		}
		if len(want) > 0 {
			t.Error(want)
		}
	}
}

// A default crawl never asks another host, so the address alone must do.
func TestOtherHostNeedsNoAnswer(t *testing.T) {
	p := completeIssuePage(1, "https://site.test/a", "A long enough title", "Sample")
	p.CanonicalURL = "https://other.test/a"
	if got := issueCodes(NewIssueRuleEngine().AnalyzePages([]IssuePage{p})); !slices.Contains(got, IssueCodeCanonicalHostDiffers) {
		t.Error(got)
	}
	p.CanonicalStatus = new(404)
	if got := issueCodes(NewIssueRuleEngine().AnalyzePages([]IssuePage{p})); slices.Contains(got, IssueCodeCanonicalHostDiffers) || !slices.Contains(got, IssueCodeCanonicalTargetBroken) {
		t.Error(got)
	}
}

// Without a page_alias finding nothing else may hide a canonical problem.
func TestDirectoryIndexKeepsCanonicalProblems(t *testing.T) {
	for canonical, want := range map[string]string{"": IssueCodeCanonicalMissing, "https://site.test/other": IssueCodeCanonicalDiffers} {
		var pages []IssuePage
		for i, path := range []string{"", "index.html"} {
			p := contentSignalIssuePage(int64(i+1), "https://site.test/"+path, "Our full opening times", "Hours for the coming week", strings.Repeat("a", 64), 100, strings.Repeat("b", 64))
			p.CanonicalURL, p.CanonicalStatus = canonical, new(200)
			pages = append(pages, p)
		}
		got := issueCodes(NewIssueRuleEngine().AnalyzePages(pages))
		if !slices.Contains(got, want) || slices.Contains(got, "page_alias") {
			t.Error(canonical, got)
		}
	}
}

func TestHiddenButtonAndStoredLocators(t *testing.T) {
	d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<main id=m><h1 id=h>Title</h1><button aria-hidden=true></button><button aria-hidden=true tabindex="-1"></button><button aria-hidden=true disabled></button></main>`))
	if err != nil {
		t.Fatal(err)
	}
	if c := d.Accessibility.Controls; c.UnnamedButtons != 1 {
		t.Error(c)
	}
	if l := d.Accessibility.Locators; len(l[IssueCodeMultipleMainLandmarks]) != 0 || len(d.Accessibility.Elements[IssueCodeMultipleH1]) != 0 {
		t.Error(l)
	}
}

func TestNamedLinkCoversOnlyItsOwnDestination(t *testing.T) {
	for links, want := range map[string]seo.IssueSeverity{
		`<a href="/shop">Shop</a><a href="/shop"></a>`:                              seo.IssueInfo,
		`<a href="/shop#new">New</a><a href="/shop#new"></a>`:                       seo.IssueInfo,
		`<a href="/">Home</a><a href="#"></a>`:                                      seo.IssueWarning,
		`<a href="#">Top</a><a href="#"></a>`:                                       seo.IssueWarning,
		`<a href="#main">Skip</a><a href="#pricing"></a>`:                           seo.IssueWarning,
		`<a href="/">Home</a><a href="#pricing"></a>`:                               seo.IssueWarning,
		`<a href="javascript:void(0)">Menu</a><a href="JavaScript:void(0)"></a>`:    seo.IssueWarning,
		`<a href="javascript:void(0)">Menu</a><a href="javascript:void(0)"></a>`:    seo.IssueWarning,
		`<a href="mailto:hi@site.test">Write</a><a href="mailto:hi@site.test"></a>`: seo.IssueInfo,
	} {
		d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<main>"+links+"</main>"))
		if err != nil {
			t.Fatal(err)
		}
		p := completeIssuePage(1, "https://site.test/", "Chairs and tables made by hand", "A workshop that makes chairs and tables by hand")
		p.Accessibility = d.Accessibility
		var got seo.IssueSeverity
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			if i.Code == IssueCodeUnlabelledLink {
				got = i.Severity
			}
		}
		if got != want {
			t.Error(links, got, d.Accessibility.NamedTargets, d.Accessibility.UnnamedTargets)
		}
	}
}

func TestClosedCopiesAreHints(t *testing.T) {
	var pages []IssuePage
	for i, path := range []string{"a", "a/print", "a/plain", "b", "b/print", "b/plain"} {
		first := path[:1]
		p := contentSignalIssuePage(int64(i+1), "https://site.test/"+path, "Guide "+first, "Everything about guide "+first, strings.Repeat(first, 64), 100, strings.Repeat(first, 64))
		p.CanonicalURL = "https://site.test/" + first
		if path != first {
			p.RobotsMeta = "noindex"
		}
		pages = append(pages, p)
	}
	for _, i := range NewIssueRuleEngine().AnalyzePages(pages) {
		if i.Code == IssueCodeNoindexRobotsMeta && i.Severity != seo.IssueInfo {
			t.Error(i)
		}
	}
}

func TestFrameworkTemplatesInScripts(t *testing.T) {
	for markup, leaks := range map[string]bool{
		`<h1>Offers for {{ customer }}</h1>`:                                                                                           true,
		`<div id="app"><h1>Offers for {{ customer }}</h1></div><script src="/app.js"></script>`:                                        false,
		`<div id="app"><h1>Offers for {{ customer }}</h1></div>`:                                                                       true,
		`<div id="app" data-reactroot><h1>Offers for {{ customer }}</h1></div><script src="/app.js"></script>`:                         true,
		`<h1>Offers for {{ customer }}</h1><script type="text/x-template"><p>x</p></script><script src="/app.js"></script>`:            false,
		`<h1>Offers for {{ customer }}</h1><script type="text/template"><p>x</p></script><script src="/app.js"></script>`:              false,
		`<h1>Offers for {{ customer }}</h1><script type="text/mustache"><p>x</p></script><script src="/app.js"></script>`:              false,
		`<h1>Offers for {{ customer }}</h1><script type="text/x-handlebars-template"><p>x</p></script><script src="/app.js"></script>`: false,
		`<h1>Offers for {{ customer }}</h1><script type="text/ng-template"><p>x</p></script><script src="/app.js"></script>`:           false,
		`<h1>Offers for {{ customer }}</h1><script type="text/template"><p>x</p></script>`:                                             true,
		`<h1>Offers for {{ customer }}</h1><script type="text/javascript">run()</script>`:                                              true,
		`<title>Offers for {{ customer }}</title><script type="text/x-template"><p>x</p></script>`:                                     true,
	} {
		d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(markup))
		if err != nil {
			t.Fatal(err)
		}
		_, tokens := detectTemplateVariableLeaks(IssuePage{Title: d.Title, MetaDescription: d.MetaDescription, H1: d.H1, ContentSignals: d.ContentSignals, Accessibility: d.Accessibility})
		if (len(tokens) > 0) != leaks {
			t.Error(markup, tokens)
		}
	}
}

// A form that appears twice gives its fields the same ID twice.
func TestRepeatedFieldID(t *testing.T) {
	form := `<form><label for="name">Name</label><input id="name" type="text"></form>`
	d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<main>"+form+form+"</main>"))
	if err != nil {
		t.Fatal(err)
	}
	got := d.Accessibility.Elements[IssueCodeUnlabelledFormField]
	if len(got) != 1 || !strings.Contains(got[0], "An earlier element has the same ID") {
		t.Error(got)
	}
}

func TestCopyEvidence(t *testing.T) {
	if n := TextUnits(0, "\u66f8"); n != 1 {
		t.Error("one character is a known length", n)
	}
	for _, tc := range []struct {
		a, b string
		same bool
	}{{"/photo?id=rose&w=100", "/photo?id=herb&w=100", false}, {"/photo.jpg?w=100", "/photo.jpg?w=200&v=3", true}, {"/photo?id=rose&W=100", "/photo?id=rose", true}} {
		if got := imageKey("https://site.test"+tc.a) == imageKey("https://site.test"+tc.b); got != tc.same {
			t.Error(tc)
		}
	}
	// The order of the links must not decide which copy speaks for the page.
	a := contentSignalIssuePage(1, "https://site.test/a", "Store", "", strings.Repeat("a", 64), 100, strings.Repeat("b", 64))
	b := a
	b.ID, b.URL = 2, "https://site.test/b"
	a.CanonicalURL, b.CanonicalURL = b.URL, b.URL
	for _, pages := range [][]IssuePage{{a, b}, {b, a}} {
		keys := PageKeys([]PageIdentity{a.Identity(), b.Identity()})
		if logical, _, extra := pageAliases(pages, keys); len(logical) != 1 || logical[0].URL != b.URL || !extra[a.URL] || extra[b.URL] {
			t.Error(logical, extra)
		}
	}
}

func TestDeclaredFeeds(t *testing.T) {
	d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<head><link rel="alternate" type="application/rss+xml" href="/latest"></head><a href="/latest">Subscribe</a><a type="application/feed+json" href="/json">JSON</a><a href="/about">About</a>`))
	if err != nil || len(d.Links) != 3 || !d.Links[0].Feed || !d.Links[1].Feed || d.Links[2].Feed {
		t.Error(err, d.Links)
	}
}

func TestScriptOnlyPages(t *testing.T) {
	for body, want := range map[string]bool{
		`<noscript>Turn on JavaScript.</noscript><div id="root"></div><script src="/app.js"></script>`:                                                     true,
		`<div id="app">Loading…</div><script type="module" src="/app.js"></script>`:                                                                        true,
		`<p>Coming soon</p><script src="/count.js"></script>`:                                                                                              false,
		`<div id="root"><p>Closed today. We reopen Monday.</p></div><script>x()</script>`:                                                                  false,
		`<svg style="display:none"><symbol id="x"><path d="M0 0"/></symbol></svg><form hidden><input type="hidden"></form><script src="/app.js"></script>`: true,
		`<svg><symbol id="x"><path d="M0 0"/></symbol></svg><script src="/app.js"></script>`:                                                               true,
		`<svg><path d="M0 0"/></svg><script src="/app.js"></script>`:                                                                                       false,
		`<noscript>script</noscript>`: false,
		`<div hidden>script</div>`:    false,
		`<div hidden><script type="text/javascript" src="/app.js"></script></div>`:                     true,
		`<div id="app" style="position:fixed;opacity:0">Loading…</div><script src="/app.js"></script>`: true,
		`<iframe width="1" height="1" src="/form"></iframe><script src="/app.js"></script>`:            false,
		`<input type="search"><script src="/app.js"></script>`:                                         false,
		`<div id="root"></div>`: false,
		`<div id="root"></div><script type="application/ld+json">{}</script>`:          false,
		`<div id="root"><a href="/shop">Shop</a></div><script src="/app.js"></script>`: false,
		`<iframe src="/map"></iframe><script src="/app.js"></script>`:                  false,
		`<div id="root"><h1>Pottery</h1></div><script src="/app.js"></script>`:         false,
	} {
		page := `<html lang="en"><head><title>Pottery classes in the old mill</title></head><body>` + body
		x, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(page))
		if err != nil || x.ContentSignals.ScriptOnly != want {
			t.Error(err, body, !want)
			continue
		}
		p := contentSignalIssuePage(1, "https://site.test/", "", "", "", 0, "")
		p.ContentSignals, p.Accessibility = x.ContentSignals, x.Accessibility
		named := false
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			named = named || i.Code == IssueCodeScriptOnly
			if want && NeedsContent(i.Code) {
				t.Error("scripts can still add this", i.Code)
			}
		}
		if named != want {
			t.Error(body, named)
		}
	}
}

func TestInvisibleImages(t *testing.T) {
	for tag, seen := range map[string]bool{
		`<img src="/p" width="1" height="1">`:                                          false,
		`<img src="/p" style="width:1px;height:1px">`:                                  false,
		`<img src="/p" style="position:fixed; left:0; opacity: 0;">`:                   false,
		`<img src="/p" style="position:absolute;opacity:0">`:                           true, // fades in
		`<img src="/p" style="position:fixed;opacity:0.5">`:                            true,
		`<img src="/p" width="1" height="400">`:                                        true,
		`<img width="1" height="1" style="min-width:320px;min-height:180px" src="/p">`: true,
		`<img width="1" height="1" src="/p" srcset="/large 800w">`:                     true,
		`<img src="/p">`: true,
	} {
		x, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(tag))
		if err != nil || (len(x.Images) == 1) != seen {
			t.Error(err, tag)
		}
	}
}

func TestSkipLinks(t *testing.T) {
	menu := strings.Repeat(`<div><a href="/x">Item</a></div>`, 12)
	for body, severity := range map[string]seo.IssueSeverity{
		`<a class="skip" href="#text">本文へ</a>` + menu + `<div id="text"><p>Text</p></div>`:             seo.IssueInfo,
		`<a href="#start">Jump</a>` + menu + `<div id="start"><h1>Text</h1></div>`:                     seo.IssueInfo,
		`<a href="#content">Skip</a>` + menu + `<a name="content"></a><p>Text</p>`:                     seo.IssueInfo,
		`<nav><a href="/">Home</a></nav><p>Text</p>`:                                                   seo.IssueInfo,
		`<a class="skip" href="#article">Skip</a>` + menu + `<h1 id="article" tabindex="-1">Text</h1>`: seo.IssueInfo,
		`<a href="#content">Skip</a><div hidden id="content"></div>` + menu + `<p>Text</p>`:            seo.IssueWarning,
		`<p>Free delivery</p>` + menu + `<h1>Text</h1>`:                                                seo.IssueWarning,
		menu + `<p>Text</p>`: seo.IssueWarning,
		`<a class="skip" href="#gone">Skip</a>` + menu + `<p>Text</p>`:                   seo.IssueWarning,
		`<a href="#main-menu">Menu</a><nav id="main-menu">` + menu + `</nav><p>Text</p>`: seo.IssueWarning,
		`<a href="/a">A</a><p>` + strings.Repeat(`<a href="/x">Note</a> `, 40) + `</p>`:  seo.IssueInfo,
	} {
		x, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<html lang="en"><body>`+body))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		p := contentSignalIssuePage(1, "https://site.test/", "Pottery", "", strings.Repeat("a", 64), 50, "")
		p.Accessibility = x.Accessibility
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			if i.Code == IssueCodeMainLandmarkMissing {
				found = true
				if i.Severity != severity {
					t.Error(body, i.Severity)
				}
			}
		}
		if !found {
			t.Error(body)
		}
	}
}

func TestRepeatedIDWithAHint(t *testing.T) {
	x, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<label for="q">Search</label><input id="q" placeholder="Search"><input id="q" placeholder="Search">`))
	if got := x.Accessibility.Elements["placeholder_only_field"]; err != nil || len(got) != 1 || !strings.Contains(got[0], "Search") || !strings.Contains(got[0], "same ID") {
		t.Error(err, got)
	}
}

func TestNamesKeepWordsTogether(t *testing.T) {
	for markup, want := range map[string]string{
		`S<span>t</span>. EXAMPLE wines`:      "St. EXAMPLE wines",
		`Our <b>new</b> menu`:                 "Our new menu",
		`<b>Our </b>menu`:                     "Our menu",
		`<span>News</span><span>Sport</span>`: "News Sport",
		`News<br>Sport`:                       "News Sport",
		`News<img src="/x" alt="Photo">Sport`: "News Photo Sport",
		`H<sub>2</sub>O`:                      "H2O",
		`Menu<span hidden>x</span>Close`:      "Menu Close",
	} {
		x, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<h1>`+markup+`</h1>`))
		if err != nil || x.H1 != want {
			t.Errorf("%v %s: %q", err, markup, x.H1)
		}
	}
}

func TestForwardingLoops(t *testing.T) {
	page := func(id int64, url, to string) IssuePage {
		p := contentSignalIssuePage(id, url, "Page", "", "", 0, "")
		p.ContentSignals.RefreshURL = to
		return p
	}
	const a, b, c, end = "https://site.test/a", "https://site.test/b", "https://site.test/c", "https://site.test/end"
	want := map[string]string{a: "meta_refresh_loop", b: "meta_refresh_loop", c: "meta_refresh_redirect"}
	for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{page(1, a, b), page(2, b, a), page(3, c, end), contentSignalIssuePage(4, end, "End", "", strings.Repeat("a", 64), 50, "")}) {
		if strings.HasPrefix(i.Code, "meta_refresh") && i.Code != want[i.URL] {
			t.Error(i.URL, i.Severity, i.Details)
		}
	}
}

// A missing name is a finding only when nothing can explain it.
func TestUnsureNamesAreNoFindings(t *testing.T) {
	for body, want := range map[string]int{
		`<button class="menu"><span hidden>Open menu</span><i></i></button>`:   0,
		`<a href="/a"><span hidden>Basket</span></a>`:                          0,
		`<input type="submit" value="" class="display-none">`:                  0,
		`<button class="d-none"></button>`:                                     0,
		`<input name="contact-botcheck">`:                                      0,
		`<input name="my_honeypot" type="text">`:                               0,
		`<button class="menu"><span hidden></span><i></i></button>`:            1,
		`<button class="menu"><span style="display:none">Open</span></button>`: 1,
		`<button class="hidden md:flex"></button>`:                             1,
		`<button class="d-none d-md-block"></button>`:                          1,
		`<a href="/a"> </a>`:                                                   1,
		`<input name="email">`:                                                 1,
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		c := p.Accessibility.Controls
		if got := c.UnnamedButtons + c.UnlabelledFields + p.Accessibility.UnlabelledLinksCount; got != want {
			t.Error(body, got, want)
		}
	}
}

func TestLowSubheadingsCount(t *testing.T) {
	long := strings.Repeat("word ", 400)
	for body, want := range map[string]bool{"<h1>Title</h1><p>" + long: true, "<h1>Title</h1><h4>Our vision</h4><p>" + long: false, "<h4>Our vision</h4><p>" + long: false} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		page := contentSignalIssuePage(1, "https://site.test/", "Title", "", "", 400, "")
		page.H2, page.H3, page.JSONLD = nil, nil, nil
		page.MainText, page.Accessibility = p.MainText, p.Accessibility
		got := slices.ContainsFunc(NewIssueRuleEngine().AnalyzePages([]IssuePage{page}), func(i seo.DetectedIssue) bool { return i.Code == IssueCodeAnswerReadinessWeak })
		if got != want {
			t.Error(body[:30], got)
		}
	}
}

func TestLazyImagesNeedDescriptions(t *testing.T) {
	for body, want := range map[string]string{
		`<img src="data:image/svg+xml,x" data-lazy-src="/pic.jpg">`:                                      "https://site.test/pic.jpg",
		`<img data-src="/a.jpg">`:                                                                        "https://site.test/a.jpg",
		`<img width="1" height="1" src="data:image/gif;base64,R0lGODlhAQABAAAA" data-lazy-src="/b.jpg">`: "https://site.test/b.jpg",
		`<img src="data:image/png;base64,abcd">`:                                                         "data:image",
		`<img src="data:image/gif;base64,R0lGODlhAQABAAAA">`:                                             "",
		`<img data-srcset="/c.jpg, /c-2x.jpg 2x">`:                                                       "https://site.test/c.jpg",
		`<img data-srcset="/d.jpg,/e.jpg">`:                                                              "https://site.test/d.jpg,/e.jpg",
		"<img data-lazy-srcset='\n\t/f.jpg\t1x,\n /g.jpg 2x'>":                                           "https://site.test/f.jpg",
		`<img data-srcset="data:image/gif;base64,R0lGODlhAQAB 1x, /h.jpg 2x">`:                           "https://site.test/h.jpg",
		`<img data-src="/with space.jpg">`:                                                               "https://site.test/with%20space.jpg",
		`<noscript><img src="/twin.jpg"></noscript>`:                                                     "",
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, img := range imagesMissingAlt(p.Images) {
			got += img.URL
		}
		if got, _, _ = strings.Cut(got, "#"); got != want {
			t.Error(body, got)
		}
	}
}

func TestTemplateTextInDescriptions(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		alt    string
		client *bool
		want   bool
	}{{"{{ block.value.title }}", &no, true}, {"{{ block.value.title }}", &yes, false}, {"How to write {{ title }} in a page", &no, false}, {"A bridge", &no, false}} {
		page := contentSignalIssuePage(1, "https://site.test/", "Title", "", "", 50, "")
		page.Images = []seo.ImageReference{{URL: "https://site.test/a.jpg", Alt: tc.alt, HasAlt: &yes}}
		page.Accessibility.ClientTemplate = tc.client
		if fields, _ := detectTemplateVariableLeaks(page); (len(fields) == 1) != tc.want {
			t.Error(tc.alt, fields)
		}
	}
}

func TestLogoHeadingIsNoContent(t *testing.T) {
	links := func(n int) string { return "<ul>" + strings.Repeat(`<li><a href="/a">A</a>`, n) + "</ul>" }
	menu := `<div class="menu">` + links(5) + links(5) + links(4) + `</div>`
	for html, want := range map[string]seo.IssueSeverity{
		`<header><h1>Logo</h1></header>` + menu + `<p>Text</p>`: seo.IssueWarning,
		`<h1>Title</h1>` + menu + `<p>Text</p>`:                 seo.IssueInfo,
		`<header><h1>Logo</h1></header>` + links(4) + `<p>Text`: seo.IssueInfo,
	} {
		checkVisitorRule(t, html, IssueCodeMainLandmarkMissing, string(want))
	}
}

// A rule for each service is a decision. A wildcard may be an accident.
func TestNamedServicesAreAChoice(t *testing.T) {
	for named, want := range map[bool]seo.IssueSeverity{true: seo.IssueInfo, false: seo.IssueWarning} {
		check := seo.SiteAIReadiness{BaseURL: "https://site.test/", LLMSTxtStatus: 200, LLMSTxtKind: "text", LLMSTxtBytes: 9, Crawlers: []seo.AICrawlerPolicy{
			{UserAgent: "PerplexityBot", Role: seo.AICrawlerRoleSearch, Named: true}, {UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch, Named: named}}}
		issues := NewIssueRuleEngine().EvaluateSiteAIReadiness(1, check)
		if len(issues) != 1 || issues[0].Severity != want {
			t.Error(named, issues)
		}
	}
}

func TestSeveralTitles(t *testing.T) {
	const good = "<title>Good title for people | Site</title>"
	for head, want := range map[string]string{
		"<title></title>" + good:                "multiple_titles warning",
		"<title>» About</title>" + good:         "multiple_titles warning",
		good + good:                             "",
		"<!--title-->" + good:                   "",
		good:                                    "",
		"<title></title><title> </title>":       "missing_title warning",
		good + "<svg><title>Icon</title></svg>": "",
	} {
		page := localIssues(t, "<head>"+head+"</head><body><svg><title>Logo</title></svg><p>Text</p>")
		got := ""
		for _, i := range page {
			if strings.Contains(i.Code, "title") && !strings.HasPrefix(i.Code, "og_") {
				got += i.Code + " " + string(i.Severity)
			}
		}
		if got != want {
			t.Errorf("%s: %q", head, got)
		}
	}
}

func localIssues(t *testing.T, body string) []seo.DetectedIssue {
	t.Helper()
	p := visitorPage(t, body)
	p.JSONLD, p.SchemaOrgCount, p.WordCount = nil, 0, len(strings.Fields(p.MainText))
	return NewIssueRuleEngine().AnalyzePages([]IssuePage{p})
}

func TestMenuWordsMakeNoLongPage(t *testing.T) {
	words := func(n int) string { return strings.Repeat("word ", n) }
	for body, want := range map[string]bool{
		"<nav>" + words(300) + "</nav><p>" + words(100):                         false,
		"<header>" + words(300) + "</header><main><p>" + words(100) + "</main>": false,
		"<nav>" + words(300) + "</nav><main><p>" + words(310) + "</main>":       true,
		"<main><article><header>" + words(310) + "</header></article></main>":   true,
		"<div role=navigation>" + words(400) + "</div><p>Text":                  false,
	} {
		got := slices.ContainsFunc(localIssues(t, "<title>A good title here</title>"+body), func(i seo.DetectedIssue) bool { return i.Code == IssueCodeAnswerReadinessWeak })
		if got != want {
			t.Error(body[:30], got)
		}
	}
}

func TestMenuSwitchAndShareLinkNeedNoName(t *testing.T) {
	for html, want := range map[string][2]int{
		`<nav><label for="p"><span></span></label><input type="checkbox" id="p"></nav>`: {0, 0},
		`<input type="checkbox" id="menu-toggle"><label for="menu-toggle"></label>`:     {0, 0},
		`<input type="checkbox" id="done"><label for="done"></label>`:                   {1, 0},
		`<nav><input type="checkbox" id="p"></nav>`:                                     {1, 0},
		`<nav><form><input type="checkbox" id="p"><label for="p"></label></form></nav>`: {1, 0},
		`<nav><input type="text" id="p"><label for="p"></label></nav>`:                  {1, 0},
		`<a class="a2a_dd addtoany_share" href="https://share.test/share"></a>`:         {0, 0},
		`<a class="a2a_dd" href="https://share.test/share"><img src="/a.png"></a>`:      {0, 1},
		`<a class="card" href="https://share.test/share"></a>`:                          {0, 1},
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(html))
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]int{p.Accessibility.Controls.UnlabelledFields, p.Accessibility.UnlabelledLinksCount}; got != want {
			t.Error(html, got)
		}
	}
}

func TestShortTitlesInWideScripts(t *testing.T) {
	for title, want := range map[string]bool{"山田花書店": false, "書店": true, "Shop": true, "Shop 書店": true, "A good title here": false} {
		got := slices.ContainsFunc(localIssues(t, "<title>"+title+"</title><p>Text"), func(i seo.DetectedIssue) bool { return i.Code == IssueCodeTitleTooShort })
		if got != want {
			t.Error(title, got)
		}
	}
}

func TestTextBesideTheContent(t *testing.T) {
	words := strings.Repeat("word ", 310)
	for body, want := range map[string]bool{
		"<p>" + words:                                                       true,
		"<aside>" + words + "</aside><p>Text":                               false,
		`<div class="sidebar">` + words + "</div><p>Text":                   false,
		`<div id="site-cookie-notice">` + words + "</div><p>Text":           false,
		`<div class="sidebar"><main>` + words + "</main></div>":             true,
		`<body class="cookie-banner"><p>` + words:                           true,
		"<main><h1>Empty</h1></main><div>" + words + "</div>":               false,
		"<div hidden><main>" + words + "</main></div><p>Text":               false,
		"<div hidden><main>Old</main></div><main>" + words + "</main>":      true,
		`<div role="main" class="cookie-policy">` + words + "</div>":        true,
		`<div role="main" class="cookie-notice">` + words + "</div>":        true,
		`<div class="cookie-policy">` + words + "</div>":                    true,
		"<noscript><main>" + words + "</main></noscript><p>Text":            false,
		"<noscript><main>Old</main></noscript><main>" + words + "</main>":   true,
		`<div class="cookie-policy no-sidebar">` + words + "</div>":         true,
		`<div class="cookie-bar">` + words + "</div><p>Text":                false,
		`<section class="informed-consent">` + words + "</section>":         true,
		`<div class="x-consent x-consent-popup">` + words + "</div><p>Text": false,
		"<h1>One</h1><h1>Two</h1><p>" + words:                               false,
	} {
		got := slices.ContainsFunc(localIssues(t, body), func(i seo.DetectedIssue) bool { return i.Code == IssueCodeAnswerReadinessWeak })
		if got != want {
			t.Error(body[:40], got)
		}
	}
}

func TestLooseLabels(t *testing.T) {
	const note = "A label is beside it, but the code does not connect them"
	for body, want := range map[string]bool{
		`<label>View as</label><select name="v"></select>`:                      true,
		`<label for="wrong"><input type="checkbox" id="right"> I agree</label>`: true,
		`<label for="other">City</label><input name="v"><input id="other">`:     false,
		`<label><select name="v"><option>One</option></select></label>`:         false,
		`<label hidden>City</label><input name="v">`:                            false,
		`<label style="display:none">City</label><input name="v">`:              false,
		`<label></label><input name="v">`:                                       false,
		`<p>View as</p><input name="v">`:                                        false,
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		e := p.Accessibility.Elements[IssueCodeUnlabelledFormField]
		if len(e) != 1 || strings.Contains(e[0], note) != want {
			t.Error(body, e)
		}
	}
}

func TestExamplesShowTheCause(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<main id="right"><main id="extra"></main></main>
		<a href="/photos"></a><a href="/photos">Photos</a><a href="/help"><img src="/a.png" alt=""></a>`))
	if err != nil {
		t.Fatal(err)
	}
	e := p.Accessibility.Elements
	if m, l := e[IssueCodeMultipleMainLandmarks], e[IssueCodeUnlabelledLink]; len(m) != 1 || !strings.Contains(m[0], "extra") || len(l) != 2 || !strings.Contains(l[0], "/help") {
		t.Error(e)
	}
}

func TestSameElementReadsEachTag(t *testing.T) {
	for example, locator := range map[string]string{
		`<select name="v" class="b a"> no name`:           `select.a.b[name="v"]`,
		`<main class="x"> no name`:                        `main.x`,
		`<img class="logo" src="/a.png"> no text`:         `img.logo`,
		`<input id="q" type="text"> no name` + LooseLabel: `input#q`,
	} {
		if !SameElement(example, locator) || SameElement(example, "p.other") {
			t.Error(example)
		}
	}
}

func TestWarningLinksComeFirst(t *testing.T) {
	const twin, script = `<a href="/photos"></a><a href="/photos">Photos</a>`, `<a href="#" class="menu"></a><a href="#">Menu</a>`
	for body, want := range map[string][]string{
		twin + script: {"menu", "/photos"},
		`<a href="/one"></a>` + twin + `<a href="/photos"></a><a href="/two"></a>`: {"/one", "/two", "/photos"},
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		got := p.Accessibility.Elements[IssueCodeUnlabelledLink]
		if len(got) != len(want) {
			t.Fatal(got)
		}
		for i := range want {
			if !strings.Contains(got[i], want[i]) {
				t.Error(got)
			}
		}
	}
}

func TestShareImageMustBeAnAddress(t *testing.T) {
	for raw, bad := range map[string]bool{
		"https://site.test/a.jpg": false, "/a.jpg": false, "https://site.test/my photo.jpg": false,
		"https://site.test||": true, "https://site.test/a.jpg||https://site.test/b.jpg": true, "http://[bad": true, "https://": true, "javascript:void(0)": true, "data:image/png;base64,AA": true, "//cdn.site.test/a.jpg": false,
	} {
		page := IssuePage{URL: "https://site.test/", StatusCode: 200, ContentType: "text/html", OGTags: map[string][]string{"og:image": {raw}}}
		found := false
		for _, i := range NewIssueRuleEngine().pageLocalIssues(page) {
			found = found || i.Code == IssueCodeOGImageMissing
		}
		if found != bad {
			t.Error(raw, found)
		}
	}
	if brokenShareImage(map[string][]string{"og:image": {"a||b", "https://site.test/a.jpg"}}) != "" {
		t.Error("one good picture is enough")
	}
}

func TestSliderArrowsNameThemselves(t *testing.T) {
	for class, want := range map[string]int{"splide__arrow splide__arrow--next": 0, "swiper-button-prev": 0, "swiper-button-buy": 1, "arrow next": 1} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<button class="`+class+`"><svg></svg></button>`))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Accessibility.Controls.UnnamedButtons; got != want {
			t.Error(class, got)
		}
	}
}

// Two lessons can share every word and differ only in what they show.
func TestCopiesShowTheSameMedia(t *testing.T) {
	identity := func(path, body string) PageIdentity {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test"+path, []byte("<title>Lesson</title><main><h1>Lesson</h1>"+strings.Repeat("<p>Watch the lesson and try it at home.</p>", 6)+body+"</main>"))
		if err != nil {
			t.Fatal(err)
		}
		return PageIdentity{URL: "https://site.test" + path, TextHash: p.TextHash, Title: p.Title, TextUnits: 60, Images: p.Images, Media: p.ContentSignals.Media}
	}
	for a, b := range map[string]string{
		`<iframe src="/v/1"></iframe>`: `<iframe src="/v/2"></iframe>`, `<video><source src="1.mp4"></video>`: `<video><source src="2.mp4"></video>`,
		`<object data="1.pdf"></object>`: `<object data="2.pdf"></object>`, `<svg><path d="M0 0"/></svg>`: `<svg><path d="M1 1"/></svg>`,
		`<img src="data:image/png;base64,AAAA" alt="Step">`: `<img src="data:image/png;base64,BBBB" alt="Step">`,
		`<video poster="1.png"></video>`:                    `<video poster="2.png"></video>`, `<svg><use href="#cat"/></svg>`: `<svg><use href="#dog"/></svg>`,
		`<iframe src="/play?v=1"></iframe>`:                                      `<iframe src="/play?v=2"></iframe>`,
		`<iframe src="/play#t=10,20"></iframe>`:                                  `<iframe src="/play#t=30,40"></iframe>`,
		`<iframe src="/view?url=https%3A%2F%2Fsite.test%2Fa%3Fid%3D1"></iframe>`: `<iframe src="/view?url=https%3A%2F%2Fsite.test%2Fb%3Fid%3D2"></iframe>`,
	} {
		one, two, same := identity("/a", a), identity("/b", b), identity("/c", a)
		if keys := PageKeys([]PageIdentity{one, two, same}); keys[one.URL] == keys[two.URL] || keys[one.URL] != keys[same.URL] {
			t.Error(a, keys)
		}
	}
}

// A space in the source of a page does not end an address.
func TestKeyBeforeASpace(t *testing.T) {
	page, err := (&HTMLExtractor{}).Extract(context.Background(), "https://site.test/", []byte(`<meta property="og:image" content="HTTPS://site.test/a.png?token=part1 secret"><meta property="custom:img" name="twitter:image" content="/d.png?token=part1 secret"><meta itemprop="image" content="/i.png?token=part1 secret"><meta name="msapplication-TileImage" content="/t.png?token=part1 secret"><meta name="twitter:image:src" content="/a.png?token=part1 secret"><link rel="canonical" href="/x?token=part1 secret"><link rel="alternate" hreflang="de" href="/de?token=part1 secret"><main><a href="/y?token=part1 secret"></a><a href="/y?token=part1 secret">Go</a><img src="/z.png?token=part1 secret"></main>`))
	page.Links, page.Images = nil, nil // The crawler requests these. Saving hides their keys.
	raw, _ := json.Marshal(page)
	if err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal(err, string(raw))
	}
}

// A description can start with an address and name an email later.
func TestDescriptionStaysWhole(t *testing.T) {
	const text = "https://site.test is our site. Contact info@site.test"
	page, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<meta name="description" content="`+text+`"><meta property="og:description" content="`+text+`">`))
	if err != nil || len(page.MetaTags) != 2 || page.MetaTags[0].Content != text || page.MetaTags[1].Content != text {
		t.Error(err, page.MetaTags)
	}
}

// Editors wrap long lines, also inside an address. Browsers join it again.
func TestLineBreakInAnAddress(t *testing.T) {
	page, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<main><a href=\"/guide/\n\tstart\">Guide</a><a href=\"/x?to\tken=secret\"></a><img src=\"/a\nb.png\"></main>"))
	if err != nil || len(page.Links) != 2 || page.Links[0].URL != "https://site.test/guide/start" || len(page.Images) != 1 || page.Images[0].URL != "https://site.test/ab.png" {
		t.Fatal(err, page.Links, page.Images)
	}
	page.Links, page.Images = nil, nil
	if raw, _ := json.Marshal(page); strings.Contains(string(raw), "secret") {
		t.Fatal(string(raw))
	}
}

// These differ at each address or request, but show the same thing.
func TestCopiesIgnoreWhatNobodySees(t *testing.T) {
	media := func(path, body string) string {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test"+path, []byte("<title>News</title><main>"+body+"</main>"))
		if err != nil {
			t.Fatal(err)
		}
		return p.ContentSignals.Media
	}
	for a, b := range map[string]string{
		`<iframe src="https://like.test/?href=https%3A%2F%2Fsite.test%2Fpost"></iframe>`:   `<iframe src="https://like.test/?href=https%3A%2F%2Fsite.test%2Fpost%3Fref%3Dmenu"></iframe>`,
		`<iframe src="https://like.test/?href=https%3A%2F%2Fsite.test%2Fpost#1"></iframe>`: `<iframe src="https://like.test/?href=https%3A%2F%2Fsite.test%2Fpost#1"></iframe>`,
		`<iframe src="https://video.test/1?si=a&utm_source=x"></iframe>`:                   `<iframe src="https://video.test/1?si=b"></iframe>`,
		`<iframe srcdoc="<script nonce='a1'></script><p>Hi"></iframe>`:                     `<iframe srcdoc="<script nonce='b2'></script><p>Hi"></iframe>`,
		`<svg id="i1"><path d="M0 0" fill="url(#g1)"/></svg>`:                              `<svg id="i2"><path d="M0 0" fill="url(#g2)"/></svg>`,
	} {
		if media("/post", a) != media("/post?ref=menu", b) {
			t.Error(a)
		}
	}
}

// Each site writes the address of the vocabulary in its own way.
func TestSpellingsOfTheVocabulary(t *testing.T) {
	for context, want := range map[string]bool{
		`"https://schema.org"`: true, `"http://www.schema.org/"`: true, `"schema.org"`: true, `"//schema.org"`: true, `" HTTPS://Schema.org/ "`: true,
		`{"@vocab":"http://schema.org/"}`: true, `{"s":"https://schema.org/","@vocab":"s:"}`: true, `["https://schema.org",{"kind":"@type"}]`: true,
		`["https://schema.org",{"kind":"@type","sort":"@type"}],"kind":"Product","sort":"Offer"`: true, `"https://example.org/terms"`: false, `"https://notschema.org"`: false,
	} {
		body := `,"@type":"Product","name":"Boat"}`
		if strings.Contains(context, `"sort"`) {
			body = `,"name":"Boat"}` // The type stands under another word.
		}
		p := entityFixture(t, []string{`{"@context":` + context + body}, "<p>Boat</p>")
		if got := len(p.Nodes) > 0 && slices.Equal(p.Nodes[0].Types, []string{"Product"}) && p.Nodes[0].Vocabulary != "unsupported"; got != want {
			t.Error(context, p.Nodes)
		}
	}
}

// Only the part that a script fills may hold template text.
func TestTemplateTextOutsideOfAnApp(t *testing.T) {
	for page, want := range map[string]string{
		`<main><h1>{{ page.title }}</h1></main>`:                                                                                      "h1",
		`<main><h1>Tides</h1><h2>{{ page.part | escape }}</h2></main>`:                                                                "heading",
		`<main x-data="{on:1}"><button @click="on=0" :class="x">Menu</button><h1>{{ page.title }}</h1></main>`:                        "h1",
		`<div><h1>{{ page.title }}</h1></div><div><p v-if="on">Menu</p></div>`:                                                        "h1",
		`<script src="/app.js"></script><main v-cloak><h1>{{ page.title }}</h1></main>`:                                               "",
		`<div id="app"><h1>{{ page.title }}</h1></div><script src="/app.js"></script>`:                                                "",
		`<main><h1>Tides</h1><img src="/a.png" alt="{{ image.alt }}"></main>`:                                                         "image_alt",
		`<main ng-app="shop"><h1>{{ page.title }}</h1></main>`:                                                                        "h1",
		`<h1>Rules | dates</h1><img src="/a.png" alt="|"><h2>Liquid template syntax for {{ item.name | escape }}</h2>`:                "",
		`<h1>Variable rate mortgages in {{ city.name }}</h1>`:                                                                         "h1",
		`<h1>Using the variable {{ city.name }} in headings</h1>`:                                                                     "",
		`<h1>Resume templates for {{ job.title | escape }}</h1>`:                                                                      "h1",
		`<script src="/app.js"></script><main ng-app="shop"><h1>{{ page.title }}</h1><img src="/a.png" alt="{{ image.alt }}"></main>`: "",
		`<main><h1>How to write {{ in a template</h1></main>`:                                                                         "",
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<title>Tide tables</title><body>"+page))
		if err != nil {
			t.Fatal(err)
		}
		in := IssuePage{URL: "https://site.test/", StatusCode: 200, ContentType: "text/html", Title: p.Title, H1: p.H1, Images: p.Images, ContentSignals: p.ContentSignals}
		fields, _ := detectTemplateVariableLeaks(in)
		if strings.Join(fields, ",") != want {
			t.Error(page, fields)
		}
	}
}

func TestTitleThatShowsNothing(t *testing.T) {
	for title, want := range map[string]string{"": IssueCodeMissingTitle, "\u200b": IssueCodeMissingTitle, "\u00a0 \ufeff": IssueCodeMissingTitle, "Opening hours of the harbour": ""} {
		if code, _ := TitleProblem(title); code != want {
			t.Errorf("%q: %s", title, code)
		}
	}
}
