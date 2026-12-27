package extract

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	maxPassages     = 512
	maxPassageBytes = 4096
)

type passageWriter struct {
	set       seo.PassageSet
	remaining int
	base      string
	text      *strings.Builder
	last      *html.Node // the last text in this passage
	struck    bool       // inside <del> or <s>
	current   seo.Passage
}

// Prefer the declared modification date. An absent source date stays empty
// rather than inheriting a crawl timestamp.
func sourceDate(tags []seo.MetaTag) string {
	for _, name := range []string{"article:modified_time", "datemodified", "article:published_time", "datepublished", "date"} {
		for _, tag := range tags {
			if tag.Property == name || tag.Name == name {
				if date, ok := parseDirectiveDate(tag.Content); ok {
					return date.Format("2006-01-02")
				}
			}
		}
	}
	return ""
}

func extractPassages(root *html.Node, baseURL, locale string, tags []seo.MetaTag, limit int) *seo.PassageSet {
	w := passageWriter{remaining: limit, base: baseURL, text: new(strings.Builder)}
	w.current = seo.Passage{Kind: "body", Locale: locale, SourceDate: sourceDate(tags)}
	body := findElement(root, "body")
	if body == nil {
		body = root
	}
	w.walk(body)
	w.flush()
	return &w.set
}

func (w *passageWriter) flush() {
	if w.text.Len() == 0 {
		w.current.Links = nil
		return
	}
	text := normalize.Redact(w.text.String())
	w.text.Reset()
	item := w.current
	w.current.Links, w.current.Struck = nil, false
	if len(w.set.Items) >= maxPassages || len(text) > w.remaining || len(text) > maxPassageBytes {
		// Never present a truncated price, qualifier or negation as a quote.
		w.set.Truncated = true
		return
	}
	w.remaining -= len(text)
	item.Order = len(w.set.Items) + 1
	sum := sha256.Sum256([]byte(text))
	item.Hash = hex.EncodeToString(sum[:])
	if item.Excluded {
		item.Links = nil
	} else {
		item.Text = text
	}
	w.set.Items = append(w.set.Items, item)
	if len(item.Kind) == 2 && item.Kind[0] == 'h' {
		w.current.Section = truncateUTF8(item.Text, 256)
	}
	if item.Kind == "table_header" || item.Kind == "caption" {
		w.current.TableHeader = truncateUTF8(item.Text, 512)
	}
}

// runsOn reports a mark that belongs to the text beside it, as in 8<b>.99</b>.
// Where letters or digits meet, the two elements can still be apart on the
// screen: a badge beside a price, or raised cents in 8<b>99</b>.
func runsOn(a, b *html.Node) bool {
	inline := func(n *html.Node) bool {
		switch n.Data {
		case "span", "b", "i", "em", "strong", "small", "u", "mark", "abbr", "font", "sup", "sub":
			return n.Type == html.ElementNode
		}
		return false
	}
	if a == nil || strings.TrimRightFunc(a.Data, unicode.IsSpace) != a.Data || strings.TrimLeftFunc(b.Data, unicode.IsSpace) != b.Data {
		return false
	}
	if word(a.Data[len(a.Data)-1]) && word(b.Data[0]) {
		return false
	}
	for a.NextSibling == nil && a.Parent != nil && inline(a.Parent) {
		a = a.Parent
	}
	for b.PrevSibling == nil && b.Parent != nil && inline(b.Parent) {
		b = b.Parent
	}
	return a.NextSibling == b && (a.Type == html.TextNode || b.Type == html.TextNode)
}

// word is true for a letter of any script and for a digit.
func word(c byte) bool {
	return c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z'
}

func (w *passageWriter) walk(n *html.Node) {
	if n.Type == html.TextNode {
		if part := cleanText(n.Data); part != "" {
			if w.text.Len() > 0 && !runsOn(w.last, n) {
				w.text.WriteByte(' ')
			}
			w.text.WriteString(part)
			w.current.Struck = w.current.Struck || w.struck && strings.ContainsAny(part, "0123456789")
			w.last = n
		}
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	name := n.Data
	if skipTextElement(n) || name == "header" && n.Parent != nil && n.Parent.Data == "body" || name == "nav" || name == "footer" {
		return
	}
	kind, locale, excluded, wasHidden := w.current.Kind, w.current.Locale, w.current.Excluded, w.current.Hidden
	block := false
	switch name {
	case "p", "li", "dt", "dd", "blockquote", "pre", "h1", "h2", "h3", "h4", "h5", "h6", "div", "section", "article", "main", "caption", "tr", "table", "figcaption":
		block = true
	}
	// The text of one table row belongs together, even if the cells contain paragraphs.
	if kind == "tr" || kind == "table_header" {
		block = false
	}
	language := firstAttr(n, "lang", "xml:lang")
	hidden := w.current.Hidden || isConcealed(n) || visuallyHidden(n)
	boundary := block || hidden != w.current.Hidden || hasAttr(n, "data-nosnippet") || language != "" && !strings.EqualFold(language, locale)
	// Nobody sees a hidden label inside a line, so it does not cut the line:
	// <del>USD 999</del> <span hidden>Sale price</span> <ins>USD 899</ins>.
	line, last, links, struck := w.text, w.last, w.current.Links, w.current.Struck
	aside := hidden && !wasHidden && !block
	if aside {
		w.text, w.current.Links, w.current.Struck = new(strings.Builder), nil, false
	} else if boundary {
		w.flush()
	}
	if block {
		w.current.Kind = name
		if name == "tr" && hasDescendantElement(n, "th") && !hasDescendantElement(n, "td") {
			w.current.Kind = "table_header"
		}
	}
	previousHeader, section := w.current.TableHeader, w.current.Section
	if name == "table" {
		w.current.TableHeader = ""
	}
	if language != "" {
		w.current.Locale = truncateUTF8(language, 64)
	}
	w.current.Hidden = hidden
	w.current.Excluded = excluded || hasAttr(n, "data-nosnippet")
	if name == "a" && !w.current.Excluded && len(w.current.Links) < 12 {
		if u, _, ok := resolveHTTPLinkMustParse(w.base, attr(n, "href")); ok && len(u) <= 2048 {
			w.current.Links = append(w.current.Links, normalize.RedactURL(u))
		}
	}
	outer := w.struck
	w.struck = outer || name == "del" || name == "s" || name == "strike" || strings.Contains(strings.ToLower(attr(n, "style")), "line-through")
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		w.walk(child)
	}
	w.struck = outer
	if boundary {
		w.flush()
	}
	if aside {
		w.text, w.last, w.current.Links, w.current.Struck = line, last, links, struck
	}
	if name == "table" {
		w.current.TableHeader = previousHeader
	}
	if hidden && !wasHidden { // Nobody sees this heading above the next text.
		w.current.TableHeader, w.current.Section = previousHeader, section
	}
	w.current.Kind, w.current.Locale, w.current.Excluded, w.current.Hidden = kind, locale, excluded, wasHidden
}
