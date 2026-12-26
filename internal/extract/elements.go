package extract

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
	"golang.org/x/net/html"
)

// Keep the locator, never the original markup, event handlers or form values.
// Escape for the destination (HTML, JSON or plain text) only when rendering.
func elementExample(n *html.Node) string {
	tag := "<" + n.Data
	for _, key := range []string{"id", "type", "name", "role", "href", "src", "class"} {
		if v := exampleText(attr(n, key)); v != "" {
			if (key == "href" || key == "src") && strings.HasPrefix(strings.ToLower(v), "data:") {
				continue
			}
			part := fmt.Sprintf(" %s=%q", key, shortExample(v, 96))
			if utf8.RuneCountInString(tag+part) <= 145 {
				tag += part
			}
		}
	}
	tag += ">"
	text := nearText(n)
	for cur := n; text == "" && cur != nil; cur = cur.Parent {
		for _, side := range []struct {
			start *html.Node
			back  bool
		}{{cur.PrevSibling, true}, {cur.NextSibling, false}} {
			for s := side.start; s != nil; {
				if text = nearText(s); text != "" {
					text = "Nearby: " + text
					break
				}
				if s.Type == html.ElementNode {
					break
				}
				if side.back {
					s = s.PrevSibling
				} else {
					s = s.NextSibling
				}
			}
			if text != "" {
				break
			}
		}
		if cur.Parent == nil || cur.Parent.Data == "body" {
			break
		}
	}
	return shortExample(strings.TrimSpace(tag+" "+text), 200)
}

func exampleText(s string) string {
	return cleanText(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, normalize.Redact(s)))
}

func nearText(n *html.Node) string {
	if n.Type == html.TextNode {
		return exampleText(n.Data)
	}
	if n.Type != html.ElementNode || skippedTextElements[n.Data] || hiddenUpTo(n, n.Parent, true) {
		return ""
	}
	switch n.Data {
	case "input", "textarea", "select", "option", "output":
		return ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if text := nearText(c); text != "" {
			return text
		}
	}
	return ""
}

func shortExample(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit-1]) + "…"
}

// Link outcomes become known only after collection. Save examples under
// their redacted destination and select them when the rule is evaluated.
func (page IssuePage) ElementExamples(code string) []string {
	a := page.Accessibility
	if examples := a.Elements[code]; len(examples) > 0 {
		return examples
	}
	if len(a.LinkElements) == 0 {
		return nil
	}
	var links []IssueLink
	switch code {
	case IssueCodeBrokenInternalLink:
		links = brokenInternalLinks(page.OutboundLinks)
	case IssueCodeInternalLinkToRedirect:
		links = internalLinksToRedirect(page.OutboundLinks)
	case IssueCodeInternalLinkToNoncanonical:
		links = internalLinksToNoncanonicalTargets(page.OutboundLinks)
	case IssueCodeEmptyAnchorText:
		links = internalLinksWithEmptyAnchorText(page.OutboundLinks)
	}
	var examples []string
	seen := map[string]bool{}
	for _, l := range links {
		if seen[l.TargetURL] {
			continue
		}
		seen[l.TargetURL] = true
		if tag := a.LinkElements[l.TargetURL]; tag != "" {
			examples = append(examples, tag)
		}
		if len(examples) == 3 {
			break
		}
	}
	return examples
}

func rememberElement(out *seo.PageExtraction, code string, n *html.Node) {
	samples := out.Accessibility.Elements
	if len(samples[code]) < 3 {
		samples[code] = append(samples[code], elementExample(n))
	}
}
