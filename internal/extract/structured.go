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
	for _, block := range blocks {
		if !block.Valid {
			continue
		}
		var root any
		if json.Unmarshal([]byte(block.Raw), &root) == nil && typedNode(root) {
			return true
		}
	}
	return false
}

func typedNode(value any) bool {
	switch v := value.(type) {
	case []any:
		for _, node := range v {
			if typedNode(node) {
				return true
			}
		}
	case map[string]any:
		switch types := v["@type"].(type) {
		case string:
			if strings.TrimSpace(types) != "" {
				return true
			}
		case []any:
			for _, entry := range types {
				if name, ok := entry.(string); ok && strings.TrimSpace(name) != "" {
					return true
				}
			}
		}
		return typedNode(v["@graph"])
	}
	return false
}
