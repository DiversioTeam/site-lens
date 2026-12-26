package extract

import (
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// scriptOnly reports a page whose content appears only after scripts run.
// A short notice such as "Loading" counts when it sits in a framework's root.
func scriptOnly(root *html.Node, out *seo.PageExtraction) bool {
	if len(out.Links) > 0 || len(out.Images) > 0 || out.H1Count > 0 {
		return false
	}
	scripts, mount := false, false
	for n := range root.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "iframe", "frame", "video", "audio", "object", "embed", "canvas", "svg", "form":
			return false
		case "script":
			kind := strings.ToLower(cleanContentType(attr(n, "type")))
			scripts = scripts || kind == "" || kind == "module" || strings.HasSuffix(kind, "javascript")
		}
		mount = mount || slices.Contains([]string{"root", "app", "__next", "__nuxt", "app-root", "___gatsby"}, attr(n, "id")) || n.Data == "app-root"
	}
	return scripts && (out.ContentSignals.EmptyBody || mount && len(out.H2)+len(out.H3) == 0 && TextUnits(out.WordCount, out.MainText) <= 10)
}

// trackingPixel reports an image that nobody is meant to see. An image that
// fades in may also start transparent, so transparency alone is no proof.
func trackingPixel(n *html.Node) bool {
	style := map[string]string{"width": attr(n, "width"), "height": attr(n, "height")}
	for decl := range strings.SplitSeq(strings.ToLower(attr(n, "style")), ";") {
		k, v, _ := strings.Cut(decl, ":")
		style[strings.TrimSpace(k)] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
	}
	tiny := func(v string) bool {
		v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "px"))
		return v == "0" || v == "1"
	}
	return tiny(style["width"]) && tiny(style["height"]) || style["position"] == "fixed" && strings.Trim(style["opacity"], "0.%") == "" && style["opacity"] != ""
}

// skipLink reports an early link that jumps to the content of the same page.
func skipLink(root, n *html.Node, ids map[string]*html.Node) bool {
	id, ok := strings.CutPrefix(strings.TrimSpace(attr(n, "href")), "#")
	if !ok || id == "" || accessibleName(n, ids) == "" {
		return false
	}
	target := ids[id]
	if target == nil {
		for a := range root.Descendants() {
			if a.Data == "a" && attr(a, "name") == id {
				target = a
				break
			}
		}
	}
	if target == nil {
		return false
	}
	for p := target; p != nil; p = p.Parent {
		if p.Data == "nav" || p.Data == "header" || p.Data == "footer" || p.Data == "form" || attr(p, "role") == "navigation" {
			return false
		}
	}
	h1 := false
	for d := range target.Descendants() {
		if d.Data == "nav" || d == n {
			return false
		}
		h1 = h1 || d.Data == "h1"
	}
	words := strings.ToLower(attr(n, "class") + " " + attr(n, "id") + " " + id)
	return h1 || slices.ContainsFunc([]string{"skip", "content", "main", "inhalt", "contenu", "contenido", "honbun"}, func(w string) bool { return strings.Contains(words, w) })
}
