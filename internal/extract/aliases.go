package extract

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ExactContentKey uses the complete body, even when the saved excerpt is short.
// Similar wording alone cannot establish that two addresses are interchangeable.
func ExactContentKey(hash string) string { return comparableContentHash(hash) }

func pageAliases(pages []IssuePage, keys map[string]string) ([]IssuePage, map[string][]IssuePage, map[string]bool) {
	// Speak for a page at the address it prefers. The order of links must not
	// change the findings.
	speaker := map[string]string{}
	self := map[string]bool{}
	for _, p := range pages {
		key := keys[p.URL]
		if key == p.URL {
			continue
		}
		target, _ := normalize.Normalize(p.CanonicalURL)
		own := target == p.URL
		if old := speaker[key]; old == "" || own && !self[key] || own == self[key] && p.URL < old {
			speaker[key], self[key] = p.URL, own
		}
	}
	var logical []IssuePage
	aliases := map[string][]IssuePage{}
	extra := map[string]bool{}
	for _, p := range pages {
		if name := speaker[keys[p.URL]]; name != "" {
			extra[p.URL] = p.URL != name
			aliases[name] = append(aliases[name], p)
		}
		if !extra[p.URL] {
			logical = append(logical, p)
		}
	}
	for _, group := range aliases {
		for _, p := range group {
			aliases[p.URL] = group
		}
	}
	return logical, aliases, extra
}

func directoryAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	for _, file := range []string{"index.html", "index.htm", "index.php", "default.htm", "default.html", "default.aspx"} {
		if strings.HasSuffix(u.EscapedPath(), "/"+file) {
			u.Path = strings.TrimSuffix(u.Path, file)
			u.RawPath = strings.TrimSuffix(u.RawPath, file)
			break
		}
	}
	return u.String()
}

func joinedAddresses(group []IssuePage) bool {
	addresses, preferred := map[string]bool{}, map[string]bool{}
	for _, p := range group {
		addresses[directoryAddress(p.URL)] = true
		target, err := normalize.Normalize(p.CanonicalURL)
		if err != nil {
			target = ""
		}
		preferred[target] = true
	}
	// They all name one other page. Nothing is left to choose.
	if len(preferred) == 1 && !preferred[""] {
		return true
	}
	for _, p := range group {
		if target, err := normalize.Normalize(p.CanonicalURL); err == nil && addresses[directoryAddress(target)] && directoryAddress(target) != directoryAddress(p.URL) {
			delete(addresses, directoryAddress(p.URL))
		}
	}
	return len(addresses) <= 1
}

// PageIdentity holds the facts that decide whether two addresses show the
// same page.
type PageIdentity struct {
	URL, TextHash, Title, Description, Canonical string
	TextUnits                                    int // Zero means the length was not recorded.
	Images                                       []seo.ImageReference
	Media                                        string // Frames, players and drawings. Their content is not read.
}

// A script-only page often saves the same short notice at every address.
const minimumCopyText = 20

// TextUnits counts words, or pairs of characters in text without spaces.
func TextUnits(words int, text string) int {
	if words > 0 {
		return words
	}
	return (utf8.RuneCountInString(text) + 1) / 2
}

// Identity returns the facts that show whether two addresses are copies.
func (p IssuePage) Identity() PageIdentity {
	return PageIdentity{URL: p.URL, TextHash: p.TextHash, Title: p.Title, Description: p.MetaDescription,
		Canonical: p.CanonicalURL, TextUnits: TextUnits(p.WordCount, p.MainText), Images: p.Images, Media: p.ContentSignals.Media}
}

func (p PageIdentity) content() string {
	text := ExactContentKey(p.TextHash)
	if text == "" || p.TextUnits > 0 && p.TextUnits < minimumCopyText {
		return ""
	}
	sum := sha256.New()
	add := func(s string) { fmt.Fprintf(sum, "%d:%s", len(s), s) }
	add(text)
	add(comparableText(normalize.Redact(p.Title)))
	add(comparableText(normalize.Redact(p.Description)))
	add(p.Media)
	for _, i := range p.Images {
		add(imageKey(i.URL))
		add(i.Alt)
	}
	return "page:" + hex.EncodeToString(sum.Sum(nil))
}

// mediaHash covers what a page shows beside its text and ordinary images. Two
// lessons can differ only in their video or drawing.
func mediaHash(root *html.Node, base string) string {
	sum, any := sha256.New(), false
	add := func(parts ...string) {
		any = true
		for _, s := range parts {
			fmt.Fprintf(sum, "%d:%s", len(s), s)
		}
	}
	for n := range root.Descendants() {
		if n.Type == html.TextNode && n.Parent != nil && n.Parent.Namespace == "svg" && cleanText(n.Data) != "" && n.Parent.Data != "style" {
			add(cleanText(n.Data))
		}
		if n.Type != html.ElementNode {
			continue
		}
		if n.Namespace == "svg" {
			// IDs and references to them can change with every request.
			for _, a := range n.Attr {
				switch a.Key {
				case "d", "points", "x", "y", "x1", "y1", "x2", "y2", "cx", "cy", "r", "rx", "ry", "width", "height", "transform":
					add(a.Key, a.Val)
				}
			}
			continue
		}
		switch n.Data {
		case "iframe", "frame", "embed", "object", "video", "audio", "source", "track":
			for _, key := range []string{"src", "data-src", "data", "srcdoc"} {
				if v := attr(n, key); v != "" {
					if u, _, ok := resolveHTTPLinkMustParse(base, v); ok && key != "srcdoc" {
						v = imageKey(u)
					}
					add(n.Data, v)
				}
			}
		case "img":
			if src := strings.TrimSpace(attr(n, "src")); strings.HasPrefix(strings.ToLower(src), "data:") && imageSource(base, n) == "data:image" {
				add("img", src)
			}
		}
	}
	if !any {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil)[:16])
}

// imageKey drops the parts of a query that change how an image is delivered.
// Any other part can name a different picture.
func imageKey(raw string) string {
	u, err := url.Parse(normalize.RedactURL(raw))
	if err != nil {
		return raw
	}
	q := u.Query()
	for name := range q {
		switch strings.ToLower(name) {
		case "w", "h", "width", "height", "size", "sz", "resize", "fit", "crop", "dpr", "q", "quality", "auto", "format", "fm", "strip", "ssl", "v", "ver", "version", "t", "ts", "timestamp", "cb", "cache", "itok":
			q.Del(name)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// PageKeys gives addresses of the same page one key. Any other address is its
// own key. Pages that name different preferred addresses stay separate, even
// when their saved content is the same.
func PageKeys(pages []PageIdentity) map[string]string {
	keys := make(map[string]string, len(pages))
	groups := map[string][]PageIdentity{}
	for _, p := range pages {
		keys[p.URL] = p.URL
		if key := p.content(); key != "" {
			groups[key] = append(groups[key], p)
		}
	}
	for key, group := range groups {
		preferred := map[string]bool{}
		for _, p := range group {
			if target := p.preferred(); target != "" {
				preferred[target] = true
			}
		}
		for _, p := range group {
			target := p.preferred()
			switch {
			case len(preferred) < 2:
				keys[p.URL] = key
			case target != "":
				keys[p.URL] = key + " " + target
			case preferred[directoryAddress(p.URL)]:
				keys[p.URL] = key + " " + directoryAddress(p.URL)
			}
		}
	}
	return keys
}

func (p PageIdentity) preferred() string {
	if target, err := normalize.Normalize(p.Canonical); err == nil && target != "" {
		return directoryAddress(target)
	}
	return ""
}

// IssueCounts keeps the highest severity observed per check and distinct
// page. The caller retains all address-level rows for storage and examples.
type IssueCounts struct {
	Total      int
	Severity   map[seo.IssueSeverity]int
	Category   map[seo.IssueCategory]int
	Code, Info map[string]int
}

func CountIssues(issues []seo.DetectedIssue, identity map[string]string) IssueCounts {
	totals := IssueCounts{Severity: map[seo.IssueSeverity]int{seo.IssueError: 0, seo.IssueWarning: 0, seo.IssueInfo: 0}, Category: map[seo.IssueCategory]int{}, Code: map[string]int{}, Info: map[string]int{}}
	type subject struct{ code, key string }
	seen := map[subject]seo.IssueSeverity{}
	for _, i := range issues {
		key := identity[i.URL]
		if key == "" {
			key = i.URL
		}
		id := subject{i.Code, key}
		if previous, ok := seen[id]; ok {
			if previous == seo.IssueError || i.Severity == seo.IssueInfo || previous == i.Severity {
				continue
			}
			totals.Severity[previous]--
			if previous == seo.IssueInfo {
				totals.Info[i.Code]--
			}
		} else {
			totals.Total++
			totals.Code[i.Code]++
			totals.Category[i.Category]++
		}
		seen[id] = i.Severity
		totals.Severity[i.Severity]++
		if i.Severity == seo.IssueInfo {
			totals.Info[i.Code]++
		}
	}
	return totals
}
