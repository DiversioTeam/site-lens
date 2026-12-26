package extract

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func visitorPage(t *testing.T, html string) IssuePage {
	t.Helper()
	p := completeIssuePage(1, "https://site.test/start", "", "")
	d, err := NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	p.Title, p.MetaDescription, p.OGTags = d.Title, d.MetaDescription, d.OGTags
	p.H1, p.H2, p.H3, p.MainText, p.H1Count = d.H1, d.H2, d.H3, d.MainText, d.H1Count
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
	for _, attr := range []string{"v-show", ":src", "@click", "ng-model", "data-ng-app", "data-bind", "v-cloak", "id=app"} {
		checkVisitorRule(t, "<h2>{{cart.item}}</h2><p>{{amount}}</p><div "+attr+"></div><script src=/app.js></script>", IssueCodeTemplateVariableLeak, "")
	}
	for html, want := range map[string]string{
		// These never fill in such a name in the browser.
		"<h1>{{item}}</h1><div id=__next>": "warning", "<h1>{{item}}</h1><div id=root>": "warning", "<h1>{{item}}</h1><div x-data>": "warning",
		"<h1>{{item}}</h1>": "warning", "<title>{{ title }}</title>": "error",
		// Text can teach the syntax. It proves nothing.
		"<p>Write {{ user.name }} or [[ -f file ]].</p>":           "",
		"<title>{{name}}</title><div v-show>":                      "error",
		"<meta property=og:title content='{{name}}'><div v-show>":  "error",
		"<meta property=og:image content='{{image}}'><div v-show>": "warning",
		"<h2 v-show>%%title%%</h2>":                                "warning",
	} {
		checkVisitorRule(t, html, IssueCodeTemplateVariableLeak, want)
	}
}

func TestNavigationBeforeContent(t *testing.T) {
	links := strings.Repeat("<a href='/'>Link</a> ", 6)
	list := "<ul>" + strings.Repeat("<li><a href='/'>Link</a>", 6) + "</ul>"
	for html, want := range map[string]string{
		"<p>Hello</p>": "info", "<nav>Menu</nav>": "info", "<header><a href='/'>Home</a></header>": "info",
		"<nav>" + links + "</nav>": "warning", "<div role=navigation>" + links + "</div>": "warning", "<h1>Title</h1><header>" + links + "</header>": "warning",
		list + "<h1>Title": "warning", "<p>Free delivery</p>" + list: "warning", "<p>" + strings.Repeat("story ", 30) + "</p>" + list: "info",
	} {
		checkVisitorRule(t, html, IssueCodeMainLandmarkMissing, want)
	}
}

func TestFalseGuide(t *testing.T) {
	for _, status := range []int{200, 302} {
		issues := NewIssueRuleEngine().EvaluateSiteAIReadiness(1, seo.SiteAIReadiness{BaseURL: "https://site.test/", LLMSTxtStatus: status, LLMSTxtBytes: 30, LLMSTxtKind: "html"})
		if len(issues) != 1 || issues[0].Code != IssueCodeLLMSTxtMissing {
			t.Error(status, issues)
		}
	}
}

func TestTypedFeed(t *testing.T) {
	d, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<a href="/news" type="application/atom+xml">News</a>`))
	if err != nil || d.InternalLinksCount != 1 || !d.Links[0].Feed {
		t.Error(err, d.Links)
	}
}

func TestRefreshPages(t *testing.T) {
	const tag = "<meta http-equiv=ReFrEsH content="
	for html, want := range map[string]string{
		"<base href='/folder/'>" + tag + `"10; URL = 'new'">`: "/folder/new",
		tag + "0;/new>": "/new", tag + "\"0.5; url=/next\">": "/next",
		tag + "\"11;url=/slow\">": "", tag + "2>": "", tag + "0;url=#here>": "",
		"<noscript>" + tag + "0;/skip></noscript><template>" + tag + "0;/skip></template>" + tag + "0;/new>": "/new",
		tag + "abc>" + tag + "0;/one>" + tag + "0;/two>":                                                     "/one",
		tag + "0;/start#new>" + tag + "0;/two>":                                                              "",
	} {
		p := visitorPage(t, html)
		issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{p})
		if want != "" {
			if len(issues) != 1 || issues[0].Code != "meta_refresh_redirect" || issues[0].Severity != "warning" || !strings.Contains(issues[0].Details, "https://site.test"+want) {
				t.Errorf("%s got %d issues starting %v", html, len(issues), issues[0])
			}
		} else {
			for _, i := range issues {
				if i.Code == "meta_refresh_redirect" {
					t.Error(html, i)
				}
			}
		}
	}
}

func TestNoindexMinority(t *testing.T) {
	a := visitorPage(t, "<p>Start")
	b := a
	b.URL += "/archive"
	b.RobotsMeta = "noindex"
	c := a
	c.URL += "/other"
	c.RobotsHeader = ParseRobotsDirectives("noindex")
	for _, tc := range []struct {
		pages []IssuePage
		want  seo.IssueSeverity
	}{
		{[]IssuePage{a, b}, "info"}, {[]IssuePage{a, c}, "info"}, {[]IssuePage{a, b, c}, "warning"},
	} {
		for _, i := range NewIssueRuleEngine().AnalyzePages(tc.pages) {
			if strings.Contains(i.Code, "noindex") && i.Severity != tc.want {
				t.Error(i.Code, i.Severity, tc.want)
			}
		}
	}
}

func TestNoindexStart(t *testing.T) {
	a := visitorPage(t, "<p>Start")
	a.RobotsMeta = "noindex"
	b := a
	b.URL += "/more"
	b.RobotsMeta = ""
	for _, i := range NewIssueRuleEngine().AnalyzePagesWithOptions([]IssuePage{b, a}, IssueAnalysisOptions{StartURL: a.URL}) {
		if i.Code == "noindex_robots_meta" && i.Severity == "warning" {
			return
		}
	}
	t.Fatal("missing start page warning")
}

func TestAliasGroupEvidence(t *testing.T) {
	var pages []IssuePage
	for j := range 5 {
		p := visitorPage(t, "<h1>Title</h1><h3 id=skip>Skip</h3>")
		p.TextHash = strings.Repeat("a", 64)
		p.WordCount = 90
		p.URL += string(rune('a' + j))
		p.CanonicalURL = ""
		if j == 0 {
			p.RobotsMeta = "noindex"
		}
		pages = append(pages, p)
	}
	aliases, skips := 0, 0
	for _, i := range NewIssueRuleEngine().AnalyzePages(pages) {
		switch i.Code {
		case "page_alias":
			aliases++
			if i.Title != "The same page has 4 addresses" || !strings.Contains(i.Details, pages[4].URL) || strings.Contains(i.Details, pages[0].URL) {
				t.Error(i)
			}
		case "heading_level_skip":
			skips++
			if i.Severity != "warning" {
				t.Error(i)
			}
		}
	}
	if aliases != 1 || skips != 5 {
		t.Fatal(aliases, skips)
	}
}

func TestEmptyRefresh(t *testing.T) {
	for _, value := range []string{"0;url=", "0;URL = ", "0; url=''", "0; url=  ", "0;"} {
		checkVisitorRule(t, `<meta http-equiv="refresh" content="`+value+`">`, "meta_refresh_redirect", "")
	}
}
