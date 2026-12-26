package extract

import (
	"fmt"
	"slices"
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
	if n.Data == "img" {
		text = "no text description"
	}
	if name != "" {
		text = "Name “" + shortExample(exampleText(name), 64) + "”"
	}
	if id := attr(n, "id"); id != "" && ids[id] != nil && ids[id] != n && (n.Data == "input" || n.Data == "select" || n.Data == "textarea") {
		text += ". An earlier element has the same ID, so a label for this ID does not reach this field"
	}
	note := ""
	if text == "no name" && looseLabel(n, ids) {
		note = LooseLabel
	}
	tag := "<" + n.Data
	keys := []string{"id", "for", "type", "name", "role", "title", "placeholder", "alt", "hidden", "tabindex", "href"}
	for _, a := range n.Attr {
		if strings.HasPrefix(a.Key, "aria-") {
			keys = append(keys, a.Key)
		}
	}
	for _, key := range append(append(append(keys, "src"), lazySources...), "class") {
		if !hasAttr(n, key) {
			continue
		}
		v := attr(n, key)
		if key == "href" || key == "src" || slices.Contains(lazySources, key) {
			v = normalize.RedactURL(v) // A space does not end it.
		}
		v = exampleText(v)
		if (key == "href" || key == "src") && strings.HasPrefix(strings.ToLower(v), "data:") {
			continue
		}
		part := fmt.Sprintf(" %s=%q", key, shortExample(v, 80))
		// An empty value is why such a button has no name. Never keep a filled one.
		if key == "type" && n.Data == "input" && hasAttr(n, "value") && strings.TrimSpace(attr(n, "value")) == "" && slices.Contains([]string{"submit", "button", "reset"}, strings.ToLower(v)) {
			part += ` value=""`
		}
		if utf8.RuneCountInString(tag+part+"> "+text) <= 200 {
			tag += part
		}
	}
	return shortExample(tag+"> "+text, 200) + note
}

// LooseLabel follows an example when looseLabel is true.
const LooseLabel = ". A label is beside it, but the code does not connect them"

// looseLabel finds a label that people see beside a field, but that the code
// does not connect to it.
func looseLabel(n *html.Node, ids map[string]*html.Node) bool {
	if n.Data != "input" && n.Data != "select" && n.Data != "textarea" {
		return false
	}
	label := n.Parent
	for label != nil && label.Data != "label" {
		label = label.Parent
	}
	if label == nil {
		for s := n.PrevSibling; s != nil; s = s.PrevSibling {
			if s.Type == html.ElementNode {
				label = s
				break
			}
		}
	}
	if label == nil || label.Data != "label" || hiddenUpTo(label, nil, false) || visuallyHidden(label) || isConcealed(label) || accessibleName(label, ids) == "" {
		return false
	}
	return ids[attr(label, "for")] == nil // Or else it names another field.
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
	a := &out.Accessibility
	if a.Locators == nil {
		a.Locators = map[string][]string{}
	}
	key := causeLocator(n)
	// Bound distinct causes. An unknown cause prevents automatic downgrades.
	if len(a.Locators[code]) >= 32 {
		key = ""
	}
	if !slices.Contains(a.Locators[code], key) {
		a.Locators[code] = append(a.Locators[code], key)
	}
	rememberExample(out, code, n, ids)
}

func rememberExample(out *seo.PageExtraction, code string, n *html.Node, ids map[string]*html.Node) {
	samples := out.Accessibility.Elements
	if len(samples[code]) < 3 {
		samples[code] = append(samples[code], elementExample(n, ids))
	}
}

// RepeatedElement counts each distinct cause once per affected page.
// Pages without examples remain in the denominator.
func RepeatedElement(pages map[string][]string) (string, int) {
	counts := map[string]int{}
	for _, keys := range pages {
		for j, key := range keys {
			if key != "" && !slices.Contains(keys[:j], key) {
				counts[key]++
			}
		}
	}
	best, n := "", 0
	for key, count := range counts {
		if count >= 3 && 5*count >= 4*len(pages) && (count > n || count == n && key < best) {
			best, n = key, count
		}
	}
	return best, n
}

// OnlyElement reports whether one element is the whole cause on every page.
func OnlyElement(pages map[string][]string, element string) bool {
	for _, keys := range pages {
		if len(keys) == 0 || slices.ContainsFunc(keys, func(k string) bool { return k != element }) {
			return false
		}
	}
	return element != ""
}

// SameElement compares a stored example with a locator such as a.item.nav.
func SameElement(example, locator string) bool {
	// The fragment parser fails on a select without a page around it.
	page, err := html.Parse(strings.NewReader(example))
	if err != nil {
		return false
	}
	for n := range page.Descendants() {
		if n.Type == html.ElementNode && n.Data != "html" && n.Data != "head" && n.Data != "body" {
			return elementLocator(n) == locator
		}
	}
	return false
}

// Page builders put the same class on every element of a kind. It says nothing
// about a shared layout.
var builderClasses = []string{"ng-", "et_pb_", "et-", "elementor-", "wp-block-", "wp-image-", "wp-element-", "vc_", "wpb_", "fl-", "fusion-", "brxe-", "wixui-", "framer-", "w-", "css-", "sc-", "attachment-", "size-", "align"}

// causeLocator names an element only if its name can tell it from others.
func causeLocator(n *html.Node) string {
	key := elementLocator(n)
	if key == "" || attr(n, "id") != "" || attr(n, "name") != "" {
		return key
	}
	for _, class := range strings.Fields(attr(n, "class")) {
		if !slices.ContainsFunc(builderClasses, func(p string) bool { return strings.HasPrefix(class, p) }) {
			return key
		}
	}
	// The header, the footer and the menu are shared by themselves.
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Data == "header" || p.Data == "footer" || p.Data == "nav" {
			return key
		}
	}
	return ""
}

func elementLocator(n *html.Node) string {
	classes := strings.Fields(attr(n, "class"))
	slices.Sort(classes)
	key := n.Data
	if id := attr(n, "id"); id != "" {
		key += "#" + exampleText(id)
	}
	for _, class := range slices.Compact(classes) {
		key += "." + exampleText(class)
	}
	if name := attr(n, "name"); name != "" {
		key += fmt.Sprintf("[name=%q]", exampleText(name))
	}

	if len(key) > 200 || key == n.Data {
		return ""
	}
	return key
}
