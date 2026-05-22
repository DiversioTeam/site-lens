package extract

import (
	"context"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestHTMLExtractor_MetadataAndContentSignals(t *testing.T) {
	html := `<!doctype html>
<html lang="en-CA">
<head>
  <meta charset="UTF-8">
  <meta name="description" content="A concise page description.">
  <meta name="robots" content="noindex,nofollow">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta property="og:title" content="OG Page">
  <meta name="twitter:card" content="summary">
  <link rel="alternate canonical" href="/canonical-page">
  <link rel="alternate" hreflang="fr" href="/fr/page">
  <title>  Example   Page  </title>
  <script type="application/ld+json">{"@context":"https://schema.org","@type":"WebPage"}</script>
  <script>var hidden = "not content"; gtag('config', 'G-ABC1234');</script>
</head>
<body>
  <h1>Primary Heading</h1>
  <h2>First Section</h2>
  <h2>Second Section</h2>
  <h3>Nested Topic</h3>
  <nav><a href="/about">About</a></nav>
  <p>Hello world from the visible body. <a href="https://external.example/path#frag">External</a></p>
  <a href="/image-target"><img src="/hero.png" alt="Hero image"></a>
  <footer><a href="mailto:hello@example.com">Email</a><a href="/legal">Legal</a></footer>
  <style>.hidden { display: none; }</style>
</body>
</html>`

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com/path/page", []byte(html))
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
	if len(got.Hreflang) != 1 || got.Hreflang[0].Lang != "fr" || got.Hreflang[0].URL != "https://example.com/fr/page" {
		t.Errorf("Hreflang missing expected alternate: %#v", got.Hreflang)
	}
	if len(got.Analytics) != 1 || got.Analytics[0].ID != "G-ABC1234" {
		t.Errorf("Analytics missing expected marker: %#v", got.Analytics)
	}
	if got.H1 != "Primary Heading" {
		t.Errorf("H1 = %q", got.H1)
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
	html := `<html><head><link rel="canonical" href="javascript:alert(1)"></head><body>Body</body></html>`

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com", []byte(html))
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

func TestHTMLExtractor_RespectsBaseHrefForRelativeResources(t *testing.T) {
	html := `<!doctype html>
<html>
<head>
  <base href="https://cdn.example.com/base/">
  <link rel="canonical" href="canonical">
</head>
<body>
  <a href="next">Next</a>
  <img src="hero.png" alt="Hero">
</body>
</html>`

	ext := NewHTMLExtractor()
	got, err := ext.Extract(context.Background(), "https://example.com/source/page", []byte(html))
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
}
