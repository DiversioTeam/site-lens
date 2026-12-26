package extract

import (
	"strings"
	"testing"
)

func visitorPage(t *testing.T, html string) IssuePage {
	t.Helper()
	p := completeIssuePage(1, "https://site.test/start", "", "")
	d, err := NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	p.Title, p.MetaDescription, p.OGTags = d.Title, d.MetaDescription, d.OGTags
	p.H1, p.H2, p.H3, p.MainText = d.H1, d.H2, d.H3, d.MainText
	p.Accessibility, p.ContentSignals = d.Accessibility, d.ContentSignals
	return p
}
func checkVisitorRule(t *testing.T, html, code, want string) {
	t.Helper()
	var got string
	for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{visitorPage(t, html)}) {
		if i.Code == code {
			got = string(i.Severity)
		}
	}
	if got != want {
		t.Errorf("%s: %s = %q want %q", html, code, got, want)
	}
}
func TestClientBindings(t *testing.T) {
	for _, attr := range []string{"v-show", ":src", "@click", "ng-model", "x-data", "x-show", "data-ng-app", "data-bind", "v-cloak", "id=app", "id=__next"} {
		checkVisitorRule(t, "<h2>{{cart.item}}</h2><p>[[amount]]</p><div "+attr+">", IssueCodeTemplateVariableLeak, "")
	}
	for html, want := range map[string]string{
		"<h1>{{item}}</h1>": "warning", "<p>[[amount]]</p>": "warning",
		"<title>[[name]]</title><div v-show>":                      "error",
		"<meta property=og:title content='{{name}}'><div v-show>":  "error",
		"<meta property=og:image content='{{image}}'><div v-show>": "warning",
		"<h2 v-show>%%title%%</h2>":                                "warning",
	} {
		checkVisitorRule(t, html, IssueCodeTemplateVariableLeak, want)
	}
}
func TestNavigationBeforeContent(t *testing.T) {
	list := "<ul>" + strings.Repeat("<li><a href='/'>Link</a>", 6) + "</ul>"
	for html, want := range map[string]string{
		"<p>Hello</p>": "info", "<nav>Menu</nav>": "warning", "<div role=navigation>Links": "warning",
		"<header><a href='/'>Home</a></header>": "warning", list + "<h1>Title": "warning", "<p>Story</p>" + list: "info",
	} {
		checkVisitorRule(t, html, IssueCodeMainLandmarkMissing, want)
	}
}
