package extract

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	// DefaultMainTextLimit keeps stored page text bounded while still preserving
	// enough deterministic content for reports and later AI/GEO prompts.
	DefaultMainTextLimit = 200_000

	// MaxStoredHeadings bounds repeated heading arrays so one pathological page
	// cannot create unbounded metadata payloads.
	MaxStoredHeadings = 10

	// DefaultContentSignalLimit caps stored top-term and top-bigram payloads so
	// content signals stay lightweight and deterministic.
	DefaultContentSignalLimit = 25

	maxStoredHeadingSkips    = 10
	maxStoredUnlabelledLinks = 5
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

// contentSignalStopWords is the intentionally small baseline filter for
// lightweight deterministic topic signals.
//
// First principle: these signals are not trying to be a full NLP system. They
// are just trying to avoid obvious noise such as "the", "and", or "of" so the
// stored top-term payload is useful for reports and later AI/GEO prompts.
var contentSignalStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true,
	"at": true, "be": true, "but": true, "by": true, "for": true,
	"from": true, "has": true, "have": true, "he": true, "her": true,
	"his": true, "if": true, "in": true, "into": true, "is": true,
	"it": true, "its": true, "no": true, "not": true, "of": true,
	"on": true, "or": true, "our": true, "she": true, "that": true,
	"the": true, "their": true, "them": true, "there": true,
	"these": true, "they": true, "this": true, "to": true,
	"us": true, "was": true, "we": true, "were": true, "will": true,
	"with": true, "you": true, "your": true,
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
	return e.ExtractResponse(ctx, pageURL, body, "")
}

// ExtractResponse decodes source bytes before parsing any text or URLs.
func (e *HTMLExtractor) ExtractResponse(ctx context.Context, pageURL string, body []byte, contentType string) (seo.PageExtraction, error) {
	select {
	case <-ctx.Done():
		return seo.PageExtraction{}, ctx.Err()
	default:
	}

	// Look at signatures before character decoding can obscure them.
	// A generic binary guess can also be valid UTF-16, so check NULs later.
	kind := http.DetectContentType(body)
	if strings.HasPrefix(kind, "image/") || strings.HasPrefix(kind, "audio/") || strings.HasPrefix(kind, "video/") || kind == "application/pdf" || kind == "application/zip" {
		return seo.PageExtraction{}, fmt.Errorf("expected HTML but found %s. Check the file type", kind)
	}
	body, declared, indexing, err := decodeHTML(body, contentType)
	if err != nil {
		return seo.PageExtraction{}, fmt.Errorf("decode HTML: %w", err)
	}
	body = bytes.TrimPrefix(bytes.ToValidUTF8(body, []byte("�")), []byte("\xef\xbb\xbf"))
	if bytes.IndexByte(body, 0) >= 0 {
		return seo.PageExtraction{}, fmt.Errorf("the page contains binary data. Check the file type and character encoding")
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return seo.PageExtraction{}, fmt.Errorf("parse HTML: %w", err)
	}

	limit := e.MainTextLimit
	if limit <= 0 {
		limit = DefaultMainTextLimit
	}

	// All passes, including ID references, must see the same active tree.
	var templates []*html.Node
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && n.Data == "template" {
			templates = append(templates, n)
		}
	}
	if len(templates) > 0 {
		for _, n := range templates {
			n.Parent.RemoveChild(n)
		}
		// Avoid serializing foreign elements as HTML void elements.
		var active bytes.Buffer
		for n := range root.Descendants() {
			if n.Type == html.TextNode {
				active.WriteString(n.Data)
				active.WriteByte(' ')
			}
			for _, a := range n.Attr {
				active.WriteString(a.Val)
				active.WriteByte(' ')
			}
		}
		body = active.Bytes()
	}
	markConcealed(root)
	baseURL := effectiveBaseURL(root, pageURL)

	indexing.Locale = &seo.LocaleEvidence{}
	out := seo.PageExtraction{Indexing: indexing}
	filled := filledByScripts(root)
	out.ContentSignals.Unfilled = &seo.UnfilledText{}
	out.Accessibility.Elements = make(map[string][]string)
	out.Accessibility.LinkElements = make(map[string]string)
	out.Accessibility.LinkLocators = make(map[string]string)
	extractDocumentMetadata(root, baseURL, body, &out, filled)
	out.Charset = declared
	labels := documentIDs(root)
	extractDocumentLinks(root, pageURL, baseURL, &out, labels)
	extractDocumentAccessibility(root, baseURL, &out, labels, filled)
	extractDocumentText(root, limit, &out)
	out.ContentSignals.ScriptOnly = scriptOnly(root, &out)
	out.ContentSignals.Titles = headTitles(root)
	out.ContentSignals.Media = mediaHash(root, pageURL, baseURL)
	out.ContentSignals.RefreshURL = refreshTarget(root, pageURL, baseURL)
	out.Passages = extractPassages(root, baseURL, out.Lang, out.MetaTags, limit)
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
	if head := findElement(root, "head"); head != nil {
		walk(head)
	}
	if found != "" {
		return found
	}
	return pageURL
}

// extractDocumentMetadata walks the full document for head/body facts that are
// useful later in reports. It keeps rich values typed in seo.PageExtraction;
// the adapter serializes typed slices/maps only at the storage boundary.
func extractDocumentMetadata(root *html.Node, baseURL string, body []byte, out *seo.PageExtraction, filled func(*html.Node) bool) {
	out.Indexing.Markup = &seo.EntityMarkup{}
	metaTags := make([]seo.MetaTag, 0)
	ogTags := make(map[string][]string)
	twitterTags := make(map[string][]string)
	jsonLD := make([]seo.JSONLDRecord, 0)
	images := make([]seo.ImageReference, 0)
	hreflang := make([]seo.HreflangReference, 0)

	titleSeen := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			observeEntityMarkup(n, out.Indexing.Markup)
			switch strings.ToLower(n.Data) {
			case "html":
				if out.Indexing.Locale == nil {
					out.Indexing.Locale = &seo.LocaleEvidence{}
				}
				out.Indexing.Locale.Direction = strings.ToLower(strings.TrimSpace(attr(n, "dir")))
				if out.Lang == "" {
					out.Lang = firstAttr(n, "lang", "xml:lang")
				}
			case "title":
				if !titleSeen && n.Namespace == "" {
					titleSeen = true
					out.Title = cleanText(textContent(n))
				}
			case "meta":
				extractMeta(n, out)
				if tag, ok := metaTagFromNode(n); ok {
					metaTags = append(metaTags, tag)
					collectSocialMeta(tag, ogTags, twitterTags)
				}
			case "link":
				if hasRel(n, "canonical") {
					out.Indexing.Canonicals = append(out.Indexing.Canonicals, htmlCanonical(baseURL, n))
				}
				if hasRel(n, "alternate") && hasAttr(n, "hreflang") {
					hreflang = append(hreflang, htmlAlternate(baseURL, n))
				}
			case "script":
				if strings.EqualFold(cleanContentType(attr(n, "type")), "application/ld+json") {
					raw := strings.TrimSpace(rawTextContent(n))
					jsonLD = append(jsonLD, seo.JSONLDRecord{Raw: raw, Valid: json.Valid([]byte(raw))})
				}
			case "img":
				if hiddenUpTo(n, nil, true) || trackingPixel(n) {
					break
				}
				if imageURL := imageSource(baseURL, n); imageURL != "" {
					// Store two related facts, not one:
					//
					//	alt text value      -> Alt
					//	alt attribute seen? -> HasAlt
					//
					// Why both matter:
					//
					//	<img alt="Hero">  -> HasAlt=true,  Alt="Hero"
					//	<img alt="">      -> HasAlt=true,  Alt=""
					//	<img>             -> HasAlt=false, Alt=""
					//
					// That lets issue rules distinguish a decorative image with an
					// explicit empty alt from an image that omitted alt entirely.
					// We store this at extraction time because later rule reruns work
					// from saved facts only and should not need the raw HTML again.
					hasAlt := hasAttr(n, "alt")
					if alts := &out.ContentSignals.Unfilled.ImageAlts; len(*alts) < maxTemplateLeakExamples && AltPlaceholder(attr(n, "alt")) && !filled(n) {
						*alts = append(*alts, cleanText(attr(n, "alt")))
					}
					if !hasAlt {
						rememberElement(out, IssueCodeMissingImageAlt, n, nil)
					}
					images = append(images, seo.ImageReference{
						URL:    imageURL,
						Alt:    strings.TrimSpace(attr(n, "alt")),
						HasAlt: boolPtr(hasAlt),
						Title:  strings.TrimSpace(attr(n, "title")),
					})
				}
			}

		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)

	out.MetaTags = metaTags
	out.CanonicalURL, _ = UniqueCanonical(out.Indexing.Canonicals)
	out.OGTags = ogTags
	out.TwitterTags = twitterTags
	out.JSONLD = jsonLD
	out.Images = images
	out.Hreflang = hreflang
	out.Analytics = detectAnalytics(body)
}

var addressTag = regexp.MustCompile(`^((og|twitter):)?(url|image|video|audio|player|see_also|thumbnail)(:(url|secure_url|src|stream))?$|^msapplication-.*(image|logo)$|^al:.*url$`)

func metaTagFromNode(n *html.Node) (seo.MetaTag, bool) {
	tag := seo.MetaTag{
		Name:      strings.ToLower(strings.TrimSpace(attr(n, "name"))),
		Property:  strings.ToLower(strings.TrimSpace(attr(n, "property"))),
		HTTPEquiv: strings.ToLower(strings.TrimSpace(attr(n, "http-equiv"))),
		Charset:   strings.ToLower(strings.TrimSpace(attr(n, "charset"))),
		Content:   normalize.Redact(strings.TrimSpace(attr(n, "content"))),
	}
	// A shared picture is one address, so a space does not end its key. A
	// description is prose, also when it starts with an address.
	if slices.ContainsFunc([]string{tag.Property, tag.Name, strings.ToLower(strings.TrimSpace(attr(n, "itemprop")))}, addressTag.MatchString) {
		tag.Content = normalize.RedactURL(strings.TrimSpace(attr(n, "content")))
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
			out.RobotsMeta = normalize.Redact(content)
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
func extractDocumentLinks(root *html.Node, pageURL, baseURL string, out *seo.PageExtraction, labels map[string]*html.Node) {
	base, err := url.Parse(baseURL)
	if err != nil || base == nil || base.Host == "" {
		return
	}
	source, err := url.Parse(pageURL)
	if err != nil || source == nil || source.Host == "" {
		return
	}
	sourceOrigin := normalize.Origin(source)
	sourceKey, _ := normalize.Normalize(pageURL)

	// A page can declare its feeds in the head and link to them without a type.
	feeds := map[string]bool{}
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && n.Data == "link" && feedType(n) {
			if u, _, ok := resolveHTTPLink(base, attr(n, "href")); ok {
				feeds[u] = true
			}
		}
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "a" || n.Data == "area") {
			raw := strings.TrimSpace(attr(n, "href"))
			linkURL, parsedTarget, ok := resolveHTTPLink(base, raw)
			if normalize.EmailPath(parsedTarget) || strings.HasPrefix(strings.ToLower(raw), "mailto:") {
				if out.Accessibility.EmailLinks == nil {
					out.Accessibility.EmailLinks = new(int)
				}
				(*out.Accessibility.EmailLinks)++
				ok = false
			}
			if ok && strings.Contains(attr(n, "href"), "#") {
				key, err := normalize.Normalize(linkURL)
				ok = err == nil && key != sourceKey
			}
			if ok {
				text := linkTextContent(n)
				if n.Data == "area" {
					text = attr(n, "alt")
				}
				isInternal := sourceOrigin != "" && normalize.Origin(parsedTarget) == sourceOrigin
				if isInternal {
					out.InternalLinksCount++
				} else {
					out.ExternalLinksCount++
				}
				// An old HTTP link of an HTTPS site can be broken like any own link.
				if isInternal || normalize.Secure(pageURL, linkURL) != "" {
					if key, err := normalize.Normalize(linkURL); err == nil && len(out.Accessibility.LinkElements) < 200 && out.Accessibility.LinkElements[key] == "" {
						out.Accessibility.LinkElements[key] = elementExample(n, labels)
						if locator := causeLocator(n); locator != "" {
							out.Accessibility.LinkLocators[key] = locator
						}
					}
				}
				out.Links = append(out.Links, seo.ExtractedLink{
					Feed:         feedType(n) || feeds[linkURL],
					URL:          linkURL,
					AnchorText:   cleanText(text),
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
	if rawHref == "" {
		return "", nil, false
	}

	if strings.Contains(rawHref, "%") {
		var fixed strings.Builder
		for i := 0; i < len(rawHref); i++ {
			if rawHref[i] == '%' {
				if _, err := url.PathUnescape(rawHref[i:min(i+3, len(rawHref))]); err != nil {
					fixed.WriteString("%25")
					continue
				}
			}
			fixed.WriteByte(rawHref[i])
		}
		rawHref = fixed.String()
	}
	ref, err := url.Parse(rawHref)
	if err != nil {
		return "", nil, false
	}
	normalize.PreserveEncodedPath(ref)
	normalize.PreserveEncodedPath(base)
	resolved := base.ResolveReference(ref)
	resolved.Fragment = ""
	resolved.RawQuery = normalize.EscapeQuery(resolved.RawQuery)
	resolved.Scheme = strings.ToLower(resolved.Scheme)
	resolved.Host = strings.ToLower(resolved.Host)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return "", nil, false
	}
	if resolved.Host == "" || resolved.User != nil {
		return "", nil, false
	}
	return resolved.String(), resolved, true
}

func normalizedDomain(u *url.URL) string {
	host, err := normalize.ASCIIHost(u.Hostname())
	if err != nil {
		return ""
	}
	return host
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

func hiddenFromReader(n *html.Node) bool {
	return visuallyHidden(n) || strings.EqualFold(strings.TrimSpace(attr(n, "aria-hidden")), "true")
}
func visuallyHidden(n *html.Node) bool {
	if hasAttr(n, "inert") {
		return true
	}
	if n.Data == "html" || n.Data == "body" {
		return false // Some pages stay blank until a script is ready.
	}
	if styleAttr(n, "display") == "none" {
		return true
	}
	visibility := styleAttr(n, "visibility")
	// An animation may show the element at the end.
	return (visibility == "hidden" || visibility == "collapse") && !inlineAnimation(n) && !visibleInside(n)
}

func inlineAnimation(n *html.Node) bool {
	for _, name := range []string{"animation", "animation-name", "-webkit-animation", "-webkit-animation-name"} {
		if v := styleAttr(n, name); v != "" && v != "none" {
			return true
		}
	}
	return false
}

// visibleInside finds a part that takes back the hidden visibility around it.
func visibleInside(n *html.Node) bool {
	left := 2000
	for d := range n.Descendants() {
		if left--; left < 0 {
			return false
		}
		if d.Type == html.ElementNode && hasAttr(d, "style") && styleAttr(d, "visibility") == "visible" {
			return true
		}
	}
	return false
}

// styleAttr reads one property of a style attribute. The last value wins,
// unless an earlier one is important.
func styleAttr(n *html.Node, name string) string {
	value, _ := styleValue(n, name)
	return value
}

func styleValue(n *html.Node, name string) (value string, important bool) {
	for decl := range strings.SplitSeq(strings.ToLower(attr(n, "style")), ";") {
		k, v, _ := strings.Cut(decl, ":")
		if v, k = strings.TrimSpace(v), strings.TrimSpace(k); k != name && k != "all" || v == "" {
			continue
		}
		v, strong := strings.CutSuffix(v, "important")
		if strong {
			v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!"))
		}
		if strong || !important {
			value, important = v, strong
		}
	}
	return value, important
}

// ARIA affects the accessibility tree. It does not hide visible text.
func hiddenUpTo(n, stop *html.Node, accessible bool) bool {
	for ; n != nil && n != stop; n = n.Parent {
		if n.Type == html.ElementNode && (hasAttr(n, "hidden") || n.Data == "dialog" && !hasAttr(n, "open") || accessible && hiddenFromReader(n)) {
			return true
		}
	}
	return false
}

type unnamedLink struct {
	node   *html.Node
	target string
}

func linkTextContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node != n && hiddenUpTo(node, node.Parent, false) {
			return
		}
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

func documentIDs(root *html.Node) map[string]*html.Node {
	// A label may follow the link that refers to it.
	labels := make(map[string]*html.Node)
	var collect func(*html.Node)
	collect = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if skippedTextElements[n.Data] && n.Data != "svg" {
				return
			}
			if id := attr(n, "id"); id != "" && labels[id] == nil {
				labels[id] = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collect(c)
		}
	}
	collect(root)
	return labels
}

// extractDocumentAccessibility captures deterministic HTML accessibility facts
// in one pass over the parsed DOM:
//   - presence and count of <main> / role="main" landmarks
//   - heading-level skips (e.g. h1 -> h3) across non-empty headings
//   - links (<a href=...>) that lack any accessible name (visible text, img alt,
//     aria-label, aria-labelledby, title, or nested svg title/aria-label)
func extractDocumentAccessibility(root *html.Node, baseURL string, out *seo.PageExtraction, labels map[string]*html.Node, filled func(*html.Node) bool) {
	mainCount := 0
	navigation, content, skip := false, false, false
	linksSeen, linksBefore := 0, 0
	listLinks := map[*html.Node]int{}
	prevHeadingLevel := 0
	var previous, lastSkip *html.Node
	headingSkips := make([]string, 0)
	seenSkips := make(map[string]bool)
	native := nativeLabels(root, labels)
	controls := new(seo.ControlNames)
	var targets, named []string
	unlabelledCount, low := 0, false
	var unnamed []unnamedLink
	unlabelledExamples := make([]string, 0, maxStoredUnlabelledLinks)
	var hiddenTargets []string
	later := map[string][]*html.Node{} // hidden causes, used only without a visible one
	remember := func(code string, n *html.Node) bool {
		if isConcealed(n) {
			later[code] = append(later[code], n)
			return true
		}
		rememberElement(out, code, n, labels)
		return false
	}

	judged := map[*html.Node]bool{}
	linkTo := func(rawHref string) string {
		if rawHref == "" {
			// An empty address stands for a script, like a bare #. No destination
			// has this short form, and an empty target means "not recorded".
			return "#"
		}
		target := normalize.RedactURL(rawHref)
		if resolved, _, ok := resolveHTTPLinkMustParse(baseURL, rawHref); ok {
			if key, err := normalize.Normalize(resolved); err == nil {
				target = key
				// A section is a destination of its own.
				if i := strings.IndexByte(rawHref, '#'); i >= 0 {
					target += normalize.RedactURL(rawHref[i:])
				}
			}
		}
		return target
	}

	var walk func(*html.Node, bool)
	walk = func(n *html.Node, ariaHidden bool) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if skippedTextElements[tag] || hiddenUpTo(n, n.Parent, false) || visuallyHidden(n) {
				return
			}
			before := *controls
			ariaHidden = ariaHidden || strings.EqualFold(strings.TrimSpace(attr(n, "aria-hidden")), "true")
			if !ariaHidden || (tag == "input" || tag == "textarea" || tag == "select" || tag == "button") && strings.TrimSpace(attr(n, "tabindex")) != "-1" && !hasAttr(n, "disabled") {
				observeControl(n, labels, native, controls)
			}
			if controls.PlaceholderOnly > before.PlaceholderOnly {
				rememberElement(out, "placeholder_only_field", n, labels)
			}
			if controls.UnlabelledFields > before.UnlabelledFields {
				if remember(IssueCodeUnlabelledFormField, n) {
					controls.HiddenFields++
				}
			}
			if controls.UnnamedButtons > before.UnnamedButtons {
				if remember(IssueCodeUnnamedButton, n) {
					controls.HiddenButtons++
				}
			}
			if ariaHidden {
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, ariaHidden)
				}
				return
			}
			switch tag {
			case "article", "main":
				content = true
			case "h1":
				// A logo in the site header is often marked as the main heading.
				logo := false
				for p := n.Parent; p != nil && p.Data != "main" && p.Data != "article"; p = p.Parent {
					logo = logo || p.Data == "header"
				}
				content = content || !logo
			case "p":
				content = content || len(strings.Fields(textContent(n))) >= 20
			case "a":
				if attr(n, "href") != "" {
					linksSeen++
					skip = skip || linksSeen <= 5 && skipLink(root, n, labels)
					if !content {
						linksBefore++
						navigation = navigation || linksBefore > 10
					}
				}
				if attr(n, "href") != "" && !navigation {
					for parent := n.Parent; parent != nil; parent = parent.Parent {
						if menu := parent.Data == "header" || parent.Data == "nav" || strings.EqualFold(strings.TrimSpace(attr(parent, "role")), "navigation"); menu || !content && (parent.Data == "ul" || parent.Data == "ol") {
							listLinks[parent]++
							if listLinks[parent] > 5 {
								navigation = true
								break
							}
						}
					}
				}
			}
			if isMain(n) && !isConcealed(n) {
				mainCount++
				if mainCount > 1 { // The first one is usually right.
					rememberElement(out, IssueCodeMultipleMainLandmarks, n, labels)
				}
			}
			if level := headingLevel(n); level > 0 {
				// A heading in a closed popup is not part of the page yet.
				if name := accessibleName(n, labels); name != "" && !isConcealed(n) {
					low = low || level >= 4
					unfilled := &out.ContentSignals.Unfilled.Headings
					if level == 1 {
						unfilled = &out.ContentSignals.Unfilled.H1
					}
					if len(*unfilled) < maxTemplateLeakExamples {
						*unfilled = append(*unfilled, headingPlaceholders(name, level == 1, filled(n))...)
					}
					switch level {
					case 1:
						out.H1Count++
						rememberElement(out, IssueCodeMultipleH1, n, labels)
						if out.H1 == "" {
							out.H1 = name
						}
					case 2:
						if len(out.H2) < MaxStoredHeadings {
							out.H2 = append(out.H2, name)
						}
					case 3:
						if len(out.H3) < MaxStoredHeadings {
							out.H3 = append(out.H3, name)
						}
					}
					if prevHeadingLevel > 0 && level > prevHeadingLevel+1 {
						if previous != lastSkip {
							rememberExample(out, IssueCodeHeadingLevelSkip, previous, labels)
						}
						lastSkip = n
						rememberElement(out, IssueCodeHeadingLevelSkip, n, labels)
						skip := fmt.Sprintf("h%d->h%d", prevHeadingLevel, level)
						if !seenSkips[skip] && len(headingSkips) < maxStoredHeadingSkips {
							seenSkips[skip] = true
							headingSkips = append(headingSkips, skip)
						}
					}
					previous = n
					prevHeadingLevel = level
				}
			}
			if (tag == "a" || tag == "area") && hasAttr(n, "href") {
				rawHref := strings.TrimSpace(attr(n, "href"))
				target := linkTo(rawHref)
				judged[n] = true
				if accessibleName(n, labels) != "" {
					named = append(named, target)
				} else if nameUnsure(n, labels) {
					judged[n] = false
				} else {
					unlabelledCount++
					if remember(IssueCodeUnlabelledLink, n) {
						hiddenTargets = append(hiddenTargets, target)
					} else {
						if len(unnamed) < 200 {
							unnamed = append(unnamed, unnamedLink{n, target})
						}
						targets = append(targets, target)
					}
					if rawHref != "" && len(unlabelledExamples) < maxStoredUnlabelledLinks {
						unlabelledExamples = append(unlabelledExamples, normalize.RedactURL(rawHref))
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, ariaHidden)
		}
	}
	walk(root, false)
	// Links without a name that nobody judged, such as aria-hidden ones.
	var skipped []string
	seenSkipped := map[string]bool{}
	var unjudged func(*html.Node)
	unjudged = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if skippedTextElements[strings.ToLower(n.Data)] {
				return
			}
			if (n.Data == "a" || n.Data == "area") && hasAttr(n, "href") && !judged[n] && accessibleName(n, labels) == "" {
				if target := linkTo(strings.TrimSpace(attr(n, "href"))); !seenSkipped[target] {
					seenSkipped[target] = true
					skipped = append(skipped, target)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			unjudged(c)
		}
	}
	unjudged(root)

	for code, nodes := range later {
		if len(out.Accessibility.Elements[code]) == 0 {
			for _, n := range nodes {
				rememberElement(out, code, n, labels)
			}
		}
	}
	// Show the links that nothing else on the page names. They matter most.
	alone := func(l unnamedLink) bool { return ScriptTarget(l.target) || !slices.Contains(named, l.target) }
	if slices.ContainsFunc(unnamed, alone) {
		delete(out.Accessibility.Elements, IssueCodeUnlabelledLink)
		for _, want := range []bool{true, false} {
			for _, l := range unnamed {
				if alone(l) == want {
					rememberExample(out, IssueCodeUnlabelledLink, l.node, labels)
				}
			}
		}
	}
	if out.H1Count < 2 {
		// Keep the locator. A heading that is also on pages with only one is
		// not the surplus one.
		delete(out.Accessibility.Elements, IssueCodeMultipleH1)
	}
	hasMain := mainCount > 0
	out.Accessibility = seo.AccessibilitySignals{
		Capture:      seo.CaptureVersion,
		LinkLocators: out.Accessibility.LinkLocators, Locators: out.Accessibility.Locators, Elements: out.Accessibility.Elements, LinkElements: out.Accessibility.LinkElements,
		EmailLinks:    out.Accessibility.EmailLinks,
		Controls:      controls,
		HasNavigation: boolPtr(navigation), SkipLink: skip, HasMainLandmark: boolPtr(hasMain),
		MainLandmarkCount:       mainCount,
		HeadingOutlineEvaluated: true, LowHeadings: low,
		HeadingLevelSkips:  headingSkips,
		LinkNamesEvaluated: true, UnnamedTargets: targets, NamedTargets: named, SkippedTargets: skipped, LinkTargetsObserved: true, UnlabelledLinksEvaluated: true,
		UnlabelledLinksCount:   unlabelledCount,
		HiddenLinksCount:       len(hiddenTargets),
		HiddenTargets:          hiddenTargets,
		UnlabelledLinkExamples: unlabelledExamples,
	}
}

func headingLevel(n *html.Node) int {
	level := 0
	if len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6' {
		level = int(n.Data[1] - '0')
	}
	for _, role := range strings.Fields(strings.ToLower(attr(n, "role"))) {
		switch role {
		case "none", "presentation":
			if !presentationConflict(n) {
				return 0
			}
		case "heading":
			if level == 0 {
				level = 2
			}
		// All other concrete WAI-ARIA 1.2 roles replace a native heading.
		case "alert", "alertdialog", "application", "article", "banner", "blockquote", "button",
			"caption", "cell", "checkbox", "code", "columnheader", "combobox", "complementary",
			"contentinfo", "definition", "deletion", "dialog", "directory", "document", "emphasis",
			"feed", "figure", "form", "generic", "grid", "gridcell", "group", "img", "insertion",
			"link", "list", "listbox", "listitem", "log", "main", "marquee", "math", "menu",
			"menubar", "menuitem", "menuitemcheckbox", "menuitemradio", "meter", "navigation",
			"note", "option", "paragraph", "progressbar", "radio", "radiogroup", "region", "row",
			"rowgroup", "rowheader", "scrollbar", "search", "searchbox", "separator", "slider",
			"spinbutton", "status", "strong", "subscript", "superscript", "switch", "tab", "table",
			"tablist", "tabpanel", "term", "textbox", "time", "timer", "toolbar", "tooltip",
			"tree", "treegrid", "treeitem":
			return 0
		default:
			continue // Skip unknown and abstract roles in a fallback list.
		}
		break
	}
	if level > 0 {
		if v, err := strconv.Atoi(strings.TrimSpace(attr(n, "aria-level"))); err == nil && v > 0 {
			return v
		}
	}
	return level
}

// A focusable element or one with global ARIA properties keeps its semantics.
func presentationConflict(n *html.Node) bool {
	if _, err := strconv.Atoi(strings.TrimSpace(attr(n, "tabindex"))); err == nil {
		return true
	}
	if hasAttr(n, "contenteditable") && !strings.EqualFold(attr(n, "contenteditable"), "false") {
		return true
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "aria-atomic", "aria-braillelabel", "aria-brailleroledescription", "aria-busy", "aria-controls", "aria-current", "aria-describedby", "aria-description", "aria-details", "aria-disabled", "aria-dropeffect", "aria-errormessage", "aria-flowto", "aria-grabbed", "aria-haspopup", "aria-hidden", "aria-invalid", "aria-keyshortcuts", "aria-label", "aria-labelledby", "aria-live", "aria-owns", "aria-relevant", "aria-roledescription":
			return true
		}
	}
	return false
}

// Follow explicit references once. Referenced labels can be hidden, but
// their own labelledby references cannot start another traversal.
func accessibleName(n *html.Node, ids map[string]*html.Node) string {
	return nameFrom(n, ids, false)
}

// drawnName gives the words that style rules may add. Only a browser knows which
// rule wins, so they stop a warning but never prove a name.
func drawnName(n *html.Node) string {
	if n.Type != html.ElementNode || skippedTextElements[n.Data] {
		return ""
	}
	if name := nameText(attr(n, drawnText)); name != "" && n.Data != "input" && n.Data != "img" && n.Data != "textarea" && n.Data != "select" {
		return name
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hiddenUpTo(c, n, true) || isConcealed(c) && !isConcealed(n) {
			continue
		}
		if name := drawnName(c); name != "" {
			return name
		}
	}
	return ""
}

// sameWord reports text that runs on into an inline element, as in S<b>t</b>.
func sameWord(a, b *html.Node) bool {
	inline := func(n *html.Node) bool {
		switch n.Data {
		case "span", "b", "i", "em", "strong", "small", "sup", "sub", "u", "mark", "abbr", "font":
			return true
		}
		return n.Type == html.TextNode
	}
	if a.NextSibling != b || a.Type != html.TextNode && b.Type != html.TextNode || !inline(a) || !inline(b) {
		return false
	}
	left, right := rawTextContent(a), rawTextContent(b)
	return left != "" && right != "" && strings.TrimRight(left, " \t\r\n\f") == left && strings.TrimLeft(right, " \t\r\n\f") == right
}

// Drawing programs wrap the name of an icon in groups.
var drawingGroups = []string{"svg", "g", "a", "switch", "path", "use", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image"}

func nameFrom(n *html.Node, ids map[string]*html.Node, inLabel bool) string {
	if inLabel && n.Type == html.ElementNode {
		switch n.Data {
		case "input", "textarea", "button", "select", "meter", "progress", "output":
			return ""
		}
	}

	if n.Type == html.TextNode {
		return n.Data
	}
	if n.Type != html.ElementNode || skippedTextElements[n.Data] && n.Data != "svg" {
		return ""
	}
	if ids != nil {
		var names []string
		for _, id := range strings.Fields(attr(n, "aria-labelledby")) {
			if label := ids[id]; label != nil {
				names = append(names, accessibleName(label, nil))
			}
		}
		if name := nameText(strings.Join(names, " ")); name != "" {
			return name
		}
	}
	if name := nameText(attr(n, "aria-label")); name != "" {
		return name
	}
	switch n.Data {
	case "img", "area":
		if !hasAttr(n, "alt") {
			return nameText(attr(n, "title"))
		}
		return nameText(attr(n, "alt"))
	case "input", "textarea", "select":
		return cmp.Or(buttonText(n), nameText(attr(n, "title")))
	}
	var parts []string
	var last *html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hiddenUpTo(c, n, true) || isConcealed(c) && !isConcealed(n) {
			continue
		}
		if n.Namespace == "svg" && slices.Contains(drawingGroups, n.Data) && c.Data != "title" && c.Data != "text" && c.Data != "foreignObject" && !slices.Contains(drawingGroups, c.Data) {
			continue
		}
		if part := nameFrom(c, ids, inLabel || n.Data == "label"); part != "" {
			if last != nil && sameWord(last, c) {
				parts[len(parts)-1] += part
			} else {
				parts = append(parts, part)
			}
			last = c
		}
	}
	if name := nameText(strings.Join(parts, " ")); name != "" {
		return name
	}
	return nameText(attr(n, "title"))
}

// buttonText is the text on an <input> that is a button.
func buttonText(n *html.Node) string {
	if n.Data != "input" {
		return ""
	}
	switch kind := strings.ToLower(strings.TrimSpace(attr(n, "type"))); kind {
	case "image":
		return nameText(attr(n, "alt"))
	case "button", "submit", "reset":
		if kind != "button" && !hasAttr(n, "value") {
			return kind // The browser writes its own word.
		}
		return nameText(attr(n, "value"))
	}
	return ""
}

// silent characters that Unicode does not put among the format characters.
const silent = "\u034f\u115f\u1160\u17b4\u17b5\u2800\u3164\uffa0\ufffc"

// nameText is empty for a name that nobody hears: invisible characters, and
// the private ones that an icon font draws.
func nameText(s string) string {
	s = cleanText(s)
	if strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Variation_Selector) || strings.ContainsRune(silent, r)
	}) == "" {
		return ""
	}
	return s
}

// extractDocumentText produces bounded text signals. Word count and text hash
// use the full cleaned body text, while MainText may be truncated for storage
// safety and marked with MainTextTruncated.
func extractDocumentText(root *html.Node, limit int, out *seo.PageExtraction) {
	body := findElement(root, "body")
	if body == nil {
		body = root
	}

	var text strings.Builder
	if !hiddenUpTo(body.Parent, nil, false) {
		collectVisibleText(body, &text, &out.Indexing.Exclusions)
	}
	mainText := text.String()
	locale := DetectLocale(mainText, out.Lang)
	if out.Indexing.Locale != nil {
		locale.Direction = out.Indexing.Locale.Direction
	}
	out.Indexing.Locale = &locale
	if mainText == "" {
		out.ContentSignals.EmptyBody = true
		return
	}
	if locale.Segmentation == "whitespace" {
		out.WordCount = len(strings.Fields(mainText))
	}
	tokens := localeTokens(mainText, out.Lang, locale.Segmentation)
	locale.Tokens = len(tokens)
	sum := sha256.Sum256([]byte(mainText))
	out.TextHash = hex.EncodeToString(sum[:])
	unfilled := out.ContentSignals.Unfilled
	out.ContentSignals = contentSignalsFromTokens(tokens, DefaultContentSignalLimit)
	out.ContentSignals.Unfilled = unfilled
	if locale.Segmentation == "whitespace" {
		out.ContentSignals.ContentWords = new(contentWords(mainArea(body)))
	}

	if len(mainText) > limit {
		out.MainText = truncateUTF8(mainText, limit)
		out.MainTextTruncated = true
		return
	}
	out.MainText = mainText
}

// headTitles lists the titles in the head, in order, if they differ.
func headTitles(root *html.Node) []string {
	head := findElement(root, "head")
	if head == nil {
		return nil
	}
	var titles []string
	differ := false
	for c := range head.ChildNodes() {
		if c.Type == html.ElementNode && c.Data == "title" && c.Namespace == "" && len(titles) < 5 {
			titles = append(titles, cleanText(textContent(c)))
			differ = differ || titles[len(titles)-1] != titles[0]
		}
	}
	if !differ {
		return nil
	}
	return titles
}

// contentWords leaves out the menus, header and footer that repeat on each page.
func contentWords(n *html.Node) int {
	if n.Type == html.TextNode {
		return len(strings.Fields(n.Data))
	}
	if n.Type == html.ElementNode && (skipTextElement(n) || siteFrame(n) || besideContent(n)) {
		return 0
	}
	total := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		total += contentWords(c)
	}
	return total
}

// mainArea is the marked main area, or the whole body without one.
func mainArea(body *html.Node) *html.Node {
	if area := visibleMain(body); area != nil {
		return area
	}
	return body
}

// visibleMain skips the same parts of the page as the word count.
func visibleMain(n *html.Node) *html.Node {
	for c := range n.ChildNodes() {
		if c.Type != html.ElementNode || skipTextElement(c) {
			continue
		}
		if isMain(c) {
			return c
		}
		if area := visibleMain(c); area != nil {
			return area
		}
	}
	return nil
}

func isMain(n *html.Node) bool {
	return n.Type == html.ElementNode && (n.Data == "main" || strings.EqualFold(strings.TrimSpace(attr(n, "role")), "main"))
}

// besideContent finds sidebars and cookie notices. Styles often hide a notice.
func besideContent(n *html.Node) bool {
	beside := n.Data == "aside" || strings.EqualFold(strings.TrimSpace(attr(n, "role")), "complementary")
	names := strings.ToLower(attr(n, "id") + " " + attr(n, "class"))
	for _, name := range strings.Fields(names) {
		beside = beside || name == "sidebar" || name == "widget-area"
	}
	// A page about cookies can use the word too. A notice also says what it is.
	cookie, consent := strings.Contains(names, "cookie"), strings.Contains(names, "consent")
	beside = beside || cookie && consent || (cookie || consent) && slices.ContainsFunc([]string{"banner", "notice", "popup", "modal", "overlay", "dialog", "infobar", "cookiebar", "message", "sdk"}, func(s string) bool { return strings.Contains(names, s) })
	// The word bar must stand alone. It is also a part of sidebar and navbar.
	beside = beside || (cookie || consent) && slices.Contains(strings.FieldsFunc(names, func(r rune) bool { return !unicode.IsLetter(r) }), "bar")
	if !beside || n.Data == "body" || n.Data == "article" || isMain(n) {
		return false
	}
	// A wrapper can carry the same name as the box inside it.
	for d := range n.Descendants() {
		if d.Data == "article" || d.Data == "h1" || isMain(d) {
			return false
		}
	}
	return true
}

// siteFrame reports a menu, or a header or footer of the site. An article can
// have a header of its own.
func siteFrame(n *html.Node) bool {
	switch strings.ToLower(strings.TrimSpace(attr(n, "role"))) {
	case "navigation", "banner", "contentinfo":
		return true
	}
	if n.Data != "header" && n.Data != "footer" {
		return n.Data == "nav"
	}
	for p := n.Parent; p != nil; p = p.Parent {
		switch p.Data {
		case "main", "article", "section", "aside":
			return false
		}
	}
	return true
}

func skipTextElement(n *html.Node) bool {
	return hiddenUpTo(n, n.Parent, false) || n.Data == "title" || skippedTextElements[strings.ToLower(n.Data)]
}

// Exclusion offsets are half-open UTF-8 byte ranges in the full cleaned
// document text before MainText truncation. Nesting preserves DOM order.
func collectVisibleText(n *html.Node, text *strings.Builder, excluded *[]seo.PassageExclusion) {
	if n.Type == html.ElementNode && skipTextElement(n) {
		return
	}
	if n.Type == html.TextNode {
		if piece := cleanText(n.Data); piece != "" {
			if text.Len() > 0 {
				text.WriteByte(' ')
			}
			text.WriteString(piece)
		}
		return
	}
	pos := -1
	if n.Type == html.ElementNode && hasAttr(n, "data-nosnippet") {
		pos = len(*excluded)
		*excluded = append(*excluded, seo.PassageExclusion{
			Element: n.Data, Ordinal: pos + 1, Start: text.Len(),
		})
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectVisibleText(c, text, excluded)
	}
	if pos >= 0 {
		x := &(*excluded)[pos]
		x.End = text.Len()
		if x.Start > 0 && x.End > x.Start {
			x.Start++ // separator belongs to neither adjacent text span
		}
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
		if node != n && hiddenUpTo(node, node.Parent, false) {
			return
		}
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

// Browsers remove these from an address, wherever they stand.
var lineBreaks = strings.NewReplacer("\t", "", "\n", "", "\r", "")

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			if name == "href" || strings.HasSuffix(name, "src") {
				return lineBreaks.Replace(a.Val)
			}
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, name string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return true
		}
	}
	return false
}

func boolPtr(v bool) *bool {
	return &v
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

// buildContentSignals derives the lightweight reusable topic/fingerprint bundle
// stored on each saved page.
//
// Mental model:
//
//	clean visible text
//	  -> normalize tokens
//	  -> drop basic stop words
//	  -> count terms and bigrams
//	  -> keep a stable top-N summary
//	  -> hash the normalized token stream
//
// Why store this separately from the exact text hash:
//
//   - `text_hash` answers "is the cleaned visible text byte-for-byte the same?"
//   - `normalized_token_hash` answers "is the normalized topic token stream the same?"
//   - `top_terms` / `top_bigrams` give humans and future prompts quick content
//     hints without rescanning all page text.
func buildContentSignals(text string, limit int) seo.ContentSignals {
	return contentSignalsFromTokens(tokenizeContentText(text), limit)
}

func contentSignalsFromTokens(tokens []string, limit int) seo.ContentSignals {
	if limit <= 0 {
		limit = DefaultContentSignalLimit
	}

	if len(tokens) == 0 {
		return seo.ContentSignals{}
	}

	termCounts := make(map[string]int, len(tokens))
	for _, token := range tokens {
		termCounts[token]++
	}

	bigramCounts := make(map[string]int)
	for i := 0; i < len(tokens)-1; i++ {
		bigramCounts[tokens[i]+" "+tokens[i+1]]++
	}

	return seo.ContentSignals{
		NormalizedTokenHash: normalizedTokenHash(tokens),
		TopTerms:            topContentFrequencies(termCounts, limit),
		TopBigrams:          topContentFrequencies(bigramCounts, limit),
	}
}

// tokenizeContentText converts cleaned visible text into the normalized token
// stream used by deterministic content signals.
//
// The rules are deliberately simple and explainable:
//
// - lowercase
// - split on non letters/numbers
// - keep apostrophes only long enough to normalize contractions/possessives
// - remove a small stop-word list
//
// This is intentionally not language-aware stemming or lemmatization. The goal
// is stable, cheap, debuggable signals.
func tokenizeContentText(text string) []string {
	rawTokens := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '\'' && r != '’'
	})
	if len(rawTokens) == 0 {
		return nil
	}

	tokens := make([]string, 0, len(rawTokens))
	for _, token := range rawTokens {
		token = strings.Trim(token, "'’")
		token = strings.ReplaceAll(token, "'", "")
		token = strings.ReplaceAll(token, "’", "")
		if token == "" || contentSignalStopWords[token] {
			continue
		}
		tokens = append(tokens, token)
	}
	return tokens
}

// normalizedTokenHash fingerprints the final normalized token stream instead
// of the original text surface form. That makes the value more stable across
// punctuation and casing differences than `text_hash`.
func normalizedTokenHash(tokens []string) string {
	sum := sha256.Sum256([]byte(strings.Join(tokens, " ")))
	return hex.EncodeToString(sum[:])
}

// topContentFrequencies turns raw counts into the stored deterministic summary
// order used by JSON payloads and tests: count descending, then text ascending.
//
// That second tie-breaker matters because Go map iteration is random. Without a
// stable alphabetical tie-break, two equivalent runs could store the same counts
// in a different order and create noisy diffs.
func topContentFrequencies(counts map[string]int, limit int) []seo.ContentFrequency {
	if len(counts) == 0 {
		return nil
	}

	frequencies := make([]seo.ContentFrequency, 0, len(counts))
	for text, count := range counts {
		frequencies = append(frequencies, seo.ContentFrequency{Text: text, Count: count})
	}
	sort.Slice(frequencies, func(i, j int) bool {
		if frequencies[i].Count != frequencies[j].Count {
			return frequencies[i].Count > frequencies[j].Count
		}
		return frequencies[i].Text < frequencies[j].Text
	})
	if limit > 0 && len(frequencies) > limit {
		frequencies = frequencies[:limit]
	}
	return frequencies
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

func feedType(n *html.Node) bool {
	media, _, _ := strings.Cut(strings.ToLower(attr(n, "type")), ";")
	switch strings.TrimSpace(media) {
	case "application/rss+xml", "application/atom+xml", "application/feed+json":
		return true
	}
	return false
}

// A browser ignores a script with an unknown type. Frameworks keep templates there.
func scriptTemplate(n *html.Node) bool {
	if n.Data != "script" {
		return false
	}
	kind := strings.ToLower(attr(n, "type"))
	return slices.ContainsFunc([]string{"template", "mustache", "handlebars"}, func(s string) bool { return strings.Contains(kind, s) })
}

// The first valid refresh wins, including a slow refresh or a reload.
var refreshContent = regexp.MustCompile(`(?i)^\s*([0-9]+(?:\.[0-9]+)?)\s*(?:[;,]\s*(?:url\s*=\s*)?(.*))?$`)

func refreshTarget(root *html.Node, pageURL, base string) string {
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Namespace != "" || n.Data != "meta" || !strings.EqualFold(strings.TrimSpace(attr(n, "http-equiv")), "refresh") {
			continue
		}
		m := refreshContent.FindStringSubmatch(strings.TrimSpace(attr(n, "content")))
		if m == nil {
			continue
		}
		if m[2] == "" {
			return ""
		}
		target, _, ok := resolveHTTPLinkMustParse(base, strings.Trim(m[2], `"'`))
		if !ok {
			continue
		}
		key, err := normalize.Normalize(target)
		if err != nil {
			continue
		}
		self, _ := normalize.Normalize(pageURL)
		delay, _ := strconv.ParseFloat(m[1], 64)
		if delay > 10 || key == self {
			return ""
		}
		return target
	}
	return ""
}
