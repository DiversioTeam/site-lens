package extract

import (
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func severity(t *testing.T, code, page string) (seo.IssueSeverity, string) {
	t.Helper()
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	in := IssuePage{URL: "https://site.test/", StatusCode: 200, ContentType: "text/html", Accessibility: p.Accessibility}
	for _, i := range NewIssueRuleEngine().pageLocalIssues(in) {
		if i.Code == code {
			return i.Severity, i.Details
		}
	}
	return "", ""
}

// The field is a note only if a rule of the page itself surely hides it.
func TestHiddenByOwnStyle(t *testing.T) {
	const field = `<div id="box" class="pop up" data-state="shut"><p><input type="range" class="slider"></p></div>`
	for css, hidden := range map[string]bool{
		".pop{display:none}":                                               true,
		".pop{visibility:hidden}":                                          true,
		".pop{visibility:collapse;opacity:0}":                              true,
		"/* .x{ */ .pop { DISPLAY : NONE !important }":                     true,
		"#box .slider{display:none}":                                       true,
		"div.pop > p{display:none}":                                        true,
		"div.pop > input{display:none}":                                    false,
		"[data-state=shut]{display:none}":                                  true,
		`[data-state^="sh"] input{display:none}`:                           true,
		"[data-state=open]{display:none}":                                  false,
		".other,.up{display:none}":                                         true,
		"@media screen{.pop{display:none}}":                                true,
		"@media print{.pop{display:none}}":                                 false,
		"@media (max-width:600px){.pop{display:none}}":                     false,
		"@supports (display:grid){.pop{display:none}}":                     false,
		".pop{display:none}@media (min-width:9px){.pop{display:block}}":    false,
		".pop{display:none}@media print{.pop{display:block}}":              true,
		".pop{display:none}.pop{display:block}":                            false,
		".pop{display:block}.pop{display:none}":                            true,
		"#box{display:block}.pop{display:none}":                            false,
		"#box{display:block}.pop{display:none!important}":                  true,
		".pop{display:none}.pop.open{display:block}":                       true,
		".pop{display:none}.pop:hover{display:block}":                      true,
		".pop{display:none}.pop:not(.shut){display:block}":                 false,
		".pop:not(.open){display:none}":                                    false,
		".pop::before{display:none}":                                       false,
		".pop{visibility:hidden}.slider{visibility:visible}":               false,
		".pop{display:none}.slider{visibility:visible}":                    true,
		"[x-cloak],.no-js .pop{display:none}":                              false,
		"@import url(a.css);@font-face{src:url('}')}.pop{display:none}":    true,
		"p + .pop{display:none}":                                           false,
		".pop{display:none":                                                true,
		".pop{content:'}';display:none}":                                   true,
		"}}}.pop{":                                                         false,
		"body{display:none}":                                               false,
		`.po\70{display:none}`:                                             true,
		".pop{display:none}@media\n(min-width:9px){.pop{display:block}}":   false,
		".pop{display:none}@media\tscreen{.pop{display:block}}":            false,
		".pop{display:none}@supports\n(display:grid){.pop{display:block}}": false,
		".pop{display:none;@media (min-width:9px){display:block}}":         false,
		".pop{display:none;@media print{display:block}}":                   true,
		".pop{display:none;.child{color:red}display:block}":                false,
		".pop{.child{color:red}display:none}":                              true,
		".pop{display:none}div{.pop{display:block}}":                       false,
		".pop{display:none}.up{&.pop{display:block}}":                      false,
		".pop{display:none;&:hover{display:block}}":                        true,
		".pop{display:none;&.open{display:block}}":                         true,
		"#box.pop{display:none}main{& ~ .pop{display:block}}":              false,
		".x{.pop{display:none}}":                                           false,
		".pop{display:none}.pop{all:unset}":                                false,
		".pop{all:unset}.pop{display:none}":                                true,
		".pop{display:none;all:initial}":                                   false,
		".pop{visibility:hidden}.pop{all:revert}":                          false,
		".pop{display:none!important}.pop{all:unset}":                      true,
		"": false,
	} {
		got, details := severity(t, IssueCodeUnlabelledFormField, "<style>"+css+"</style><main>Text</main>"+field)
		if got == "" || (got == seo.IssueInfo) != hidden || strings.Contains(details, HiddenByStyle) != hidden {
			t.Errorf("%q: %s %s", css, got, details)
		}
	}
}

func TestHiddenAndVisibleCauses(t *testing.T) {
	const css = "<style>.pop{display:none}</style>"
	for page, want := range map[string]seo.IssueSeverity{
		css + `<div class=pop><button></button></div>`:                                                                seo.IssueInfo,
		css + `<div class=pop><button></button></div><button class=go></button>`:                                      seo.IssueWarning,
		`<noscript>` + css + `</noscript><div class=pop><button></button></div>`:                                      seo.IssueWarning,
		`<style media=print>.pop{display:none}</style><p class=pop><button></button>`:                                 seo.IssueWarning,
		css + `<p class=pop style="display:block"><button></button>`:                                                  seo.IssueWarning,
		`<style>.pop{display:none!important}</style><p class=pop style="display:block ! important"><button></button>`: seo.IssueWarning,
		css + `<p class=pop style="all:unset"><button></button>`:                                                      seo.IssueWarning,
		css + `<div class=pop><main><button></button></main></div>`:                                                   seo.IssueWarning,
	} {
		if got, details := severity(t, IssueCodeUnnamedButton, page); got != want {
			t.Error(page, got, details)
		}
	}
	for page, want := range map[string]seo.IssueSeverity{
		css + `<div class=pop><a href="#"></a></div>`:                                       seo.IssueInfo,
		css + `<div class=pop><a href="#"></a></div><a href="/a"></a>`:                      seo.IssueWarning,
		css + `<div class=pop><a href="#"></a></div><a href="/a"></a><a href="/a">Name</a>`: seo.IssueInfo,
	} {
		if got, details := severity(t, IssueCodeUnlabelledLink, page); got != want || !strings.Contains(details, HiddenByStyle+"1") {
			t.Error(page, got, details)
		}
	}
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(css+`<div class=pop><button class=close></button></div><button class=go></button>`))
	if err != nil {
		t.Fatal(err)
	}
	if e := p.Accessibility.Elements[IssueCodeUnnamedButton]; len(e) != 1 || !strings.Contains(e[0], `"go"`) {
		t.Error(e)
	}
}

func TestHiddenHeadingsLeaveTheOutline(t *testing.T) {
	for css, want := range map[string]int{"": 1, ".done{display:none}": 0} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<style>"+css+"</style><h1>Team</h1><div class=done><h3>Thanks</h3></div><h2>Games</h2>"))
		if err != nil {
			t.Fatal(err)
		}
		if got := len(p.Accessibility.HeadingLevelSkips); got != want {
			t.Error(css, p.Accessibility.HeadingLevelSkips)
		}
	}
}

// A hostile page must not hold up a crawl. After the limit nothing is hidden.
func TestStyleRulesHaveALimit(t *testing.T) {
	deep := strings.Repeat("<div>", 400)
	for css, body := range map[string]string{
		strings.Repeat("div div div div div .x{display:none}", 2000): deep,
		strings.Repeat(".x{display:none}", 20_000):                   "",
		strings.Repeat(".y .x{visibility:hidden}", 20_000):           deep,
	} {
		root, err := html.Parse(strings.NewReader("<style>" + css + "</style>" + body + strings.Repeat(`<button class="x"></button>`, 20_000)))
		if err != nil {
			t.Fatal(err)
		}
		s := readStyles(root)
		last := false
		for n := range root.Descendants() {
			if n.Data == "button" {
				last = s.hides(n)
			}
		}
		if last || s.steps > maxStyleSteps+1000 {
			t.Error(css[:30], last, s.steps)
		}
	}
}

func TestBuilderClassesNameNothing(t *testing.T) {
	for page, want := range map[string]string{
		`<button class="elementor-button size-large"></button>`:       "",
		`<footer><button class="elementor-button"></button></footer>`: "button.elementor-button",
		`<button class="elementor-button basket"></button>`:           "button.basket.elementor-button",
		`<button id="buy" class="elementor-button"></button>`:         "button#buy.elementor-button",
	} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(page))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Accessibility.Locators[IssueCodeUnnamedButton]; len(got) != 1 || got[0] != want {
			t.Error(page, got)
		}
	}
}

// A button's empty value is the fault. A field's value is private.
func TestEmptyButtonValueIsShown(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<input type="submit" value=" "><input type="text" value="secret">`))
	if err != nil {
		t.Fatal(err)
	}
	e := p.Accessibility.Elements
	if s := strings.Join(e[IssueCodeUnnamedButton], ""); !strings.Contains(s, `value=""`) {
		t.Error(s)
	}
	if s := strings.Join(e[IssueCodeUnlabelledFormField], ""); strings.Contains(s, "value") {
		t.Error(s)
	}
}

func FuzzPageStyles(f *testing.F) {
	for _, s := range []string{".a{display:none}", ".a{&.b{@media x{display:block}}c{", "@media x{.a>b+c~d{display:none}}", `[a="b"]:not(.c)\`, "a{b:'", "/*", ".\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, css string) {
		if len(css) > 10_000 {
			t.Skip()
		}
		s := newPageStyles()
		s.parse(stripComments(css), false, 0, 0)
	})
}

// Words that a rule hides give no name. That is a warning for a control that
// people can see, and only a note for one that the same rule hides.
func TestNameHiddenByARule(t *testing.T) {
	const css = "<style>.off{display:none}</style>"
	for page, want := range map[string]seo.IssueSeverity{
		"<button>Buy</button>": "", "<button><span class=off>Buy</span></button>": seo.IssueWarning, "<button class=off></button>": seo.IssueInfo, "<button></button>": seo.IssueWarning,
	} {
		if got, details := severity(t, IssueCodeUnnamedButton, css+"<main><h1>Shop</h1>"+page+"</main>"); got != want {
			t.Error(page, got, details)
		}
	}
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(css+"<main>One</main><main class=off>Two</main>"))
	if err != nil || p.Accessibility.MainLandmarkCount != 1 {
		t.Error(err, p.Accessibility.MainLandmarkCount)
	}
}

func TestSplitRules(t *testing.T) {
	const page = "<main><h1>Shop</h1><button class=x></button></main><style>@keyframes in{to{visibility:visible}}.x{visibility:hidden}"
	if got, _ := severity(t, IssueCodeUnnamedButton, page+".x{animation:in 1s forwards}</style>"); got != seo.IssueWarning {
		t.Error("an animation can show it", got)
	}
	if got, _ := severity(t, IssueCodeUnnamedButton, page+"</style>"); got != seo.IssueInfo {
		t.Error(got)
	}
}

// Later layers win. The order of a layer inside another counts there only.
func TestLayersKeepTheirPlace(t *testing.T) {
	for css, want := range map[string]seo.IssueSeverity{
		"@layer a{.x{display:none}} @layer b{.x{display:block}}":                         seo.IssueWarning,
		"@layer b,a; @layer a{.x{display:none}} @layer b{.x{display:block}}":             seo.IssueInfo,
		"@layer a{@layer b{.x{display:block} @layer c{.x{display:none}}}}":               seo.IssueWarning,
		"@layer a{@layer b{.x{display:block}} @layer c{.x{display:none}}}":               seo.IssueInfo,
		"@layer a{@layer one{.x{display:none}}} @layer b{@layer one{.x{display:block}}}": seo.IssueWarning,
		".x{visibility:hidden} .x{animation-delay:1s}":                                   seo.IssueInfo,
		".x{visibility:hidden} .x{animation:in 1s forwards;animation:none}":              seo.IssueWarning,
		".x{visibility:hidden;-webkit-animation:in 1s forwards}":                         seo.IssueWarning,
	} {
		if got, _ := severity(t, IssueCodeUnnamedButton, "<style>"+css+"</style><main><h1>Shop</h1><button class=x></button></main>"); got != want {
			t.Error(css, got)
		}
	}
	// The rule moves it and the attribute hides it. No other rule is there.
	if got, _ := severity(t, IssueCodeUnnamedButton, `<style>.x{animation:in 1s forwards}</style><main><h1>Shop</h1><button class=x style="visibility:hidden"></button></main>`); got != seo.IssueWarning {
		t.Error(got)
	}
	// Nothing moves while display is none.
	if got, _ := severity(t, IssueCodeUnnamedButton, `<style>.x{display:none;animation:in 1s forwards}</style><main><h1>Shop</h1><button class=x style="animation:in 1s"></button></main>`); got != seo.IssueInfo {
		t.Error(got)
	}
	for style, want := range map[string]seo.IssueSeverity{"visibility:hidden;animation:in 1s": seo.IssueWarning, "visibility:hidden": ""} {
		if got, _ := severity(t, IssueCodeUnnamedButton, `<main><h1>Shop</h1><button style="`+style+`"></button></main>`); got != want {
			t.Error(style, got)
		}
	}
}
