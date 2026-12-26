package extract

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func extractPage(t *testing.T, page string) IssuePage {
	t.Helper()
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(page))
	if err != nil {
		t.Fatal(err)
	}
	return IssuePage{URL: "https://site.test/", StatusCode: 200, ContentType: "text/html", Title: p.Title, H1: p.H1, H1Count: p.H1Count,
		H2: p.H2, WordCount: p.WordCount, MainText: p.MainText, Images: p.Images, Accessibility: p.Accessibility, ContentSignals: p.ContentSignals}
}

// Each nested block repeats the whole list of selectors. A page of 40 KB once
// needed gigabytes.
func TestNestedStylesStaySmall(t *testing.T) {
	for _, block := range []string{"@layer{display:block}", "@media{display:none}", "&{display:block}", "b{c{d{e{display:block}}}}"} {
		s := newPageStyles()
		s.parse(strings.Repeat("a,", 5000)+"a{"+strings.Repeat(block, 1500)+"}", false, 0, 0)
		stored := 0
		for _, rules := range s.rules {
			for _, list := range rules {
				stored += len(list)
			}
		}
		if stored > 2*maxStyleRules+2 {
			t.Error(block, stored)
		}
	}
	s := newPageStyles()
	s.parse("."+strings.Repeat("a", 1<<20)+"{"+strings.Repeat("@layer{display:block}", 20_000)+"}", false, 0, 0)
	if s.text > maxStyleText+2<<20 {
		t.Error(s.text)
	}
}

func TestStyleDoubtsMeanVisible(t *testing.T) {
	const button = `<button class="reveal"></button>`
	for css, want := range map[string]string{
		"@layer utilities{.reveal{display:none}}":                       "info",
		"@layer utilities{.reveal{display:none}} button{display:block}": "warning",
		"@media print{@layer utilities{.reveal{display:none}}}":         "warning",
		"@supports (x:y){@layer utilities{.reveal{display:none}}}":      "warning",
		".reveal{visibility:hidden;animation:show .4s forwards}":        "warning",
		".reveal{visibility:hidden;animation-name:show}":                "warning",
		".reveal{visibility:hidden;animation:none}":                     "info",
		".reveal{visibility:hidden}":                                    "info",
	} {
		if got, _ := severity(t, IssueCodeUnnamedButton, "<style>"+css+"</style>"+button); string(got) != want {
			t.Errorf("%s: %q want %q", css, got, want)
		}
	}
}

func TestStyleAttributeLastValueWins(t *testing.T) {
	for style, hidden := range map[string]bool{
		"display: none": true, "display:none;display:block": false, "display:block;display:none": true,
		"display:none ! important;display:block": true, "display:none !important": true, "visibility: collapse": true,
		"display:none;display:": true, "color:red": false, "display:block!important;display:none": false,
	} {
		p := extractPage(t, `<div style="`+style+`"><h1>Title</h1></div>`)
		if (p.H1Count == 0) != hidden {
			t.Error(style, p.H1Count)
		}
	}
}

func TestClosedPopupIsNoSecondHeading(t *testing.T) {
	const css = "<style>.pop{display:none}</style>"
	popup := `<div class="pop"><h1>Sign up</h1></div>`
	for page, want := range map[string]string{css + popup + "<main><h1>Shop</h1></main>": "Shop", css + "<main><h1>Shop</h1></main>" + popup: "Shop", css + `<h1 class="pop">Logo</h1>`: ""} {
		if p := extractPage(t, page); p.H1 != want || p.H1Count != min(1, len(want)) {
			t.Error(page, p.H1, p.H1Count)
		}
	}
	p := extractPage(t, css+"<main><h1>Shop</h1><h2>Products</h2><h3>Shoes</h3></main>"+popup+"<footer><h3>Contact</h3></footer>")
	if skips := p.Accessibility.HeadingLevelSkips; len(skips) != 0 || p.H1Count != 1 {
		t.Error("a closed popup broke the outline", skips)
	}
}

func TestNamesInsideDrawingGroups(t *testing.T) {
	for svg, unnamed := range map[string]int{
		"<g><title>Search</title><path/></g>": 0, "<path><title>Search</title></path>": 0, `<use aria-label="Search"/>`: 0, "<g><g><text>Next</text></g></g>": 0, "<title>Go</title>": 0,
		"<g><path/></g>": 1, "<defs><title>Icon</title></defs>": 1, "<symbol><text>x</text></symbol>": 1, "<g><desc>Drawing</desc></g>": 1,
	} {
		p := extractPage(t, "<button><svg>"+svg+"</svg></button>")
		if got := p.Accessibility.Controls.UnnamedButtons; got != unnamed {
			t.Error(svg, got)
		}
	}
}

func TestWaitingNotices(t *testing.T) {
	for text, want := range map[string]bool{
		"Loading…": true, "Loading your dashboard": true, "Please wait, loading": true, "Please wait, loading your dashboard": true, "Please wait a moment": true, "Wird geladen ...": true, "جارٍ التحميل…": true, "読み込み中": true, "...": true,
		"No loading dock deliveries today": false, "Downloading": false, "Unloading bay": false, "Loading dock open 9am to 6pm": false, "Loading dock open": false, "Unloading zone": false, "Loading photos…": true, "Closed today": false,
	} {
		if got := loadingText(text, false); got != want {
			t.Error(text, got)
		}
	}
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<div id="root"><svg><circle r="2"/></svg>Loading…</div><script src="/a.js"></script>`))
	if err != nil {
		t.Fatal(err)
	}
	root, _ := html.Parse(strings.NewReader(`<div id="root"><svg><circle r="2"/></svg>Loading…</div><script src="/a.js"></script>`))
	if !scriptOnly(root, &p) {
		t.Error("a spinner is no content")
	}
	for heading, want := range map[string]bool{"Loading…": true, "Loading dock": false} {
		p := extractPage(t, `<div id="root"><h1>`+heading+`</h1></div><script src="/a.js"></script>`)
		if p.ContentSignals.ScriptOnly != want {
			t.Error(heading, p.ContentSignals.ScriptOnly)
		}
	}
}

func TestSecondVocabularyKeepsTheFirst(t *testing.T) {
	c := entityContext{}
	for _, ctx := range [][]any{{"https://schema.org", "https://w3id.org/security/v1"}, {"https://w3id.org/security/v1", "https://schema.org"}} {
		if got := c.with(ctx, 0); got.vocab != "schema.org" {
			t.Error(ctx, got.vocab)
		}
	}
	for _, ctx := range []any{"https://other.test/", []any{"https://schema.org", map[string]any{"@vocab": "https://other.test/"}}} {
		if got := c.with(ctx, 0); got.vocab != "unsupported" {
			t.Error(ctx, got.vocab)
		}
	}
}

func TestCopiesThatAgreeOnAnotherPage(t *testing.T) {
	page := func(url, canonical string) IssuePage { return IssuePage{URL: url, CanonicalURL: canonical} }
	a, b, c := "https://site.test/a", "https://site.test/b", "https://site.test/c"
	for _, x := range []struct {
		one, two string
		want     bool
	}{{c, c, true}, {a, a, true}, {"", "", false}, {a, b, false}, {c, "", false}} {
		if got := joinedAddresses([]IssuePage{page(a, x.one), page(b, x.two)}); got != x.want {
			t.Error(x, got)
		}
	}
	one := extractPage(t, `<img src="/blank.png" data-src="/red.png" alt="Shirt">`)
	if one.Images[0].URL != "https://site.test/red.png" {
		t.Error(one.Images[0].URL)
	}
}

func TestSidebarWithTheMainHeading(t *testing.T) {
	doc, _ := html.Parse(strings.NewReader(`<div class="content sidebar"><h1>Guide</h1></div><div class="sidebar"><h2>Links</h2></div>`))
	var got []bool
	for n := range doc.Descendants() {
		if n.Data == "div" {
			got = append(got, besideContent(n))
		}
	}
	if len(got) != 2 || got[0] || !got[1] {
		t.Error(got)
	}
}

func TestRomanceLanguagesStayApart(t *testing.T) {
	for want, text := range map[string]string{
		"pt": "Este guia mostra como configurar a sua conta para vendas no Brasil. Uma equipe ajuda as empresas que não podem parar, com suporte por telefone, e são muitas.",
		"es": "Esta guía muestra cómo configurar la cuenta para las ventas. El equipo ayuda a los clientes que no pueden parar, con una línea del servicio y es muy rápido.",
		"it": "Questa guida mostra come usare il conto per la vendita. Il team aiuta gli utenti che non possono aspettare, con una linea della ditta nel paese e sono più di cento.",
		"nl": "Het team helpt een klant met de rekening en dat is niet moeilijk. Wij zijn er voor vragen op het werk en ook van huis aan toe.",
	} {
		if got, _ := lexicalHint(text); got != want {
			t.Error(want, got)
		}
	}
}

func TestLayersKeepTheirOrder(t *testing.T) {
	const popup = `<main><h1>Shop</h1><div class="hidden"><h1>Newsletter</h1></div></main>`
	for css, want := range map[string]int{
		"@layer base{div{display:block}} @layer utilities{.hidden{display:none}}":                        1,
		"@layer utilities,base; @layer base{div{display:block}} @layer utilities{.hidden{display:none}}": 2,
		".hidden{display:none} @layer a{div.hidden{display:block}}":                                      1,
		"@layer a{.hidden{display:none}} div{display:block}":                                             2,
		"@layer a{.hidden{display:none!important}} div{display:block!important}":                         1,
		"@layer a{@layer b{.hidden{display:none}} div{display:block}}":                                   2,
		"@layer a{@layer b{div{display:block}} .hidden{display:none}}":                                   1,
		"@layer{div{display:block}} @layer{.hidden{display:none}}":                                       1,
	} {
		if p := extractPage(t, "<style>"+css+"</style>"+popup); p.H1Count != want {
			t.Error(css, p.H1Count)
		}
	}
}

// One element with a huge class list is read once, not once for each rule.
func TestLongClassListsAreReadOnce(t *testing.T) {
	n := &html.Node{Type: html.ElementNode, Data: "a", Attr: []html.Attribute{{Key: "class", Val: "a " + strings.Repeat("c ", 1<<10)}}}
	s := newPageStyles()
	if !s.classes(n)["a"] || testing.AllocsPerRun(10, func() { s.classes(n) }) != 0 {
		t.Fatal("the list is read again")
	}
}

func TestInlineStyleResets(t *testing.T) {
	for page, want := range map[string]int{
		`<div style="display:none;all:initial"><h1>Shop</h1></div>`:                                    1,
		`<style>.show{display:block!important}</style><h1 class="show" style="display:none">Shop</h1>`: 1, `<style>.show{display:block}</style><h1 class="show" style="display:none">Shop</h1>`: 0,
		`<style>.show{display:block!important}</style><h1 class="show" style="display:none!important">Shop</h1>`: 0, `<style>@media (min-width:9px){.show{display:block!important}}</style><h1 class="show" style="color:red;display:none">Shop</h1>`: 1,
		`<style>.show{display:block!IMPORTANT}</style><h1 class="show" style="color:red!important;display:none">Shop</h1>`: 1, `<style>.show{display:block!important}</style><h1 class="show" style="color:red;display:none!IMPORTANT">Shop</h1>`: 0,
		`<style>.show{visibility:visible!important}</style><h1 class="show" style="visibility:hidden">Shop</h1>`: 1, `<h1 style="visibility:hidden;animation:show .5s forwards">Shop</h1>`: 1, `<h1 style="visibility:hidden;animation:none">Shop</h1>`: 0,
		`<style>@layer base{h1{display:block}.pop{display:none}}</style><h1>Shop</h1><h1 class="pop">Sign up</h1>`: 1,
		`<div style="all:initial;display:none"><h1>Shop</h1></div>`:                                                0,
		`<body style="visibility:hidden"><h1>Shop</h1>`:                                                            1, `<body style="display:none"><h1>Shop</h1>`: 1,
		`<div style="visibility:hidden"><h1 style="visibility:visible">Shop</h1></div>`: 1, `<div style="visibility:hidden"><h1>Shop</h1></div>`: 0,
	} {
		if p := extractPage(t, page); p.H1Count != want {
			t.Error(page, p.H1Count)
		}
	}
}

// Markup that calls its text a progress message needs no dots.
func TestAnnouncedWaiting(t *testing.T) {
	for page, want := range map[string]bool{
		`<div role="status">Loading invoices</div>`: true, `<div aria-busy="true"><p>Loading invoices</p></div>`: true, `<div>Loading invoices</div>`: false,
		`<div role="status">Loading invoices</div><p>Opening hours</p>`: false,
	} {
		p := extractPage(t, `<div id="root">`+page+`</div><script src="/a.js"></script>`)
		if p.ContentSignals.ScriptOnly != want {
			t.Error(page, p.ContentSignals.ScriptOnly)
		}
	}
}

// A hidden label names its field, however it is hidden.
func TestHiddenLabel(t *testing.T) {
	for page, want := range map[string]int{
		`<label for="q">Search</label><input id="q">`: 0, `<label hidden for="q">Search</label><input id="q">`: 0, `<label hidden for="q">Search</label><input hidden id="q">`: 0,
		`<style>.off{display:none}</style><label class="off" for="q">Search</label><input id="q">`: 0, `<label for="q"></label><input id="q">`: 1,
	} {
		p := extractPage(t, page)
		if got := p.Accessibility.Controls.UnlabelledFields; got != want {
			t.Error(page, got)
		}
	}
}
