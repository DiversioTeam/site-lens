package extract

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// A page can carry style rules that hide a popup or a menu until a script
// opens it. We read only these rules. Linked stylesheets need more requests,
// so they stay out, and a hidden element is a reason to check, not proof.
//
// Every doubt must end in "not hidden":
//   - a rule that hides counts only outside conditions such as @media
//   - a rule that shows counts everywhere, also with a selector we read partly

const (
	displayRule = iota
	visibilityRule
	animationRule // An animation may show the element at the end.
	beforeRule    // Words that ::before adds.
	afterRule
)

var styleProperties = [2]string{displayRule: "display", visibilityRule: "visibility"}

const (
	maxStyleSteps = 5_000_000 // for one page
	maxStyleRules = 100_000   // Nested blocks can repeat a long list of selectors.
	maxStyleText  = 20_000_000
)

// An unlayered rule wins over every layered one, whatever its selector. With
// !important, the order of the layers turns around.
const unlayered = 1_000_000_000

type styleRule struct {
	selector []compound
	weight   [4]int // !important, layer, selector, order
	hides    bool
	drawn    drawnContent
}

// drawnContent is what ::before or ::after shows: fixed text and attributes.
type drawnContent struct {
	text       string
	attributes []string
}

type compound struct {
	tag, id string
	classes []string
	attrs   []attrTest
	child   bool // the previous part must be the parent
}

type attrTest struct{ key, op, value string }

// styleLayer names a layer inside another one. Zero means outside all layers.
type styleLayer struct {
	outer int
	name  string
}

type pageStyles struct {
	rules  [5]map[string][]styleRule // by property, then by the key of the last part
	shown  map[*html.Node]bool       // a main area that no rule hides, and what is around it
	hidden map[*html.Node]bool
	unseen map[*html.Node][2]bool // visibility: hides, set
	names  map[*html.Node]map[string]bool
	layers map[styleLayer]int
	tops   []int // the outermost layer of each one
	depths []int // how many layers each one stands in, with itself
	order  int   // Counts the stored rules too.
	steps  int
	text   int // Selector bytes read, with repeats.
}

func readStyles(root *html.Node) *pageStyles {
	s := newPageStyles()
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "style" || insideInactive(n) {
			continue
		}
		always, never := mediaCondition(attr(n, "media"))
		if !never {
			s.parse(stripComments(rawTextContent(n)), !always, 0, 0)
		}
	}
	return s
}

func newPageStyles() *pageStyles {
	return &pageStyles{rules: [5]map[string][]styleRule{{}, {}, {}, {}, {}}, hidden: map[*html.Node]bool{}, unseen: map[*html.Node][2]bool{}, names: map[*html.Node]map[string]bool{}, layers: map[styleLayer]int{}, tops: []int{0}, depths: []int{0}}
}

// layer ranks a layer by its first mention. A layer in another one comes before
// the rules that stand directly in the outer one.
func (s *pageStyles) layer(outer int, names string) int {
	if names = strings.TrimSpace(names); names == "" {
		names = fmt.Sprint("#", len(s.layers)) // Without a name, each block is a layer of its own.
	}
	for name := range strings.SplitSeq(names, ".") {
		key := styleLayer{outer, name}
		id := s.layers[key]
		if id == 0 {
			if s.text += 64 + len(name); s.spent() {
				return outer
			}
			id = len(s.tops)
			s.layers[key] = id
			top := id
			if outer != 0 {
				top = s.tops[outer]
			}
			s.tops = append(s.tops, top)
			s.depths = append(s.depths, s.depths[outer]+1)
		}
		outer = id
	}
	return outer
}

func (s *pageStyles) layerRank(id int) int {
	if id == 0 {
		return unlayered
	}
	rank := min(s.tops[id], 9_000) * maxStyleRules
	if s.tops[id] != id {
		return rank + min(id, maxStyleRules-2)
	}
	return rank + maxStyleRules - 1
}

func insideInactive(n *html.Node) bool {
	for n = n.Parent; n != nil; n = n.Parent {
		if n.Type == html.ElementNode && (n.Data == "noscript" || n.Data == "template") {
			return true
		}
	}
	return false
}

func mediaCondition(q string) (always, never bool) {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "", "all", "screen", "only screen":
		return true, false
	case "print", "only print", "speech":
		return false, true
	}
	return false, false
}

func stripComments(css string) string {
	var b strings.Builder
	for {
		before, after, ok := strings.Cut(css, "/*")
		b.WriteString(before)
		if !ok {
			return b.String()
		}
		b.WriteByte(' ')
		_, css, _ = strings.Cut(after, "*/")
	}
}

// cssEnd returns the first position of a stop character outside strings,
// escapes and brackets. The braces around nested blocks count as brackets.
func cssEnd(s, stops string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if depth == 0 && strings.IndexByte(stops, c) >= 0 {
			return i
		}
		switch c {
		case '\\':
			i++
		case '"', '\'':
			for i++; i < len(s) && s[i] != c && s[i] != '\n'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth = max(0, depth-1)
		}
	}
	return len(s)
}

func (s *pageStyles) parse(css string, conditional bool, within, depth int) {
	layer := s.layerRank(within)
	// The rank knows two levels. Below them, a rule only shows and never hides.
	conditional = conditional || s.depths[within] > 2
	for depth < 8 && !s.spent() {
		css = strings.TrimLeftFunc(css, func(r rune) bool { return unicode.IsSpace(r) || r == '}' || r == ';' })
		if css == "" {
			return
		}
		stops := "{"
		if css[0] == '@' {
			stops = "{;"
		}
		end := cssEnd(css, stops)
		if end == len(css) {
			return
		}
		prelude := strings.TrimSpace(css[:end])
		if css[end] == ';' {
			if name, list := atRule(prelude); name == "layer" && s.order < maxStyleRules {
				for name := range strings.SplitSeq(list, ",") {
					s.layer(within, name)
				}
			}
			css = css[end+1:]
			continue
		}
		body := css[end+1:]
		end = cssEnd(body, "}")
		css = body[min(len(body), end+1):]
		body = body[:end]
		if prelude == "" || prelude[0] != '@' {
			s.add(prelude, body, conditional, layer, 0, depth)
			continue
		}
		name, query := atRule(prelude)
		switch name {
		case "media":
			always, never := mediaCondition(query)
			if !never {
				s.parse(body, conditional || !always, within, depth+1)
			}
		case "layer":
			s.parse(body, conditional, s.layer(within, query), depth+1)
		case "supports", "container", "scope", "starting-style":
			s.parse(body, true, within, depth+1)
		}
	}
}

func atRule(prelude string) (name, query string) {
	name = prelude[1:]
	if i := strings.IndexFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '(' }); i >= 0 {
		name, query = name[:i], name[i:]
	}
	return strings.ToLower(name), query
}

// add stores one rule. The extra weight stands for outer selectors that a
// nested rule carries and that we do not read.
func (s *pageStyles) add(prelude, body string, conditional bool, layer, extra, depth int) {
	if depth > 8 || s.spent() {
		return
	}
	var nested [][2]string
	type value struct{ set, hides, important bool }
	var values [2]value
	moves := false
	var content struct {
		drawnContent
		set, important bool
	}
	for body != "" {
		end := cssEnd(body, ";{")
		decl, block := body[:end], end < len(body) && body[end] == '{'
		body = body[min(len(body), end+1):]
		if block {
			end = cssEnd(body, "}")
			nested = append(nested, [2]string{strings.TrimSpace(decl), body[:end]})
			body = body[min(len(body), end+1):]
			continue
		}
		key, raw, _ := strings.Cut(decl, ":")
		v := strings.ToLower(strings.Join(strings.Fields(raw), " "))
		v, important := strings.CutSuffix(strings.ReplaceAll(v, "! important", "!important"), "!important")
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "content" && (important || !content.important) {
			content.drawnContent, content.set, content.important = contentValue(v), true, important
		}
		// A delay alone moves nothing. The name says which animation runs.
		short := strings.TrimPrefix(key, "-webkit-")
		moves = moves || (short == "animation" || short == "animation-name") && v != "none"
		for property, name := range styleProperties {
			// The property "all" resets both.
			if key != name && key != "all" || values[property].important && !important {
				continue
			}
			hides := key == "display" && v == "none" || key == "visibility" && (v == "hidden" || v == "collapse")
			values[property] = value{true, hides, important}
		}
	}
	// Nested rules only show. They come last, so they win a tie.
	defer func() {
		for _, rule := range nested {
			if !strings.HasPrefix(rule[0], "@") {
				s.add(withoutParent(rule[0]), rule[1], true, layer, extra+10_000, depth+1)
			} else if name, query := atRule(rule[0]); name != "media" {
				s.add(prelude, rule[1], true, layer, extra, depth+1)
			} else if _, never := mediaCondition(query); !never {
				s.add(prelude, rule[1], true, layer, extra, depth+1)
			}
		}
	}()
	if values[displayRule].hides || values[visibilityRule].hides {
		content.drawnContent, content.set = drawnContent{}, true
	}
	if !values[displayRule].set && !values[visibilityRule].set && !moves && !content.set {
		return
	}
	for rest := prelude; rest != "" && !s.spent(); {
		end := cssEnd(rest, ",")
		raw := strings.TrimSpace(rest[:end])
		rest = rest[min(len(rest), end+1):]
		s.text += len(raw) + 1
		if at := addedPart.FindStringSubmatchIndex(raw); at != nil {
			// A selector that we read partly would name too much. A rule that
			// removes the words must always apply.
			selector, weight, exact, ok := parseSelector(raw[:at[0]])
			if named := content.text != "" || content.attributes != nil; ok && exact && content.set && (named || !conditional) {
				s.order++
				property, rank, important := beforeRule, layer, 0
				if strings.EqualFold(raw[at[2]:at[3]], "after") {
					property = afterRule
				}
				if content.important {
					rank, important = -layer, 1
				}
				key := selector[len(selector)-1].key()
				s.rules[property][key] = append(s.rules[property][key], styleRule{selector: selector, weight: [4]int{important, rank, weight + extra, s.order}, drawn: content.drawnContent})
			}
			continue
		}
		selector, weight, exact, ok := parseSelector(raw)
		if !ok {
			continue
		}
		weight += extra
		s.order++
		key := selector[len(selector)-1].key()
		if moves {
			s.rules[animationRule][key] = append(s.rules[animationRule][key], styleRule{selector: selector})
		}
		for property, v := range values {
			if !v.set || v.hides && (conditional || !exact || temporaryState(selector)) {
				continue
			}
			important := 0
			if v.important {
				important = 1
			}
			rank := layer
			if v.important {
				rank = -layer
			}
			s.rules[property][key] = append(s.rules[property][key], styleRule{selector: selector, weight: [4]int{important, rank, weight, s.order}, hides: v.hides})
		}
	}
}

// withoutParent drops the sign for the outer selector. The rest matches more.
func withoutParent(selector string) string {
	var b strings.Builder
	for i := range len(selector) {
		if selector[i] != '&' {
			b.WriteByte(selector[i])
		} else if i+1 == len(selector) || strings.IndexByte(".:#[", selector[i+1]) < 0 {
			b.WriteByte('*')
		}
	}
	return b.String()
}

// temporaryState finds rules that end when the page's scripts start.
func temporaryState(selector []compound) bool {
	for _, c := range selector {
		names := append([]string{c.id}, c.classes...)
		for _, a := range c.attrs {
			names = append(names, a.key)
		}
		if slices.ContainsFunc(names, func(name string) bool {
			name = strings.ToLower(name)
			return strings.Contains(name, "cloak") || strings.Contains(name, "no-js") || strings.Contains(name, "nojs") || strings.Contains(name, "loading") || strings.Contains(name, "preload")
		}) {
			return true
		}
	}
	return false
}

func (c compound) key() string {
	switch {
	case c.id != "":
		return "#" + c.id
	case len(c.classes) > 0:
		return "." + c.classes[0]
	}
	return cmp.Or(c.tag, "*")
}

// parseSelector reports exact=false when it had to drop a condition. Such a
// selector can match too much. Selectors that need a pointer, the keyboard or
// a pseudo-element are left out.
func parseSelector(raw string) (parts []compound, weight int, exact, ok bool) {
	exact = true
	var c compound
	empty, child := true, false
	finish := func() {
		if !empty {
			c.child = child
			parts = append(parts, c)
			c, empty, child = compound{}, true, false
		}
	}
	for raw != "" {
		switch ch := raw[0]; {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f':
			finish()
			raw = raw[1:]
		case ch == '>':
			finish()
			child, raw = true, raw[1:]
		case ch == '+' || ch == '~':
			// The part before it is a sibling. Drop it.
			finish()
			if len(parts) == 0 {
				return nil, 0, false, false
			}
			child = parts[len(parts)-1].child
			parts, exact, raw = parts[:len(parts)-1], false, raw[1:]
			if child && len(parts) == 0 {
				child = false
			}
		case ch == '*':
			empty, raw = false, raw[1:]
		case ch == '#' || ch == '.':
			name, rest := cssName(raw[1:])
			if name == "" {
				return nil, 0, false, false
			}
			if ch == '#' {
				if c.id != "" && c.id != name {
					return nil, 0, false, false
				}
				c.id, weight = name, weight+10_000
			} else {
				c.classes, weight = append(c.classes, name), weight+100
			}
			empty, raw = false, rest
		case ch == '[':
			end := cssEnd(raw[1:], "]") + 1
			test, good := parseAttrTest(raw[1:end])
			if good {
				c.attrs = append(c.attrs, test)
			} else {
				exact = false
			}
			weight += 100
			empty, raw = false, raw[min(len(raw), end+1):]
		case ch == ':':
			if strings.HasPrefix(raw, "::") {
				return nil, 0, false, false
			}
			name, rest := cssName(raw[1:])
			if strings.HasPrefix(rest, "(") {
				end := cssEnd(rest[1:], ")") + 1
				rest = rest[min(len(rest), end+1):]
			}
			switch strings.ToLower(name) {
			case "", "hover", "focus", "focus-within", "focus-visible", "active", "target", "target-within", "before", "after", "first-line", "first-letter":
				return nil, 0, false, false
			case "root":
				c.tag = "html"
			default:
				exact = false
			}
			// Assume the most for a condition we do not read.
			weight += 100
			if !exact {
				weight += 10_000
			}
			empty, raw = false, rest
		default:
			name, rest := cssName(raw)
			if name == "" || c.tag != "" {
				return nil, 0, false, false
			}
			c.tag, weight = strings.ToLower(name), weight+1
			empty, raw = false, rest
		}
	}
	finish()
	if len(parts) > 6 {
		parts, exact = parts[len(parts)-6:], false
	}
	return parts, weight, exact, len(parts) > 0
}

func cssName(s string) (name, rest string) {
	var b strings.Builder
	for s != "" {
		if s[0] == '\\' && len(s) > 1 {
			hex := 1
			for hex < len(s) && hex < 7 && strings.IndexByte("0123456789abcdefABCDEF", s[hex]) >= 0 {
				hex++
			}
			if hex > 1 {
				code, _ := strconv.ParseInt(s[1:hex], 16, 32)
				b.WriteRune(rune(code))
				s = s[hex:]
				if s != "" && (s[0] == ' ' || s[0] == '\n' || s[0] == '\t') {
					s = s[1:]
				}
				continue
			}
			s = s[1:]
			_, size := utf8.DecodeRuneInString(s)
			b.WriteString(s[:size])
			s = s[size:]
			continue
		}
		c := s[0]
		if c < 0x80 && c != '-' && c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			break
		}
		b.WriteByte(c)
		s = s[1:]
	}
	return b.String(), s
}

func parseAttrTest(s string) (attrTest, bool) {
	key, rest := cssName(strings.TrimSpace(s))
	rest = strings.TrimSpace(rest)
	t := attrTest{key: strings.ToLower(key)}
	if rest == "" {
		return t, key != ""
	}
	i := strings.IndexByte(rest, '=')
	if key == "" || i < 0 || i > 1 {
		return t, false
	}
	t.op, rest = rest[:i+1], strings.TrimSpace(rest[i+1:])
	if len(rest) > 1 && (rest[0] == '"' || rest[0] == '\'') && rest[len(rest)-1] == rest[0] {
		t.value = rest[1 : len(rest)-1]
		return t, !strings.Contains(t.value, `\`)
	}
	t.value, rest = cssName(rest)
	return t, rest == "" // A flag such as "i" is not read.
}

func (t attrTest) match(n *html.Node) bool {
	if !hasAttr(n, t.key) {
		return false
	}
	v := attr(n, t.key)
	switch t.op {
	case "":
		return true
	case "=":
		return v == t.value || t.key == "type" && strings.EqualFold(v, t.value)
	case "~=":
		return slices.Contains(strings.Fields(v), t.value)
	case "|=":
		return v == t.value || strings.HasPrefix(v, t.value+"-")
	case "^=":
		return t.value != "" && strings.HasPrefix(v, t.value)
	case "$=":
		return t.value != "" && strings.HasSuffix(v, t.value)
	case "*=":
		return t.value != "" && strings.Contains(v, t.value)
	}
	return false
}

func (s *pageStyles) classes(n *html.Node) map[string]bool {
	names, known := s.names[n]
	if !known {
		if list := strings.Fields(attr(n, "class")); len(list) > 0 {
			names = make(map[string]bool, len(list))
			for _, name := range list {
				names[name] = true
			}
		}
		s.names[n] = names
	}
	return names
}

func (s *pageStyles) match(c compound, n *html.Node) bool {
	if n.Type != html.ElementNode || c.tag != "" && c.tag != strings.ToLower(n.Data) || c.id != "" && c.id != attr(n, "id") {
		return false
	}
	for _, name := range c.classes {
		if !s.classes(n)[name] {
			return false
		}
	}
	for _, a := range c.attrs {
		s.steps += len(attr(n, a.key)) / 64 // A value can fill the page.
		if !a.match(n) {
			return false
		}
	}
	return true
}

func (s *pageStyles) matches(n *html.Node, selector []compound) bool {
	if s.spent() {
		return false
	}
	s.steps += 1 + len(n.Attr)/16
	last := selector[len(selector)-1]
	if !s.match(last, n) {
		return false
	}
	if len(selector) == 1 {
		return true
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if s.matches(p, selector[:len(selector)-1]) {
			return true
		}
		if last.child {
			return false
		}
	}
	return false
}

// showOverridden drops inline styles that a rule with !important takes back.
// Every later step can then trust the style attribute.
func (s *pageStyles) showOverridden(root *html.Node) {
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || !hasAttr(n, "style") {
			continue
		}
		for property, name := range styleProperties {
			value, important := styleValue(n, name)
			if value != "none" && value != "hidden" && value != "collapse" {
				continue
			}
			// An animation cannot change display, only visibility.
			if best, hides, _ := s.strongest(n, property); important || (hides || best[0] == 0) && (property != visibilityRule || !s.animated(n)) || s.spent() {
				continue
			}
			for i, a := range n.Attr {
				if a.Key != "style" {
					continue
				}
				kept := slices.DeleteFunc(strings.Split(a.Val, ";"), func(decl string) bool {
					key, _, _ := strings.Cut(decl, ":")
					return strings.EqualFold(strings.TrimSpace(key), name)
				})
				n.Attr[i].Val = strings.Join(kept, ";")
			}
		}
	}
}

var (
	cssEscape = regexp.MustCompile(`(?s)\\([0-9a-fA-F]{1,6}) ?|\\(.)`)
	addedPart = regexp.MustCompile(`(?i)::?(before|after)$`)
)

// contentValue reads a content value. An address inside url() is no text. After
// a slash comes the text for people who listen.
func contentValue(v string) (c drawnContent) {
	for v != "" {
		if q := v[0]; q == '"' || q == '\'' {
			end := 1
			for end < len(v) && v[end] != q {
				if v[end] == '\\' {
					end++
				}
				end++
			}
			c.text += cssEscape.ReplaceAllStringFunc(v[1:min(end, len(v))], func(e string) string {
				if code, err := strconv.ParseInt(strings.TrimSpace(e[1:]), 16, 32); err == nil {
					return string(rune(code))
				}
				return e[1:]
			})
			v = v[min(end+1, len(v)):]
			continue
		}
		if rest, ok := strings.CutPrefix(v, "attr("); ok {
			name, _ := cssName(strings.TrimSpace(rest))
			c.attributes = append(c.attributes, name)
			v = rest
			continue
		}
		if name, rest := cssName(v); name != "" {
			if v = rest; strings.HasPrefix(v, "(") {
				v = v[min(cssEnd(v[1:], ")")+2, len(v)):]
			}
			continue
		}
		if v[0] == '/' {
			c = drawnContent{}
		}
		v = v[1:]
	}
	if !hasWords(c.text) {
		c.text = ""
	}
	return c
}

func hasWords(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// words gives the text that the content shows on one element.
func (c drawnContent) words(n *html.Node) string {
	if c.text != "" {
		return c.text
	}
	for _, name := range c.attributes {
		if v := attr(n, name); hasWords(v) {
			return v
		}
		for _, bound := range []string{":", "v-bind:", "x-bind:"} {
			if v := attr(n, bound+name); v != "" {
				return v // A script writes it.
			}
		}
	}
	return ""
}

// drawnText holds the words that ::before and ::after add to an element. No HTML
// can set an attribute with this name.
const drawnText = "\x00drawn"

func (s *pageStyles) markDrawn(root *html.Node) {
	found := map[*html.Node]string{}
	for _, property := range []int{beforeRule, afterRule} {
		if len(s.rules[property]) == 0 {
			continue
		}
		for n := range root.Descendants() {
			if n.Type != html.ElementNode {
				continue
			}
			var best *styleRule
			for r := range s.candidates(n, property) {
				s.steps++
				if (best == nil || slices.Compare(r.weight[:], best.weight[:]) >= 0) && s.matches(n, r.selector) {
					best = &r
				}
			}
			if best != nil {
				if words := best.drawn.words(n); words != "" {
					found[n] += words + " "
				}
			}
		}
	}
	if s.spent() {
		return
	}
	for n, words := range found {
		n.Attr = append(n.Attr, html.Attribute{Key: drawnText, Val: words})
	}
}

// concealed marks an element that the page's own rules hide. No HTML can set an
// attribute with this name.
const concealed = "\x00concealed"

func isConcealed(n *html.Node) bool { return hasAttr(n, concealed) }

// markConcealed lets every later step see what the style rules hide.
func markConcealed(root *html.Node) {
	s := readStyles(root)
	defer s.markDrawn(root)
	if len(s.rules[displayRule]) == 0 && len(s.rules[visibilityRule]) == 0 && len(s.rules[animationRule]) == 0 {
		return
	}
	s.showOverridden(root)
	s.findShown(root)
	var found []*html.Node
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && s.hides(n) {
			found = append(found, n)
		}
	}
	if s.spent() {
		return // An answer for a part of the page would mislead.
	}
	for _, n := range found {
		n.Attr = append(n.Attr, html.Attribute{Key: concealed})
	}
}

// findShown looks for a main area that stays visible. Without one, the rules
// may hide everything until a script is ready, and then they do not count.
func (s *pageStyles) findShown(root *html.Node) {
	for n := range root.Descendants() {
		if !isMain(n) {
			continue
		}
		around, hidden := map[*html.Node]bool{}, false
		for p := n; p != nil && !hidden; p = p.Parent {
			around[p] = true
			if p.Type == html.ElementNode && p.Data != "html" && p.Data != "body" {
				gone, _ := s.winner(p, displayRule)
				unseen, _ := s.winner(p, visibilityRule)
				hidden = gone || unseen || hiddenUpTo(p, p.Parent, true)
			}
		}
		if !hidden {
			s.shown = around
			return
		}
	}
}

// winner finds what the rules and the style attribute decide together.
func (s *pageStyles) winner(n *html.Node, property int) (hides, set bool) {
	if len(s.rules[property]) == 0 {
		return false, false
	}
	best, hides, set := s.strongest(n, property)
	name := styleProperties[property]
	// A style attribute that hides was handled before this step.
	for decl := range strings.SplitSeq(strings.ReplaceAll(strings.ToLower(attr(n, "style")), "! important", "!important"), ";") {
		if k, _, ok := strings.Cut(decl, ":"); ok && (strings.TrimSpace(k) == name || strings.TrimSpace(k) == "all") && (best[0] == 0 || strings.Contains(decl, "!important")) {
			return false, true
		}
	}
	// An animation cannot run while display is none.
	return hides && (property != visibilityRule || !s.animated(n)), set
}

// animated reports an animation from either place. It may show the element.
func (s *pageStyles) animated(n *html.Node) bool {
	if inlineAnimation(n) {
		return true
	}
	if len(s.rules[animationRule]) == 0 {
		return false
	}
	_, _, moves := s.strongest(n, animationRule)
	return moves
}

// strongest finds the rule that wins for one property of one element.
func (s *pageStyles) strongest(n *html.Node, property int) (best [4]int, hides, set bool) {
	for r := range s.candidates(n, property) {
		s.steps++
		if set && slices.Compare(r.weight[:], best[:]) < 0 {
			continue
		}
		if s.matches(n, r.selector) {
			best, hides, set = r.weight, r.hides, true
		}
	}
	if s.spent() {
		return best, false, false
	}
	return best, hides, set
}

// candidates gives the rules for one property whose last part can fit.
func (s *pageStyles) candidates(n *html.Node, property int) iter.Seq[styleRule] {
	return func(yield func(styleRule) bool) {
		keys := []string{"*", strings.ToLower(n.Data)}
		if id := attr(n, "id"); id != "" {
			keys = append(keys, "#"+id)
		}
		for _, name := range slices.Sorted(maps.Keys(s.classes(n))) {
			keys = append(keys, "."+name)
		}
		for _, key := range keys {
			for _, r := range s.rules[property][key] {
				if s.spent() || !yield(r) {
					return
				}
			}
		}
	}
}

// hides reports whether the page's own style rules hide an element when the
// page opens. A script may still show it later.
func (s *pageStyles) hides(n *html.Node) bool {
	if s.spent() || len(s.rules[displayRule]) == 0 && len(s.rules[visibilityRule]) == 0 {
		return false
	}
	invisible, decided := false, false
	for p := n; p != nil; p = p.Parent {
		if p.Type != html.ElementNode {
			continue
		}
		if s.gone(p) {
			return !s.spent()
		}
		// Visibility passes down until an element sets its own.
		if !decided {
			seen, known := s.unseen[p]
			if !known {
				hides, set := s.winner(p, visibilityRule)
				seen = [2]bool{hides && !s.holdsContent(p), set}
				s.unseen[p] = seen
			}
			invisible, decided = seen[0], seen[1]
		}
	}
	return invisible && !s.spent()
}

// spent ends the search. Elements without an answer count as visible.
func (s *pageStyles) spent() bool {
	return s.steps > maxStyleSteps || s.order > maxStyleRules || s.text > maxStyleText
}

func (s *pageStyles) gone(n *html.Node) bool {
	v, known := s.hidden[n]
	if !known {
		v, _ = s.winner(n, displayRule)
		v = v && !s.holdsContent(n)
		s.hidden[n] = v
	}
	return v
}

// holdsContent protects pages that hide everything until a script is ready.
func (s *pageStyles) holdsContent(n *html.Node) bool {
	if n.Data == "html" || n.Data == "body" || s.shown[n] {
		return true
	}
	if s.shown != nil {
		return false // The visible main area is somewhere else.
	}
	if isMain(n) {
		return true
	}
	for c := range n.Descendants() {
		s.steps++
		if s.spent() || c.Type == html.ElementNode && isMain(c) {
			return true
		}
	}
	return false
}
