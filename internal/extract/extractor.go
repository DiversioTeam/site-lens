package extract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	// DefaultMainTextLimit keeps stored page text bounded while still preserving
	// enough deterministic content for reports and later AI/GEO prompts.
	DefaultMainTextLimit = 200_000

	// MaxStoredHeadings bounds repeated heading arrays so one pathological page
	// cannot create unbounded metadata payloads.
	MaxStoredHeadings = 10
)

var skippedTextElements = map[string]bool{
	"head":     true,
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
	"svg":      true,
}

var analyticsPatterns = []struct {
	provider string
	re       *regexp.Regexp
}{
	{provider: "google_analytics_4", re: regexp.MustCompile(`\bG-[A-Z0-9]{4,}\b`)},
	{provider: "universal_analytics", re: regexp.MustCompile(`\bUA-\d+-\d+\b`)},
	{provider: "google_tag_manager", re: regexp.MustCompile(`\bGTM-[A-Z0-9]{4,}\b`)},
}

// HTMLExtractor extracts deterministic SEO metadata and content signals from
// successful HTML fetches.
//
// Think of it as a pure function:
//
//	(page URL, HTML body) ──▶ seo.PageExtraction
//
// It does not decide whether a page should be crawled, whether a finding is an
// issue, or where anything is stored. That separation keeps crawler policy,
// storage invariants, and extraction rules independently testable.
type HTMLExtractor struct {
	// MainTextLimit is the maximum number of bytes stored in MainText. The text
	// hash and word count are calculated from the full extracted text before
	// truncation. Values <= 0 use DefaultMainTextLimit.
	MainTextLimit int
}

// NewHTMLExtractor returns an extractor with production defaults.
func NewHTMLExtractor() *HTMLExtractor {
	return &HTMLExtractor{MainTextLimit: DefaultMainTextLimit}
}

// Extract parses an HTML document and returns page metadata plus content
// signals. Malformed-but-parseable HTML is handled by the HTML5 parser; parse
// errors are returned with context instead of panicking.
func (e *HTMLExtractor) Extract(ctx context.Context, pageURL string, body []byte) (seo.PageExtraction, error) {
	select {
	case <-ctx.Done():
		return seo.PageExtraction{}, ctx.Err()
	default:
	}

	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return seo.PageExtraction{}, fmt.Errorf("parse HTML: %w", err)
	}

	limit := e.MainTextLimit
	if limit <= 0 {
		limit = DefaultMainTextLimit
	}

	baseURL := effectiveBaseURL(root, pageURL)

	out := seo.PageExtraction{}
	extractDocumentMetadata(root, baseURL, body, &out)
	extractDocumentLinks(root, pageURL, baseURL, &out)
	extractDocumentText(root, limit, &out)
	return out, nil
}

func effectiveBaseURL(root *html.Node, pageURL string) string {
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "base") {
			if baseURL, _, ok := resolveHTTPLinkMustParse(pageURL, attr(n, "href")); ok {
				found = baseURL
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if found != "" {
		return found
	}
	return pageURL
}

// extractDocumentMetadata walks the full document for head/body facts that are
// useful later in reports. It keeps rich values typed in seo.PageExtraction;
// the adapter serializes typed slices/maps only at the storage boundary.
func extractDocumentMetadata(root *html.Node, baseURL string, body []byte, out *seo.PageExtraction) {
	metaTags := make([]seo.MetaTag, 0)
	ogTags := make(map[string][]string)
	twitterTags := make(map[string][]string)
	jsonLD := make([]seo.JSONLDRecord, 0)
	images := make([]seo.ImageReference, 0)
	hreflang := make([]seo.HreflangReference, 0)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "html":
				if out.Lang == "" {
					out.Lang = firstAttr(n, "lang", "xml:lang")
				}
			case "title":
				if out.Title == "" {
					out.Title = cleanText(textContent(n))
				}
			case "meta":
				extractMeta(n, out)
				if tag, ok := metaTagFromNode(n); ok {
					metaTags = append(metaTags, tag)
					collectSocialMeta(tag, ogTags, twitterTags)
				}
			case "link":
				if out.CanonicalURL == "" && hasRel(n, "canonical") {
					if canonicalURL, _, ok := resolveHTTPLinkMustParse(baseURL, attr(n, "href")); ok {
						out.CanonicalURL = canonicalURL
					}
				}
				if hasRel(n, "alternate") && attr(n, "hreflang") != "" {
					if linkURL, _, ok := resolveHTTPLinkMustParse(baseURL, attr(n, "href")); ok {
						hreflang = append(hreflang, seo.HreflangReference{Lang: strings.TrimSpace(attr(n, "hreflang")), URL: linkURL})
					}
				}
			case "script":
				if strings.EqualFold(cleanContentType(attr(n, "type")), "application/ld+json") {
					if raw := strings.TrimSpace(rawTextContent(n)); raw != "" {
						jsonLD = append(jsonLD, seo.JSONLDRecord{Raw: raw, Valid: json.Valid([]byte(raw))})
					}
				}
			case "img":
				if imageURL, _, ok := resolveHTTPLinkMustParse(baseURL, attr(n, "src")); ok {
					images = append(images, seo.ImageReference{
						URL:   imageURL,
						Alt:   strings.TrimSpace(attr(n, "alt")),
						Title: strings.TrimSpace(attr(n, "title")),
					})
				}
			case "h1":
				if out.H1 == "" {
					out.H1 = cleanText(textContent(n))
				}
			case "h2":
				if h := cleanText(textContent(n)); h != "" && len(out.H2) < MaxStoredHeadings {
					out.H2 = append(out.H2, h)
				}
			case "h3":
				if h := cleanText(textContent(n)); h != "" && len(out.H3) < MaxStoredHeadings {
					out.H3 = append(out.H3, h)
				}
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)

	out.MetaTags = metaTags
	out.OGTags = ogTags
	out.TwitterTags = twitterTags
	out.JSONLD = jsonLD
	out.Images = images
	out.Hreflang = hreflang
	out.Analytics = detectAnalytics(body)
}

func metaTagFromNode(n *html.Node) (seo.MetaTag, bool) {
	tag := seo.MetaTag{
		Name:      strings.ToLower(strings.TrimSpace(attr(n, "name"))),
		Property:  strings.ToLower(strings.TrimSpace(attr(n, "property"))),
		HTTPEquiv: strings.ToLower(strings.TrimSpace(attr(n, "http-equiv"))),
		Charset:   strings.ToLower(strings.TrimSpace(attr(n, "charset"))),
		Content:   strings.TrimSpace(attr(n, "content")),
	}
	ok := tag.Name != "" || tag.Property != "" || tag.HTTPEquiv != "" || tag.Charset != "" || tag.Content != ""
	return tag, ok
}

func collectSocialMeta(tag seo.MetaTag, ogTags, twitterTags map[string][]string) {
	key := tag.Property
	if key == "" {
		key = tag.Name
	}
	if key == "" || tag.Content == "" {
		return
	}
	if strings.HasPrefix(key, "og:") {
		ogTags[key] = append(ogTags[key], tag.Content)
	}
	if strings.HasPrefix(key, "twitter:") {
		twitterTags[key] = append(twitterTags[key], tag.Content)
	}
}

func extractMeta(n *html.Node, out *seo.PageExtraction) {
	if out.Charset == "" {
		if charset := strings.TrimSpace(attr(n, "charset")); charset != "" {
			out.Charset = strings.ToLower(charset)
		}
	}

	name := strings.ToLower(strings.TrimSpace(attr(n, "name")))
	property := strings.ToLower(strings.TrimSpace(attr(n, "property")))
	httpEquiv := strings.ToLower(strings.TrimSpace(attr(n, "http-equiv")))
	content := strings.TrimSpace(attr(n, "content"))

	if out.Charset == "" && httpEquiv == "content-type" {
		out.Charset = charsetFromContentType(content)
	}

	switch name {
	case "description":
		if out.MetaDescription == "" {
			out.MetaDescription = content
		}
	case "robots":
		if out.RobotsMeta == "" {
			out.RobotsMeta = content
		}
	case "viewport":
		if out.Viewport == "" {
			out.Viewport = content
		}
	}

	// Some sites use property="description" even though name="description" is
	// canonical. Capture it as a fallback before issue rules evaluate metadata.
	if out.MetaDescription == "" && property == "description" {
		out.MetaDescription = content
	}
}

// extractDocumentLinks resolves crawlable HTTP(S) anchors and classifies them
// against the source page domain. The base URL may come from <base href>, but
// internal/external is still about the real source page domain.
func extractDocumentLinks(root *html.Node, pageURL, baseURL string, out *seo.PageExtraction) {
	base, err := url.Parse(baseURL)
	if err != nil || base == nil || base.Host == "" {
		return
	}
	source, err := url.Parse(pageURL)
	if err != nil || source == nil || source.Host == "" {
		return
	}
	sourceDomain := normalizedDomain(source)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "a") {
			linkURL, parsedTarget, ok := resolveHTTPLink(base, attr(n, "href"))
			if ok {
				isInternal := normalizedDomain(parsedTarget) == sourceDomain
				if isInternal {
					out.InternalLinksCount++
				} else {
					out.ExternalLinksCount++
				}
				out.Links = append(out.Links, seo.ExtractedLink{
					URL:          linkURL,
					AnchorText:   cleanText(linkTextContent(n)),
					IsInternal:   isInternal,
					TargetDomain: normalizedDomain(parsedTarget),
					Placement:    linkPlacement(n),
				})
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
}

func resolveHTTPLinkMustParse(pageURL, rawHref string) (string, *url.URL, bool) {
	base, err := url.Parse(pageURL)
	if err != nil || base == nil || base.Host == "" {
		return "", nil, false
	}
	return resolveHTTPLink(base, rawHref)
}

func resolveHTTPLink(base *url.URL, rawHref string) (string, *url.URL, bool) {
	rawHref = strings.TrimSpace(rawHref)
	if rawHref == "" || strings.HasPrefix(rawHref, "#") {
		return "", nil, false
	}

	ref, err := url.Parse(rawHref)
	if err != nil {
		return "", nil, false
	}
	resolved := base.ResolveReference(ref)
	resolved.Fragment = ""
	resolved.Scheme = strings.ToLower(resolved.Scheme)
	resolved.Host = strings.ToLower(resolved.Host)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return "", nil, false
	}
	if resolved.Host == "" {
		return "", nil, false
	}
	return resolved.String(), resolved, true
}

func normalizedDomain(u *url.URL) string {
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func linkPlacement(n *html.Node) seo.LinkPlacement {
	if hasDescendantElement(n, "img") {
		return seo.LinkImage
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type != html.ElementNode {
			continue
		}
		switch strings.ToLower(p.Data) {
		case "nav":
			return seo.LinkNav
		case "footer":
			return seo.LinkFooter
		}
	}
	return seo.LinkBody
}

func hasDescendantElement(n *html.Node, tag string) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, tag) {
			return true
		}
		if hasDescendantElement(c, tag) {
			return true
		}
	}
	return false
}

func linkTextContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && skippedTextElements[strings.ToLower(node.Data)] {
			return
		}
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			b.WriteByte(' ')
			return
		}
		if node.Type == html.ElementNode && strings.EqualFold(node.Data, "img") {
			if alt := attr(node, "alt"); alt != "" {
				b.WriteString(alt)
				b.WriteByte(' ')
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// extractDocumentText produces bounded text signals. Word count and text hash
// use the full cleaned body text, while MainText may be truncated for storage
// safety and marked with MainTextTruncated.
func extractDocumentText(root *html.Node, limit int, out *seo.PageExtraction) {
	body := findElement(root, "body")
	if body == nil {
		body = root
	}

	var parts []string
	collectVisibleText(body, &parts)
	mainText := cleanText(strings.Join(parts, " "))
	if mainText == "" {
		return
	}

	out.WordCount = len(strings.Fields(mainText))
	sum := sha256.Sum256([]byte(mainText))
	out.TextHash = hex.EncodeToString(sum[:])

	if len(mainText) > limit {
		out.MainText = truncateUTF8(mainText, limit)
		out.MainTextTruncated = true
		return
	}
	out.MainText = mainText
}

func collectVisibleText(n *html.Node, parts *[]string) {
	if n.Type == html.ElementNode && skippedTextElements[strings.ToLower(n.Data)] {
		return
	}
	if n.Type == html.TextNode {
		if text := cleanText(n.Data); text != "" {
			*parts = append(*parts, text)
		}
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectVisibleText(c, parts)
	}
}

func findElement(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && strings.EqualFold(n.Data, tag) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			b.WriteByte(' ')
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func firstAttr(n *html.Node, names ...string) string {
	for _, name := range names {
		if v := attr(n, name); v != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func hasRel(n *html.Node, token string) bool {
	for _, field := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
		if field == token {
			return true
		}
	}
	return false
}

func rawTextContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func cleanContentType(ct string) string {
	if idx := strings.Index(ct, ";"); idx != -1 {
		ct = ct[:idx]
	}
	return strings.TrimSpace(ct)
}

func detectAnalytics(body []byte) []seo.AnalyticsMarker {
	text := string(body)
	seen := make(map[string]bool)
	markers := make([]seo.AnalyticsMarker, 0)
	for _, pattern := range analyticsPatterns {
		for _, id := range pattern.re.FindAllString(text, -1) {
			key := pattern.provider + "\x00" + id
			if seen[key] {
				continue
			}
			seen[key] = true
			markers = append(markers, seo.AnalyticsMarker{Provider: pattern.provider, ID: id})
		}
	}
	return markers
}

func charsetFromContentType(content string) string {
	for _, part := range strings.Split(content, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "charset=") {
			return strings.ToLower(strings.Trim(strings.TrimSpace(part[len("charset="):]), `"'`))
		}
	}
	return ""
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	truncated := s[:maxBytes]
	for !utf8Valid(truncated) && len(truncated) > 0 {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated
}

func utf8Valid(s string) bool {
	return utf8.ValidString(s)
}
