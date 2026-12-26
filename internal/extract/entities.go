package extract

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const EntityVersion = "schema-org-subset-2026-12-v1"

func observeEntityMarkup(n *html.Node, m *seo.EntityMarkup) {
	if !m.SchemaOrg {
		for _, v := range strings.Fields(attr(n, "itemtype")) {
			if schemaType(v) {
				m.SchemaOrg = true
				break
			}
		}
		for _, v := range strings.Fields(attr(n, "typeof")) {
			if schemaType(v) || schemaRDFa(n, v) {
				m.SchemaOrg = true
				break
			}
		}
	}
	m.Microdata = m.Microdata || hasAttr(n, "itemscope") || hasAttr(n, "itemprop") || hasAttr(n, "itemtype")
	m.RDFa = m.RDFa || hasAttr(n, "typeof") || hasAttr(n, "vocab") || strings.HasPrefix(strings.ToLower(attr(n, "property")), "schema:")
}

// This local vocabulary recognizes Schema.org contexts and explicit aliases.
// It never downloads a context or follows a reference over the network.
type entityContext struct {
	vocab  string
	prefix map[string]string
}

func schemaIRI(v string) bool {
	// Sites write this address in many ways. Search engines accept them.
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "https:"), "http:")
	v = strings.TrimPrefix(strings.TrimPrefix(v, "//"), "www.")
	return v == "schema.org" || v == "schema.org/" || v == "schema.org/docs/jsonldcontext.jsonld"
}

func (c entityContext) term(v string) string {
	if alias, ok := c.prefix[v]; ok && !schemaIRI(alias) {
		v = alias
	}
	if prefix, rest, ok := strings.Cut(v, ":"); ok && (schemaIRI(c.prefix[prefix]) || prefix == "schema" && c.vocab == "schema.org" && c.prefix[prefix] == "") {
		return rest
	}
	if name, ok := schemaName(v); ok {
		return name
	}
	return v
}

// schemaName cuts the address of the vocabulary from a name, in any spelling.
func schemaName(v string) (string, bool) {
	for _, base := range []string{"https://schema.org/", "http://schema.org/", "https://www.schema.org/", "http://www.schema.org/"} {
		if len(v) >= len(base) && strings.EqualFold(v[:len(base)], base) {
			return v[len(base):], true
		}
	}
	return "", false
}

// schemaTerm also reports whether the name belongs to schema.org.
func (c entityContext) schemaTerm(v string) (string, bool) {
	t := c.term(v)
	if alias, ok := c.prefix[v]; ok && !schemaIRI(alias) {
		v = alias
	}
	return t, t != "" && !strings.Contains(t, ":") && (t != v || c.vocab == "schema.org")
}

// keywords gives keys such as "type" their standard name when the context
// declares them as another word for @type.
func (c entityContext) keywords(v map[string]any) map[string]any {
	var out map[string]any
	for _, k := range slices.Sorted(maps.Keys(v)) { // Two aliases must give one answer each time.
		if name := c.prefix[k]; strings.HasPrefix(name, "@") && v[name] == nil && (out == nil || out[name] == nil) {
			if out == nil {
				out = maps.Clone(v)
			}
			out[name] = v[k]
			delete(out, k)
		}
	}
	if out == nil {
		return v
	}
	return out
}

func (c entityContext) with(ctx any, depth int) entityContext {
	if depth > 8 {
		return entityContext{vocab: "unsupported"}
	}
	switch v := ctx.(type) {
	case string:
		if schemaIRI(v) {
			c.vocab = "schema.org"
		} else {
			c.vocab = "unsupported"
		}
	case []any:
		if len(v) > 16 {
			return entityContext{vocab: "unsupported"}
		}
		for _, item := range v {
			// A second vocabulary extends schema.org. It does not replace it.
			if name, ok := item.(string); ok && c.vocab == "schema.org" && !schemaIRI(name) {
				continue
			}
			c = c.with(item, depth+1)
		}
	case map[string]any:
		if len(v)+len(c.prefix) > 64 {
			return entityContext{vocab: "unsupported"}
		}
		aliases := map[string]string{}
		for k, a := range c.prefix {
			aliases[k] = a
		}
		vocabulary := ""
		for k, raw := range v {
			if spec, ok := raw.(map[string]any); ok {
				raw = spec["@id"]
			}
			alias, _ := raw.(string)
			if len(k) > 128 || len(alias) > 256 {
				return entityContext{vocab: "unsupported"}
			}
			if k == "@vocab" {
				vocabulary = alias
				continue
			}
			if strings.HasPrefix(k, "@") || alias == "" {
				continue
			}
			aliases[k] = alias
		}
		if _, ok := v["@vocab"]; ok {
			// It may use a prefix from the same context.
			if name, rest, ok := strings.Cut(vocabulary, ":"); ok && aliases[name] != "" && !strings.HasPrefix(rest, "//") {
				vocabulary = aliases[name] + rest
			}
			c = c.with(vocabulary, depth+1)
		}
		c.prefix = aliases
	default:
		c.vocab = "unsupported"
	}
	return c
}

type graphValue struct {
	value, source, locale, id string
	target                    *graphNode
}

type graphNode struct {
	data    seo.EntityNode
	fields  map[string][]graphValue
	parent  *graphNode
	present map[string]bool
}

type entityGraph struct {
	page  seo.EntityPage
	nodes []*graphNode
	ids   map[string]*graphNode
	steps int
}

func (g *entityGraph) finding(f seo.EntityFinding) {
	if len(g.page.Findings) >= 96 {
		g.page.Truncated = true
		return
	}
	g.page.Findings = append(g.page.Findings, f)
}

func (g *entityGraph) localID(value string) string {
	if value == "" || strings.HasPrefix(value, "_:") {
		return value
	}
	ref, err := url.Parse(value)
	base, baseErr := url.Parse(g.page.URL)
	if err != nil || baseErr != nil {
		return normalize.RedactURL(value)
	}
	return normalize.RedactURL(base.ResolveReference(ref).String())
}

func scalarValue(x any) string {
	switch v := x.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func graphKey(id, locale string) string { return id + "\n" + strings.ToLower(locale) }

func (g *entityGraph) walk(x any, path string, ctx entityContext, locale string, depth int, parent *graphNode, prop string) {
	g.steps++
	if g.steps > 1536 || depth > 16 || len(path) > 512 {
		g.page.Truncated = true
		return
	}
	add := func(v graphValue) {
		if parent == nil || prop == "" {
			return
		}
		if len(parent.fields[prop]) >= 32 || len(v.value) > 1024 || len(v.id) > 2048 {
			g.page.Truncated = true
			return
		}
		v.locale = locale
		v.source = path
		v.value = normalize.Redact(v.value)
		parent.fields[prop] = append(parent.fields[prop], v)
	}
	switch v := x.(type) {
	case []any:
		for i, item := range v {
			if g.steps >= 1536 {
				g.page.Truncated = true
				break
			}
			g.walk(item, path+"/"+strconv.Itoa(i), ctx, locale, depth+1, parent, prop)
		}
	case map[string]any:
		if len(v) > 192 {
			g.page.Truncated = true
			return
		}
		if raw, ok := v["@context"]; ok {
			ctx = ctx.with(raw, 0)
			if ctx.vocab == "unsupported" {
				g.finding(seo.EntityFinding{Layer: "vocabulary", State: "unknown", Code: "unsupported_context", Source: path + "/@context", Reason: "Context is outside the pinned local vocabulary."})
			}
		}
		v = ctx.keywords(v)
		if lang := scalarValue(v["@language"]); lang != "" {
			locale = lang
		}
		if lang := scalarValue(v["inLanguage"]); lang != "" {
			locale = lang
		}
		locale = truncateUTF8(locale, 64)
		if raw, ok := v["@value"]; ok {
			add(graphValue{value: scalarValue(raw)})
			return
		}
		for _, k := range []string{"@list", "@set"} {
			if raw, ok := v[k]; ok {
				g.walk(raw, path+"/"+k, ctx, locale, depth+1, parent, prop)
				return
			}
		}
		id := g.localID(scalarValue(v["@id"]))
		if len(id) > 2048 {
			g.page.Truncated = true
			return
		}
		if strings.HasPrefix(id, "_:") {
			block, _, _ := strings.Cut(path, "/")
			id = block + ":" + id
		}
		keys := make([]string, 0, len(v))
		for key := range v {
			if !strings.HasPrefix(key, "@") {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		if nested, ok := v["@graph"]; ok {
			g.walk(nested, path+"/@graph", ctx, locale, depth+1, nil, "")
		}
		if len(keys) == 0 && v["@type"] == nil {
			if id != "" {
				add(graphValue{id: id})
			}
			return
		}
		var node *graphNode
		if id != "" {
			node = g.ids[graphKey(id, locale)]
		}
		if node == nil {
			if len(g.nodes) >= 96 {
				g.page.Truncated = true
				return
			}
			node = &graphNode{fields: map[string][]graphValue{}, data: seo.EntityNode{ID: id, Source: path, Locale: locale, Vocabulary: ctx.vocab, Types: []string{}}}
			g.nodes = append(g.nodes, node)
			if id != "" {
				g.ids[graphKey(id, locale)] = node
			}
		}
		if parent != nil {
			add(graphValue{target: node, id: id})
		}
		if raw, present := v["@type"]; present {
			types, ok := raw.([]any)
			if !ok {
				types = []any{raw}
			}
			for i, t := range types {
				if i >= 16 {
					g.page.Truncated = true
					break
				}
				name, ok := t.(string)
				name = ctx.term(strings.TrimSpace(name))
				if !ok || name == "" || len(name) > 128 {
					g.finding(seo.EntityFinding{Layer: "vocabulary", State: "invalid", Code: "invalid_type", Source: path + "/@type", Reason: "Expected a nonempty type name or type list."})
				} else if !slices.Contains(node.data.Types, name) {
					node.data.Types = append(node.data.Types, normalize.Redact(name))
				}
			}
		}
		for _, key := range keys {
			if g.steps >= 1536 || len(key) > 128 {
				g.page.Truncated = true
				break
			}
			safe := strings.NewReplacer("~", "~0", "/", "~1").Replace(normalize.Redact(key))
			g.walk(v[key], path+"/"+safe, ctx, locale, depth+1, node, ctx.term(key))
		}
	default:
		if text := scalarValue(v); text != "" {
			add(graphValue{value: text})
		}
	}
}

func (g *entityGraph) link() {
	for _, n := range g.nodes {
		for _, key := range n.keys() {
			for i := range n.fields[key] {
				v := &n.fields[key][i]
				if v.id == "" && v.target == nil {
					continue
				}
				if v.target == nil {
					v.target = g.ids[graphKey(v.id, v.locale)]
				}
				r := seo.EntityReference{Property: normalize.Redact(key), Source: v.source, ID: v.id}
				if v.target != nil {
					r.Target = v.target.data.Source
					if key == "offers" || key == "priceSpecification" {
						v.target.parent = n
					}
				}
				n.data.References = append(n.data.References, r)
			}
		}
	}
}

func (n *graphNode) keys() []string {
	keys := make([]string, 0, len(n.fields))
	for k := range n.fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (g *entityGraph) parse(blocks []seo.JSONLDRecord) {
	total := 0
	for i, b := range blocks {
		total += len(b.Raw)
		if i >= 64 || total > 1<<20 {
			g.page.Truncated = true
			break
		}
		path := fmt.Sprintf("script[%d]", i+1)
		block := seo.EntityBlock{Number: i + 1, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(b.Raw))), Status: "untyped"}
		var root any
		decoder := json.NewDecoder(strings.NewReader(b.Raw))
		decoder.UseNumber()
		if !b.Valid || !json.Valid([]byte(b.Raw)) || decoder.Decode(&root) != nil {
			block.Status = "malformed"
			g.finding(seo.EntityFinding{Layer: "syntax", Code: "malformed_jsonld", State: "invalid", Source: path, Reason: "The saved script is malformed. Other blocks are evaluated independently."})
		} else {
			if typedNode(root) {
				block.Status = "typed"
			}
			g.walk(root, path, entityContext{vocab: "implicit"}, g.page.Locale, 0, nil, "")
		}
		g.page.Blocks = append(g.page.Blocks, block)
	}
	g.link()
}

func schemaType(value string) bool {
	name, ok := schemaName(value)
	return ok && name != "" && !strings.ContainsAny(name, "/?#")
}

// Resolve the nearest vocabulary or prefix without fetching a context.
func schemaRDFa(n *html.Node, value string) bool {
	prefix, suffix, qualified := strings.Cut(value, ":")
	if qualified && suffix == "" {
		return false
	}
	for ; n != nil; n = n.Parent {
		if !qualified {
			if hasAttr(n, "vocab") {
				return schemaIRI(attr(n, "vocab"))
			}
			continue
		}
		fields := strings.Fields(attr(n, "prefix"))
		for i := 0; i+1 < len(fields); i += 2 {
			if fields[i] == prefix+":" {
				return schemaIRI(fields[i+1])
			}
		}
		if hasAttr(n, "xmlns:"+prefix) {
			return schemaIRI(attr(n, "xmlns:"+prefix))
		}
	}
	return prefix == "schema" && qualified
}
