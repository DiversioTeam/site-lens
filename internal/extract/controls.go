package extract

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Keep one address per image. A browser may choose a different candidate.
// Lazy loading keeps the real address beside a tiny placeholder.
var lazySources = []string{"data-src", "data-lazy-src", "data-original", "data-srcset", "data-lazy-srcset"}

func imageSource(base string, n *html.Node) string {
	for _, key := range lazySources {
		if strings.HasSuffix(key, "srcset") {
			if u := srcsetSource(base, attr(n, key)); u != "" {
				return u
			}
		} else if u, _, ok := resolveHTTPLinkMustParse(base, attr(n, key)); ok {
			return u
		}
	}
	if u, _, ok := resolveHTTPLinkMustParse(base, attr(n, "src")); ok {
		return u
	}
	if u := srcsetSource(base, attr(n, "srcset")); u != "" {
		return u
	}
	// An embedded picture has no address. A one-pixel GIF is a placeholder.
	if src := strings.TrimSpace(attr(n, "src")); strings.HasPrefix(strings.ToLower(src), "data:image/") && !strings.Contains(src, "R0lGODlhAQAB") {
		sum := sha256.Sum256([]byte(src))
		return "data:image#" + hex.EncodeToString(sum[:6])
	}
	return ""
}

// srcsetSource returns the first usable candidate. A comma inside an address
// belongs to it, as in the HTML standard.
func srcsetSource(base, set string) string {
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
// labelable child. A field's current value and its options are not labels. The
// value is false if only a script or a style rule may give the label words.
func nativeLabels(root *html.Node, ids map[string]*html.Node) map[*html.Node]bool {
	named := map[*html.Node]bool{}
	for label := range root.Descendants() {
		if label.Type != html.ElementNode || label.Data != "label" {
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
		// The standard for names reads a hidden label too, however it is hidden.
		if target != nil && accessibleName(label, ids) != "" {
			named[target] = true
		} else if target != nil && labelUnsure(label) {
			named[target] = named[target] // known, but no proof
		}
	}
	return named
}

func observeControl(n *html.Node, ids map[string]*html.Node, native map[*html.Node]bool, c *seo.ControlNames) {
	switch n.Data {
	case "input", "button", "select", "textarea":
	default:
		if !actsAsButton(n) {
			return
		}
	}
	kind := strings.ToLower(strings.TrimSpace(attr(n, "type")))
	if n.Data == "input" && kind == "hidden" {
		return
	}
	// A <label> names form controls only, not an element with a role.
	named := native[n] && !actsAsButton(n) || accessibleName(n, ids) != ""
	button := n.Data == "button" || inputButton(n) || actsAsButton(n)
	_, labelled := native[n]
	if !named && (labelled && !actsAsButton(n) || nameUnsure(n, ids) || spamTrap(n)) {
		if button {
			c.UnsureButtons++
		} else {
			c.UnsureFields++
		}
		return
	}
	if button {
		c.Buttons++
		if !named {
			c.UnnamedButtons++
		}
		return
	}
	c.Fields++
	// HTML-AAM uses the placeholder as a last resort for text entries.
	if !named && placeholderName(n) != "" {
		c.PlaceholderOnly++
	} else if !named {
		c.UnlabelledFields++
	}
}

// actsAsButton reports an element that only its role makes a button. A link
// with an address is judged as a link.
func actsAsButton(n *html.Node) bool {
	switch n.Data {
	case "input", "button", "select", "textarea":
		return false
	case "a", "area":
		if hasAttr(n, "href") {
			return false
		}
	}
	roles := strings.Fields(strings.ToLower(attr(n, "role")))
	return len(roles) > 0 && roles[0] == "button"
}

func inputButton(n *html.Node) bool {
	if n.Data != "input" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(attr(n, "type"))) {
	case "image", "button", "submit", "reset":
		return true
	}
	return false
}

func placeholderName(n *html.Node) string {
	if !takesText(n) {
		return ""
	}
	return cmp.Or(nameText(attr(n, "placeholder")), nameText(attr(n, "aria-placeholder")))
}

func takesText(n *html.Node) bool {
	if n.Data != "input" {
		return n.Data == "textarea"
	}
	switch strings.ToLower(strings.TrimSpace(attr(n, "type"))) {
	case "hidden", "date", "month", "week", "time", "datetime-local", "range", "color", "checkbox", "radio", "file", "submit", "image", "reset", "button":
		return false
	}
	return true // Unknown input types fall back to text.
}
