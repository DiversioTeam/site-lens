package extract

import (
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Keep one address per image. A browser may choose a different candidate.
func imageSource(base string, n *html.Node) string {
	if u, _, ok := resolveHTTPLinkMustParse(base, attr(n, "src")); ok {
		return u
	}
	set := attr(n, "srcset")
	for set != "" {
		set = strings.TrimLeft(set, ", \t\n\r\f")
		end := strings.IndexAny(set, " \t\n\r\f")
		if end < 0 {
			end = len(set)
		}
		raw := set[:end]
		set = set[end:]
		if !strings.HasSuffix(raw, ",") {
			_, set, _ = strings.Cut(set, ",")
		}
		if u, _, ok := resolveHTTPLinkMustParse(base, strings.TrimRight(raw, ",")); ok {
			return u
		}
	}
	return ""
}

// Associate explicit labels by ID and wrapping labels with the first
// labelable child. A field's current value and its options are not labels.
func nativeLabels(root *html.Node, ids map[string]*html.Node) map[*html.Node]bool {
	named := map[*html.Node]bool{}
	for label := range root.Descendants() {
		if label.Type != html.ElementNode || label.Data != "label" || hiddenUpTo(label, nil, true) {
			continue
		}
		target := ids[attr(label, "for")]
		if !hasAttr(label, "for") {
			for child := range label.Descendants() {
				if child.Type != html.ElementNode {
					continue
				}
				switch child.Data {
				case "input":
					if strings.EqualFold(attr(child, "type"), "hidden") {
						continue
					}
				case "button", "select", "textarea", "output", "progress", "meter":
				default:
					continue
				}
				target = child
				break
			}
		}
		if target != nil && (cleanText(nameText(label, true)) != "" || hasLabel(label, ids)) {
			named[target] = true
		}
	}
	return named
}

func observeControl(n *html.Node, ids map[string]*html.Node, native map[*html.Node]bool, c *seo.ControlNames) {
	switch n.Data {
	case "input", "button", "select", "textarea":
	default:
		return
	}
	kind := strings.ToLower(strings.TrimSpace(attr(n, "type")))
	if n.Data == "input" && kind == "hidden" {
		return
	}
	named := native[n] || hasLabel(n, ids)
	if n.Data == "button" {
		c.Buttons++
		if !named && !anchorHasAccessibleName(n, ids) {
			c.UnnamedButtons++
		}
		return
	}
	if n.Data == "input" {
		switch kind {
		case "image", "button", "submit", "reset":
			c.Buttons++
			if kind == "image" {
				named = named || strings.TrimSpace(attr(n, "alt")) != ""
			} else {
				named = named || strings.TrimSpace(attr(n, "value")) != "" || kind != "button" && !hasAttr(n, "value")
			}
			if !named {
				c.UnnamedButtons++
			}
			return
		}
	}
	c.Fields++
	if !named {
		c.UnlabelledFields++
	}
}
