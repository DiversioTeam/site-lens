package extract

import (
	"mime"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// CanonicalDeclaration resolves a declaration while preserving malformed
// input as redacted evidence for review.
func CanonicalDeclaration(source, baseURL, raw string) seo.CanonicalDeclaration {
	c := seo.CanonicalDeclaration{Source: source, Raw: normalize.RedactURL(raw)}
	value := strings.TrimSpace(raw)
	url, _, ok := resolveHTTPLinkMustParse(baseURL, value)
	switch {
	case value == "":
		c.Error = "empty_target"
	case !ok || strings.ContainsAny(value, " \r\n\t<>"):
		c.Error = "invalid_target"
	case strings.Contains(value, "#"):
		c.Error = "fragment"
	default:
		c.URL = normalize.RedactURL(url)
	}
	return c
}

func htmlCanonical(baseURL string, n *html.Node) seo.CanonicalDeclaration {
	c := CanonicalDeclaration("html", baseURL, attr(n, "href"))
	if c.Error != "" {
		return c
	}
	if n.Parent == nil || n.Parent.Data != "head" {
		c.URL, c.Error = "", "outside_head"
	}
	for _, attrName := range []string{"hreflang", "lang", "media", "type"} {
		if hasAttr(n, attrName) {
			c.URL, c.Error = "", "alternate_attributes"
			break
		}
	}
	return c
}

// Canonical Link fields may contain multiple link-values, commas inside
// references, quoted parameters or both. Keep each declaration in wire order.
func HTTPCanonicals(baseURL string, fields []string) []seo.CanonicalDeclaration {
	var out []seo.CanonicalDeclaration
	forEachLink(fields, func(value string) { out = addHTTPLink(out, baseURL, value) })
	return out
}

func forEachLink(fields []string, visit func(string)) {
	for _, field := range fields {
		start := 0
		var angle, quoted, escaped bool
		for i, r := range field {
			switch {
			case escaped:
				escaped = false
			case quoted && r == '\\':
				escaped = true
			case !angle && r == '"':
				quoted = !quoted
			case quoted:
				continue
			case r == '<':
				angle = true
			case r == '>':
				angle = false
			case r == ',' && !angle:
				visit(field[start:i])
				start = i + 1
			}
		}
		visit(field[start:])
	}
}

var malformedCanonicalRel = regexp.MustCompile(`(?i);\s*rel\s*=\s*(?:"[^"]*\bcanonical\b|canonical\b)`)

func addHTTPLink(out []seo.CanonicalDeclaration, baseURL, link string) []seo.CanonicalDeclaration {
	link = strings.TrimSpace(link)
	raw, params, closed := strings.Cut(link, ">")
	raw, opened := strings.CutPrefix(raw, "<")
	if !closed {
		raw, params, _ = strings.Cut(raw, ";")
		params = ";" + params
	}
	_, attributes, err := mime.ParseMediaType("link" + strings.TrimSpace(params))
	if err != nil {
		if !malformedCanonicalRel.MatchString(params) {
			return out
		}
	} else if !slices.Contains(strings.Fields(strings.ToLower(attributes["rel"])), "canonical") {
		return out
	}
	c := CanonicalDeclaration("http", baseURL, raw)
	if err != nil || !opened || !closed {
		c.URL, c.Error = "", "invalid_link"
	} else if attributes["anchor"] != "" {
		c.URL, c.Error = "", "alternate_context"
	}
	return append(out, c)
}

// UniqueCanonical returns no preference when valid signals disagree. Repeated
// equivalent declarations remain in the evidence for auditing.
func UniqueCanonical(declarations []seo.CanonicalDeclaration) (url string, conflict bool) {
	var key string
	for _, c := range declarations {
		if c.Error != "" || c.URL == "" {
			continue
		}
		n, err := normalize.Normalize(c.URL)
		if err != nil {
			continue
		}
		if key != "" && key != n {
			return "", true
		}
		if key == "" {
			key, url = n, c.URL
		}
	}
	return url, false
}

// CanonicalCycles finds members of multi-page loops, excluding paths into them.
func CanonicalCycles(edges map[string]string) map[string]bool {
	done, cycles := map[string]bool{}, map[string]bool{}
	for start := range edges {
		if done[start] {
			continue
		}
		pos := map[string]int{}
		var path []string
		for u := start; u != "" && u != edges[u] && !done[u]; u = edges[u] {
			if i, seen := pos[u]; seen {
				for _, v := range path[i:] {
					cycles[v] = true
				}
				break
			}
			pos[u] = len(path)
			path = append(path, u)
		}
		for _, v := range path {
			done[v] = true
		}
	}
	return cycles
}

// PreferredAddress combines HTML and final response headers for discovery.
func (*HTMLExtractor) PreferredAddress(base string, page seo.PageExtraction, fields []string) string {
	decls := HTTPCanonicals(base, fields)
	decls = append(decls, page.Indexing.Canonicals...)
	url, _ := UniqueCanonical(decls)
	return url
}
