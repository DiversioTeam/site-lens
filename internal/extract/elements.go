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
func elementExample(n *html.Node, ids map[string]*html.Node) string {
	name := accessibleName(n, ids)
	if n.Data == "main" || attr(n, "role") == "main" {
		// Landmark contents do not name the landmark.
		name = attr(n, "aria-label")
	}
	if name == "" {
		name = placeholderName(n)
	}
	text := "no name"
	if name != "" {
		text = "Name “" + shortExample(exampleText(name), 64) + "”"
	}
	tag := "<" + n.Data
	keys := []string{"id", "for", "type", "name", "role", "title", "placeholder", "alt", "hidden", "tabindex", "href"}
	for _, a := range n.Attr {
		if strings.HasPrefix(a.Key, "aria-") {
			keys = append(keys, a.Key)
		}
	}
	for _, key := range append(keys, "class", "src") {
		if !hasAttr(n, key) {
			continue
		}
		v := exampleText(attr(n, key))
		if (key == "href" || key == "src") && strings.HasPrefix(strings.ToLower(v), "data:") {
			continue
		}
		part := fmt.Sprintf(" %s=%q", key, shortExample(v, 80))
		if utf8.RuneCountInString(tag+part+"> "+text) <= 200 {
			tag += part
		}
	}
	return shortExample(tag+"> "+text, 200)
}

func exampleText(s string) string {
	return cleanText(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, normalize.Redact(s)))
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

func rememberElement(out *seo.PageExtraction, code string, n *html.Node, ids map[string]*html.Node) {
	samples := out.Accessibility.Elements
	if len(samples[code]) < 3 {
		samples[code] = append(samples[code], elementExample(n, ids))
	}
}
