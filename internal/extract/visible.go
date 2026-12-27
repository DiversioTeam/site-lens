package extract

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// scriptOnly reports a page whose content appears only after scripts run.
// A notice such as "Loading…" counts when it sits in a framework's root.
func scriptOnly(root *html.Node, out *seo.PageExtraction) bool {
	if len(out.Links) > 0 || len(out.Images) > 0 || out.H1Count > 1 {
		return false
	}
	announced := out.MainText != "" && announcedAsBusy(root, out.MainText)
	headings := slices.Concat(out.H2, out.H3)
	if out.H1Count > 0 {
		headings = append(headings, out.H1)
	}
	if slices.ContainsFunc(headings, func(s string) bool { return s == "" || !loadingText(s, announced) }) {
		return false
	}
	scripts, mount := false, false
	waiting := out.MainText != "" && loadingText(out.MainText, announced)
	var content func(*html.Node) bool
	content = func(n *html.Node) bool {
		if n.Type == html.ElementNode {
			if executable(n) {
				scripts = true
			}
			if n.Data != "head" && skippedTextElements[n.Data] && n.Data != "svg" {
				return false
			}
			// A hidden part is no content, but its scripts still run.
			if hiddenUpTo(n, n.Parent, true) {
				for d := range n.Descendants() {
					scripts = scripts || executable(d)
				}
				return false
			}
			switch n.Data {
			case "iframe", "frame", "video", "audio", "object", "embed", "select", "textarea", "button":
				return true
			case "input":
				if !strings.EqualFold(strings.TrimSpace(attr(n, "type")), "hidden") {
					return true
				}
			case "svg":
				if waiting && spinner(n) {
					return false
				}
			case "path", "rect", "circle", "ellipse", "line", "polygon", "polyline", "image", "use":
				if n.Namespace == "svg" {
					return true
				}
			case "symbol", "defs":
				return false // A set of icons draws nothing by itself.
			}
			mount = mount || n.Data == "app-root" || slices.Contains([]string{"root", "app", "__next", "__nuxt", "app-root", "___gatsby"}, attr(n, "id"))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if content(c) {
				return true
			}
		}
		return false
	}
	if content(root) || !scripts {
		return false
	}
	return out.ContentSignals.EmptyBody || mount && waiting
}

// executable reports a script that browsers run. Parsed noscript content has
// no script elements, because the parser keeps it as text.
func executable(n *html.Node) bool {
	if n.Type != html.ElementNode || n.Data != "script" {
		return false
	}
	kind := strings.ToLower(cleanContentType(attr(n, "type")))
	return kind == "" || kind == "module" || strings.HasSuffix(kind, "javascript")
}

// spinner reports a small drawing without words, as beside a loading message.
func spinner(n *html.Node) bool {
	shapes := 0
	for d := range n.Descendants() {
		if d.Type == html.TextNode && d.Parent.Data == "text" && strings.TrimSpace(d.Data) != "" || d.Data == "image" {
			return false
		}
		switch d.Data {
		case "path", "rect", "circle", "ellipse", "line", "polygon", "polyline", "use":
			shapes++
		}
	}
	return shapes <= 12
}

// announcedAsBusy reports that the markup itself calls all the text a message
// about progress.
func announcedAsBusy(root *html.Node, text string) bool {
	for n := range root.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(attr(n, "role")))
		if (strings.EqualFold(attr(n, "aria-busy"), "true") || role == "status" || role == "progressbar") && cleanText(textContent(n)) == text {
			return true
		}
	}
	return false
}

// loadingText accepts only words that ask to wait, with at most two more, as in
// "Loading your dashboard" or "Loading photos…". "Loading dock open" and "Page
// loading speed" are content. Announced text needs no dots.
func loadingText(text string, announced bool) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if utf8.RuneCountInString(text) > 40 {
		return false
	}
	if strings.Trim(text, ". …") == "" {
		return true
	}
	for _, wait := range []string{"loading", "please wait", "wird geladen", "lädt", "chargement", "cargando", "caricamento", "carregando", "laden...", "laden…", "ładowanie", "読み込み", "加载", "로딩", "загрузка", "جارٍ التحميل", "جاري التحميل", "טוען"} {
		if before, after, ok := strings.Cut(text, wait); ok {
			if last, _ := utf8.DecodeLastRuneInString(before); wait == "loading" && unicode.IsLetter(last) {
				continue // Downloading is content.
			}
			split := func(s string) []string {
				return strings.FieldsFunc(strings.ReplaceAll(s, "please wait", " "), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
			}
			first, rest := split(before), split(after)
			if wait == "loading" && !announced && !strings.Contains(text, "please wait") && !strings.Contains(text, "...") && !strings.Contains(text, "…") {
				subject := []string{"app", "application", "page", "content", "data", "site"}
				switch {
				case len(first) > 0 && len(rest) > 0:
					return false
				case len(first) > 0: // Page loading
					return len(first) <= 2 && slices.Contains(subject, first[len(first)-1])
				case len(rest) > 0 && !slices.Contains([]string{"your", "the", "this"}, rest[0]):
					return len(rest) == 1 && slices.Contains(subject, rest[0])
				}
			}
			return len(first)+len(rest) <= 2
		}
	}
	return false
}

// trackingPixel reports an image that nobody is meant to see. An image that
// fades in may also start transparent, so transparency alone is no proof.
func trackingPixel(n *html.Node) bool {
	style := map[string]string{"width": attr(n, "width"), "height": attr(n, "height")}
	for decl := range strings.SplitSeq(strings.ToLower(attr(n, "style")), ";") {
		k, v, _ := strings.Cut(decl, ":")
		style[strings.TrimSpace(k)] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
	}
	// Some pages start with a tiny copy or give the real size as a minimum.
	if hasAttr(n, "srcset") || slices.ContainsFunc(lazySources, func(key string) bool { return hasAttr(n, key) }) || style["min-width"] != "" || style["min-height"] != "" {
		return false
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
	if hiddenUpTo(target, nil, true) {
		return false
	}
	h1 := target.Data == "h1"
	for d := range target.Descendants() {
		if d.Data == "nav" || d == n {
			return false
		}
		h1 = h1 || d.Data == "h1"
	}
	words := strings.ToLower(attr(n, "class") + " " + attr(n, "id") + " " + id)
	return h1 || slices.ContainsFunc([]string{"skip", "content", "main", "inhalt", "contenu", "contenido", "honbun"}, func(w string) bool { return strings.Contains(words, w) })
}

// nameUnsure reports a control whose missing name proves no barrier: a script
// can reveal hidden words inside it, or its class hides the control itself.
func nameUnsure(n *html.Node) bool {
	classes := strings.Fields(strings.ToLower(attr(n, "class")))
	if slices.ContainsFunc(classes, func(c string) bool { return c == "d-none" || c == "display-none" || c == "hidden" || c == "is-hidden" }) &&
		!slices.ContainsFunc(classes, func(c string) bool { // Shown again on some screens.
			return strings.Contains(c, ":") || strings.HasPrefix(c, "d-") && c != "d-none"
		}) {
		return true
	}
	if namedByScript(n, true) || drawnName(n) != "" {
		return true
	}
	if n.Data == "input" {
		return menuSwitch(n)
	}
	// These slider libraries name their own arrows when they start.
	if slices.ContainsFunc(classes, func(c string) bool {
		return strings.HasPrefix(c, "splide__arrow") || c == "swiper-button-next" || c == "swiper-button-prev"
	}) {
		return true
	}
	if n.Data != "button" && n.Data != "a" && !actsAsButton(n) {
		return false
	}
	// A script of a sharing service draws the icon and the name.
	if n.Data == "a" && n.FirstChild == nil && slices.ContainsFunc(classes, func(c string) bool {
		return strings.HasPrefix(c, "a2a_") || strings.HasPrefix(c, "addthis_button")
	}) {
		return true
	}
	for d := range n.Descendants() {
		if d.Type == html.TextNode && strings.TrimSpace(d.Data) != "" && !hiddenUpTo(d, n, false) {
			continue
		}
		if d.Type == html.ElementNode && hasAttr(d, "hidden") && nameText(rawTextContent(d)) != "" {
			return true
		}
	}
	return false
}

// namedByScript reports a control that a script names. Vue, Alpine, Angular and
// Knockout write their directives into the page. Hidden parts name nothing.
func namedByScript(n *html.Node, control bool) bool {
	if boundName(n, control) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && !hiddenUpTo(c, n, true) && (!isConcealed(c) || isConcealed(n)) && namedByScript(c, false) {
			return true
		}
	}
	return false
}

func boundName(n *html.Node, control bool) bool {
	for _, a := range n.Attr {
		key := a.Key
		if strings.HasPrefix(key, "data-ng-") {
			key = strings.TrimPrefix(key, "data-")
		}
		switch key {
		case "v-text", "v-html", "x-text", "x-html", "ng-bind", "ng-bind-html", "ng-bind-template", "[innertext]", "[innerhtml]", "[textcontent]":
			return true
		case "v-bind", "x-bind": // They can set any attribute.
			// An object in the page itself says which ones.
			if (control || n.Data == "img") && (!strings.HasPrefix(strings.TrimSpace(a.Val), "{") || strings.Contains(a.Val, "...") || objectName.MatchString(a.Val)) {
				return true
			}
		case "data-bind":
			if knockoutName(a.Val, inputButton(n)) {
				return true
			}
		}
		bound := false
		for _, prefix := range []string{":", "v-bind:", "x-bind:", "ng-attr-", "[attr.", "bind-attr.", "["} {
			if rest, ok := strings.CutPrefix(key, prefix); ok {
				key, bound = strings.TrimSuffix(rest, "]"), true
				break
			}
		}
		if !bound {
			continue
		}
		key, _, _ = strings.Cut(key, ".") // a modifier
		switch key {
		case "aria-label", "aria-labelledby", "arialabel", "arialabelledby", "arialabelledbyelements", "title":
			return true
		case "alt":
			if n.Data == "img" || n.Data == "area" || n.Data == "input" && strings.EqualFold(strings.TrimSpace(attr(n, "type")), "image") {
				return true
			}
		case "id": // A label can point to it.
			if control && (n.Data == "input" || n.Data == "select" || n.Data == "textarea") {
				return true
			}
		case "value":
			if inputButton(n) && !strings.EqualFold(strings.TrimSpace(attr(n, "type")), "image") {
				return true
			}
		case "placeholder":
			if control && takesText(n) {
				return true
			}
		}
	}
	return false
}

var objectName = regexp.MustCompile(`(?i)(^|[\s{,'"\[:.])(aria-?label|aria-?labelledby|title|alt|id|value|placeholder|(v-|x-)?(text|html)|innertext|innerhtml|textcontent)['"\]]*\s*[:,}(]`)

var knockoutAttribute = regexp.MustCompile(`(^|[\s{,'"])(aria-label|aria-labelledby|title|alt)['"]?\s*:`)

// knockoutName reads the bindings between the outer commas of a data-bind.
func knockoutName(rules string, button bool) bool {
	for rules != "" {
		end := cssEnd(rules, ",")
		name, value, _ := strings.Cut(rules[:end], ":")
		rules = rules[min(end+1, len(rules)):]
		switch strings.Trim(name, " \t\r\n'\"") {
		case "text", "html":
			return true
		case "value":
			if button {
				return true
			}
		case "attr":
			if knockoutAttribute.MatchString(value) {
				return true
			}
		}
	}
	return false
}

// menuSwitch finds the checkbox that opens a menu without a script. Styles hide
// it and draw its label, so nobody fills it in.
func menuSwitch(n *html.Node) bool {
	id := attr(n, "id")
	if !strings.EqualFold(strings.TrimSpace(attr(n, "type")), "checkbox") || id == "" {
		return false
	}
	name := strings.ToLower(id + " " + attr(n, "class"))
	menu := slices.ContainsFunc([]string{"menu", "nav", "burger", "drawer"}, func(s string) bool { return strings.Contains(name, s) })
	root := n
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Data == "form" {
			return false
		}
		menu = menu || siteFrame(p) && p.Data != "footer"
		root = p
	}
	if !menu {
		return false
	}
	for d := range root.Descendants() {
		if d.Data == "label" && attr(d, "for") == id {
			return true
		}
	}
	return false
}

// spamTrap finds fields that people must leave empty. A label would expose them.
func spamTrap(n *html.Node) bool {
	for _, key := range []string{"id", "name", "class"} {
		v := strings.ToLower(attr(n, key))
		for _, word := range []string{"honeypot", "honey-pot", "honey_pot", "botcheck", "bot-check", "_gotcha", "hp_field"} {
			if strings.Contains(v, word) {
				return true
			}
		}
	}
	return false
}
