package extract

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestHTMLExtractor_MetadataAndContentSignals(t *testing.T) {
	html := readHTMLFixture(t, fixtureMetadataComplete)

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com/path/page", html)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if got.Title != "Example Page" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.MetaDescription != "A concise page description." {
		t.Errorf("MetaDescription = %q", got.MetaDescription)
	}
	if got.CanonicalURL != "https://example.com/canonical-page" {
		t.Errorf("CanonicalURL = %q", got.CanonicalURL)
	}
	if got.RobotsMeta != "noindex,nofollow" {
		t.Errorf("RobotsMeta = %q", got.RobotsMeta)
	}
	if got.Lang != "en-CA" {
		t.Errorf("Lang = %q", got.Lang)
	}
	if got.Charset != "utf-8" {
		t.Errorf("Charset = %q", got.Charset)
	}
	if got.Viewport != "width=device-width, initial-scale=1" {
		t.Errorf("Viewport = %q", got.Viewport)
	}
	if len(got.MetaTags) < 5 {
		t.Errorf("MetaTags length = %d, want at least 5", len(got.MetaTags))
	}
	ogTitleValues := got.OGTags["og:title"]
	if len(ogTitleValues) != 1 || ogTitleValues[0] != "OG Page" {
		t.Errorf("OGTags missing expected title: %#v", got.OGTags)
	}
	twitterCardValues := got.TwitterTags["twitter:card"]
	if len(twitterCardValues) != 1 || twitterCardValues[0] != "summary" {
		t.Errorf("TwitterTags missing expected card: %#v", got.TwitterTags)
	}
	if len(got.JSONLD) != 1 || !got.JSONLD[0].Valid || !strings.Contains(got.JSONLD[0].Raw, "WebPage") {
		t.Errorf("JSONLD missing expected JSON-LD: %#v", got.JSONLD)
	}
	if len(got.Images) != 1 || !strings.Contains(got.Images[0].URL, "hero.png") || got.Images[0].Alt != "Hero image" {
		t.Errorf("Images missing expected image: %#v", got.Images)
	}
	if len(got.Images) == 1 && (got.Images[0].HasAlt == nil || !*got.Images[0].HasAlt) {
		t.Errorf("Images missing expected alt-presence fact: %#v", got.Images)
	}
	if len(got.Hreflang) != 1 || got.Hreflang[0].Lang != "fr" || got.Hreflang[0].URL != "https://example.com/fr/page" {
		t.Errorf("Hreflang missing expected alternate: %#v", got.Hreflang)
	}
	if len(got.Analytics) != 1 || got.Analytics[0].ID != "G-ABC1234" {
		t.Errorf("Analytics missing expected marker: %#v", got.Analytics)
	}
	if got.H1 != "Primary Heading" {
		t.Errorf("H1 = %q", got.H1)
	}
	if got.H1Count != 1 {
		t.Errorf("H1Count = %d, want 1", got.H1Count)
	}
	if strings.Join(got.H2, "|") != "First Section|Second Section" {
		t.Errorf("H2 = %#v", got.H2)
	}
	if strings.Join(got.H3, "|") != "Nested Topic" {
		t.Errorf("H3 = %#v", got.H3)
	}
	if got.WordCount == 0 {
		t.Error("WordCount should be > 0")
	}
	if got.TextHash == "" {
		t.Error("TextHash should be set")
	}
	if got.ContentSignals.NormalizedTokenHash == "" {
		t.Error("ContentSignals.NormalizedTokenHash should be set")
	}
	if len(got.ContentSignals.TopTerms) == 0 || got.ContentSignals.TopTerms[0].Text != "section" || got.ContentSignals.TopTerms[0].Count != 2 {
		t.Errorf("ContentSignals.TopTerms = %#v", got.ContentSignals.TopTerms)
	}
	if strings.Contains(got.MainText, "hidden") || strings.Contains(got.MainText, "display") {
		t.Errorf("MainText should exclude script/style text: %q", got.MainText)
	}
	if !strings.Contains(got.MainText, "Hello world from the visible body") {
		t.Errorf("MainText missing visible body text: %q", got.MainText)
	}
	if got.InternalLinksCount != 3 {
		t.Errorf("InternalLinksCount = %d, want 3", got.InternalLinksCount)
	}
	if got.ExternalLinksCount != 1 {
		t.Errorf("ExternalLinksCount = %d, want 1", got.ExternalLinksCount)
	}
	if len(got.Links) != 4 {
		t.Fatalf("len(Links) = %d, want 4", len(got.Links))
	}
	if got.Links[0].URL != "https://example.com/about" || got.Links[0].Placement != seo.LinkNav {
		t.Errorf("nav link = %+v", got.Links[0])
	}
	if got.Links[1].URL != "https://external.example/path" || got.Links[1].IsInternal || got.Links[1].TargetDomain != "external.example" {
		t.Errorf("external link = %+v", got.Links[1])
	}
	if got.Links[2].AnchorText != "Hero image" || got.Links[2].Placement != seo.LinkImage {
		t.Errorf("image link = %+v", got.Links[2])
	}
	if got.Links[3].URL != "https://example.com/legal" || got.Links[3].Placement != seo.LinkFooter {
		t.Errorf("footer link = %+v", got.Links[3])
	}
}

func TestHTMLExtractor_IgnoresNonHTTPCanonicalURL(t *testing.T) {
	html := readHTMLFixture(t, fixtureCanonicalInvalid)

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com", html)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if got.CanonicalURL != "" {
		t.Errorf("CanonicalURL = %q, want empty for non-HTTP canonical", got.CanonicalURL)
	}
}

func TestHTMLExtractor_MetaCharsetFallbackAndMalformedHTML(t *testing.T) {
	html := `<html><head><meta http-equiv="Content-Type" content="text/html; charset=ISO-8859-1"><title>Broken</title></head><body><h1>Still parsed`

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com", []byte(html))
	if err != nil {
		t.Fatalf("Extract malformed HTML: %v", err)
	}

	if got.Charset != "iso-8859-1" {
		t.Errorf("Charset = %q", got.Charset)
	}
	if got.Title == "" {
		t.Error("Title should be extracted from malformed HTML")
	}
	if got.H1 != "Still parsed" {
		t.Errorf("H1 = %q", got.H1)
	}
}

func TestHTMLExtractor_CountsNonEmptyH1Elements(t *testing.T) {
	html := []byte(`<html><body><h1>Primary</h1><h1>Secondary</h1><h1>   </h1></body></html>`)

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com", html)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if got.H1 != "Primary" {
		t.Errorf("H1 = %q, want first non-empty heading", got.H1)
	}
	if got.H1Count != 2 {
		t.Errorf("H1Count = %d, want 2 non-empty headings", got.H1Count)
	}
}

func TestHTMLExtractor_RespectsBaseHrefForRelativeResources(t *testing.T) {
	html := readHTMLFixture(t, fixtureLinksAndBase)

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com/source/page", html)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if got.CanonicalURL != "https://cdn.example.com/base/canonical" {
		t.Errorf("CanonicalURL = %q", got.CanonicalURL)
	}
	if len(got.Links) != 1 {
		t.Fatalf("len(Links) = %d, want 1", len(got.Links))
	}
	if got.Links[0].URL != "https://cdn.example.com/base/next" {
		t.Errorf("link URL = %q", got.Links[0].URL)
	}
	if got.Links[0].IsInternal {
		t.Errorf("link should be external to source page domain: %+v", got.Links[0])
	}
	if len(got.Images) != 1 || got.Images[0].URL != "https://cdn.example.com/base/hero.png" {
		t.Errorf("Images = %#v", got.Images)
	}
	if len(got.Images) == 1 && (got.Images[0].HasAlt == nil || !*got.Images[0].HasAlt) {
		t.Errorf("Images missing expected alt-presence fact: %#v", got.Images)
	}
}

func TestHTMLExtractor_CapsRepeatedHeadings(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<html><body>`)
	for i := 0; i < MaxStoredHeadings+3; i++ {
		b.WriteString(`<h2>Heading</h2><h3>Subheading</h3>`)
	}
	b.WriteString(`</body></html>`)

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com", []byte(b.String()))
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got.H2) != MaxStoredHeadings {
		t.Errorf("len(H2) = %d, want %d", len(got.H2), MaxStoredHeadings)
	}
	if len(got.H3) != MaxStoredHeadings {
		t.Errorf("len(H3) = %d, want %d", len(got.H3), MaxStoredHeadings)
	}
}

func TestHTMLExtractor_MainTextTruncationKeepsValidUTF8(t *testing.T) {
	html := `<html><body><p>alpha beta 😀 gamma delta</p></body></html>`

	ext := &HTMLExtractor{MainTextLimit: 14}
	got, err := ext.Extract(context.Background(), "https://example.com", []byte(html))
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	if !got.MainTextTruncated {
		t.Fatal("MainTextTruncated should be true")
	}
	if got.MainText == "" {
		t.Fatal("MainText should keep a prefix")
	}
	if strings.ContainsRune(got.MainText, '\uFFFD') {
		t.Errorf("MainText should not contain replacement chars: %q", got.MainText)
	}
	if got.WordCount != 5 {
		t.Errorf("WordCount = %d, want full-text count 5", got.WordCount)
	}
	if got.TextHash == "" {
		t.Error("TextHash should still hash full main text")
	}
	if got.ContentSignals.NormalizedTokenHash == "" {
		t.Error("ContentSignals.NormalizedTokenHash should still use full main text")
	}
}

func TestBuildContentSignals_DeterministicOrderingAndStopWords(t *testing.T) {
	got := buildContentSignals("The Alpha beta beta gamma gamma delta and gamma beta", DefaultContentSignalLimit)

	wantTerms := []seo.ContentFrequency{
		{Text: "beta", Count: 3},
		{Text: "gamma", Count: 3},
		{Text: "alpha", Count: 1},
		{Text: "delta", Count: 1},
	}
	if len(got.TopTerms) < len(wantTerms) {
		t.Fatalf("len(TopTerms) = %d, want at least %d", len(got.TopTerms), len(wantTerms))
	}
	for i, want := range wantTerms {
		if got.TopTerms[i] != want {
			t.Fatalf("TopTerms[%d] = %+v, want %+v", i, got.TopTerms[i], want)
		}
	}
	for _, term := range got.TopTerms {
		if term.Text == "the" || term.Text == "and" {
			t.Fatalf("stop word leaked into TopTerms: %#v", got.TopTerms)
		}
	}
	if len(got.TopBigrams) == 0 || got.TopBigrams[0] != (seo.ContentFrequency{Text: "alpha beta", Count: 1}) {
		t.Fatalf("TopBigrams[0] = %+v, want alpha beta", got.TopBigrams)
	}
}

func TestBuildContentSignals_CapsResults(t *testing.T) {
	values := make([]string, 0, DefaultContentSignalLimit+5)
	for i := 0; i < DefaultContentSignalLimit+5; i++ {
		values = append(values, "term"+strconv.Itoa(i))
	}

	got := buildContentSignals(strings.Join(values, " "), DefaultContentSignalLimit)

	if len(got.TopTerms) != DefaultContentSignalLimit {
		t.Fatalf("len(TopTerms) = %d, want %d", len(got.TopTerms), DefaultContentSignalLimit)
	}
	if len(got.TopBigrams) != DefaultContentSignalLimit {
		t.Fatalf("len(TopBigrams) = %d, want %d", len(got.TopBigrams), DefaultContentSignalLimit)
	}
}

func TestBuildContentSignals_EmptyText(t *testing.T) {
	got := buildContentSignals("the and of", DefaultContentSignalLimit)
	if got.NormalizedTokenHash != "" {
		t.Fatalf("NormalizedTokenHash = %q, want empty", got.NormalizedTokenHash)
	}
	if got.TopTerms != nil || got.TopBigrams != nil {
		t.Fatalf("signals = %#v, want zero value", got)
	}
}

func TestLinkNames(t *testing.T) {
	const address = "https://shop.test/"
	doc, err := NewHTMLExtractor().Extract(t.Context(), address, readHTMLFixture(t, "link-names.html"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(doc.Accessibility.UnlabelledLinkExamples, ","); got != "/broken,/empty,/bare,/inert" {
		t.Errorf("unnamed links: %s", got)
	}
	page := completeIssuePage(1, address, "All the products", "Description of the shop")
	page.Accessibility = doc.Accessibility
	for _, l := range doc.Links {
		page.OutboundLinks = append(page.OutboundLinks, IssueLink{TargetURL: l.URL, IsInternal: true, AnchorText: l.AnchorText, Placement: string(l.Placement)})
	}
	count := 0
	for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{page}) {
		switch i.Code {
		case IssueCodeEmptyAnchorText:
			t.Errorf("duplicate or named link: %s", i.Details)
		case IssueCodeUnlabelledLink:
			count++
			t.Log(i.Details)
		}
	}
	if count != 1 {
		t.Errorf("got %d groups", count)
	}
}

func TestQueryEscapes(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<a href="/?q=red shoes&q=+%20é&sale=5%">Search</a>`))
	if err != nil || len(p.Links) != 1 || p.Links[0].URL != "https://a.test/?q=red%20shoes&q=+%20%C3%A9&sale=5%25" {
		t.Fatal(p.Links, err)
	}
}

func TestDetectEncoding(t *testing.T) {
	for _, tc := range []struct{ header, body, source string }{
		{"text/html; charset=windows-1252", "<title>Caf\xe9</title><a href='/caf\xe9'>a</a>", "http"},
		{"text/html; charset=windows-1252", "\xef\xbb\xbf<title>Café</title><a href='/café'>a</a>", "bom"},
		{"", "<meta charset=windows-1252><title>Caf\xe9</title><a href='/caf\xe9'>a</a>", "meta"},
	} {
		p, err := NewHTMLExtractor().ExtractResponse(t.Context(), "https://a.test/", []byte(tc.body), tc.header)
		if err != nil || p.Title != "Café" || len(p.Links) != 1 || p.Links[0].URL != "https://a.test/caf%C3%A9" || p.Charset == "" || p.Indexing.EncodingSource != tc.source {
			t.Error(p, err)
		}
	}
}

func TestInertTemplate(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<template><base href="/wrong/"><meta name=robots content=noindex><a href=fake>Fake</a><h1>G-ABC123</h1></template><a href=real>Real</a>`))
	if err != nil || p.H1 != "" || p.RobotsMeta != "" || len(p.Links) != 1 || p.Links[0].URL != "https://a.test/real" || len(p.Analytics) > 0 {
		t.Fatal(p, err)
	}
}

func TestAreaAndBase(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<base href="/docs/"><map><area href="/only" alt="Index"></map><a href="#help">Help</a><a href="/#top">Top</a>`))
	if err != nil || len(p.Links) != 2 || p.Links[0].AnchorText != "Index" || p.Links[1].URL != "https://a.test/docs/" {
		t.Fatal(p, err)
	}
}

func TestHiddenContent(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<main hidden><h1>Old</h1><img src="/old"><a href="/1"></a></main><main aria-hidden="true">Visible</main><main><a href="/2"><span aria-hidden="true">Icon</span></a>Current</main>`))
	if err != nil || p.H1 != "" || len(p.Images) > 0 || p.MainText != "Visible Icon Current" || p.Accessibility.MainLandmarkCount != 1 || p.Accessibility.UnlabelledLinksCount != 1 {
		t.Fatal(p, err)
	}
}

func TestControlNames(t *testing.T) {
	const address = "https://a.test/"
	doc, err := NewHTMLExtractor().Extract(t.Context(), address, readHTMLFixture(t, "control-names.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Images) != 2 || doc.Images[0].URL != address+"small.jpg" {
		t.Error(doc.Images)
	}
	page := completeIssuePage(1, address, "Contact information", "Description")
	page.Accessibility = doc.Accessibility
	page.Images = doc.Images
	for _, code := range []string{"unnamed_button", "unlabelled_form_field", IssueCodeMissingImageAlt} {
		found := false
		for _, iss := range NewIssueRuleEngine().AnalyzePages([]IssuePage{page}) {
			if iss.Code == code {
				found = true
				if code == "unnamed_button" && !strings.Contains(iss.Details, "=2") || code == "unlabelled_form_field" && !strings.Contains(iss.Details, "=1") {
					t.Error(iss)
				}
			}
		}
		if !found {
			t.Error("missing", code)
		}
	}
	page.Accessibility = seo.AccessibilitySignals{}
	for _, iss := range NewIssueRuleEngine().AnalyzePages([]IssuePage{page}) {
		if iss.Code == "unnamed_button" || iss.Code == "unlabelled_form_field" {
			t.Error("legacy page", iss)
		}
	}
}

func TestBodyBaseAndStrayPercent(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/dir/page", []byte(`<body><base href="/wrong/"><a href="100%-pure%2F">link</a>`))
	if err != nil || len(p.Links) != 1 || p.Links[0].URL != "https://site.test/dir/100%25-pure%2F" {
		t.Fatal(p.Links, err)
	}
}

func TestDocumentEncoding(t *testing.T) {
	for _, tc := range []struct{ head, http, want string }{
		{strings.Repeat(" ", 2048) + "<meta charset=utf-8>", "", "utf-8"},
		{"<template><meta charset=koi8-r></template><meta charset=utf-8>", "", "utf-8"},
		{"<!--<meta charset=koi8-r>--><script><meta charset=koi8-r></script><noscript><meta charset=koi8-r></noscript>", "", ""},
		{"", "text/html; charset=utf-16", ""}, {"", "text/html; charset=iso-2022-kr", ""}, {"<meta charset=bogus>", "", ""},
	} {
		p, err := new(HTMLExtractor).ExtractResponse(t.Context(), "https://a.test/", []byte(tc.head+"<title>Café</title><a href='/café'>link</a>"), tc.http)
		if (tc.http != "" || strings.Contains(tc.head, "bogus")) && p.Indexing.EncodingWarning == "" {
			t.Error("missing warning")
		}
		if err != nil || p.Title != "Café" || p.Charset != tc.want || len(p.Links) != 1 || p.Links[0].URL != "https://a.test/caf%C3%A9" {
			t.Errorf("%q %q %q %v", tc.http, p.Title, p.Charset, err)
		}
	}
}

func TestAccessibleDestination(t *testing.T) {
	for _, href := range []string{"/a", "./a"} {
		p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<a href="`+href+`"></a><a href="https://user:pass@a.test/?token=secret"></a>`))
		if err != nil || p.Accessibility.UnnamedTargets[0] != "https://a.test/a" || strings.Contains(strings.Join(p.Accessibility.UnlabelledLinkExamples, " "), "secret") {
			t.Error(p.Accessibility, err)
		}
	}
}

func TestPlaceholderDoesNotNameCheckbox(t *testing.T) {
	doc, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<input type="checkbox" placeholder="Accept"><input type="unknown" placeholder="Text">`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Accessibility.Controls.PlaceholderOnly != 1 || doc.Accessibility.Controls.UnlabelledFields != 1 {
		t.Fatal(doc.Accessibility.Controls)
	}
}
