package extract

import (
	"encoding/json"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// HasTypedJSONLD distinguishes a typed node from a merely parseable script.
// Only inspect explicit types at the document or graph level. Never fetch
// remote contexts or infer provider eligibility from the presence of a type.
func HasTypedJSONLD(blocks []seo.JSONLDRecord) bool {
	typed, _ := JSONLDStats(blocks, false)
	return typed
}

// JSONLDStats retains the syntax-only check for reports evaluated before v19.
// The saved Valid field always describes JSON syntax.
func JSONLDStats(blocks []seo.JSONLDRecord, legacy bool) (typed bool, invalid int) {
	for _, b := range blocks {
		if !b.Valid {
			invalid++
			continue
		}
		var root any
		if json.Unmarshal([]byte(b.Raw), &root) != nil {
			continue
		}
		if !legacy {
			switch root.(type) {
			case map[string]any, []any:
			default:
				invalid++
				continue
			}
		}
		if typedNodeWithContext(root, entityContext{}, legacy) {
			typed = true
		}
	}
	return
}

func typedNode(value any) bool { return typedNodeWithContext(value, entityContext{}, false) }
func typedNodeWithContext(value any, ctx entityContext, legacy bool) bool {
	switch v := value.(type) {
	case []any:
		for _, n := range v {
			if typedNodeWithContext(n, ctx, legacy) {
				return true
			}
		}
	case map[string]any:
		if raw, ok := v["@context"]; ok && !legacy {
			ctx = ctx.with(raw, 0)
		}
		recognized := func(raw any) bool {
			name, _ := raw.(string)
			name = strings.TrimSpace(name)
			if name == "" {
				return false
			}
			if legacy {
				return true
			}
			if prefix, term, ok := strings.Cut(name, ":"); ok {
				return term != "" && (schemaIRI(ctx.prefix[prefix]) || strings.HasPrefix(name, "https://schema.org/") || strings.HasPrefix(name, "http://schema.org/"))
			}
			return ctx.vocab == "schema.org"
		}
		if recognized(v["@type"]) {
			return true
		}
		if types, ok := v["@type"].([]any); ok {
			for _, t := range types {
				if recognized(t) {
					return true
				}
			}
		}
		return typedNodeWithContext(v["@graph"], ctx, legacy)
	}
	return false
}
