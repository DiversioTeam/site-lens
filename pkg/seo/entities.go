package seo

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// EntityProfile is an optional owner requirement for a URL path family.
type EntityProfile struct {
	Prefix   string   `json:"prefix"`
	Type     string   `json:"type"`
	Required []string `json:"required,omitempty"`
}

// EntityMarkup records the presence of alternate markup formats. A nil
// observation in a historical snapshot is distinct from two false flags.
type EntityMarkup struct {
	SchemaOrg bool `json:"schema_org,omitempty"`
	Microdata bool `json:"microdata"`
	RDFa      bool `json:"rdfa"`
}

type EntityAudit struct {
	Version  string         `json:"version"`
	Coverage EntityCoverage `json:"coverage"`
	Pages    []EntityPage   `json:"pages"`
}

type EntityCoverage struct {
	Pages            int `json:"pages"`
	Typed            int `json:"typed_jsonld"`
	Invalid          int `json:"malformed_jsonld"`
	MarkupObserved   int `json:"alternate_markup_observed"`
	Microdata        int `json:"microdata"`
	RDFa             int `json:"rdfa"`
	Visible          int `json:"passages_observed"`
	Truncated        int `json:"truncated"`
	Review           int `json:"pages_for_review"`
	UnverifiedOnly   int `json:"pages_with_only_unverified_fields"`
	VisibleConflicts int `json:"pages_with_visible_conflicts"`
}

type EntityPage struct {
	URL              string          `json:"url"`
	Locale           string          `json:"locale,omitempty"`
	Markup           *EntityMarkup   `json:"markup,omitempty"`
	PassagesObserved bool            `json:"passages_observed"`
	Truncated        bool            `json:"truncated,omitempty"`
	Blocks           []EntityBlock   `json:"blocks,omitempty"`
	Nodes            []EntityNode    `json:"nodes,omitempty"`
	Findings         []EntityFinding `json:"findings,omitempty"`
	Checks           []EntityCheck   `json:"checks,omitempty"`
}

type EntityCheck struct {
	Layer   string   `json:"layer"`
	Profile string   `json:"profile"`
	Source  string   `json:"source"`
	State   string   `json:"state"`
	Missing []string `json:"missing,omitempty"`
}

type EntityBlock struct {
	Number int    `json:"number"`
	SHA256 string `json:"sha256"`
	Status string `json:"status"`
}

type EntityNode struct {
	ID         string            `json:"id,omitempty"`
	Source     string            `json:"source"`
	Types      []string          `json:"types"`
	Locale     string            `json:"locale,omitempty"`
	Profiles   []string          `json:"profiles,omitempty"`
	Vocabulary string            `json:"vocabulary"`
	References []EntityReference `json:"references,omitempty"`
	Fields     []EntityField     `json:"fields,omitempty"`
}

type EntityReference struct {
	Property string `json:"property"`
	Source   string `json:"source"`
	ID       string `json:"id,omitempty"`
	Target   string `json:"target,omitempty"`
}

type EntityField struct {
	Name    string         `json:"name"`
	Value   string         `json:"value"`
	Source  string         `json:"source"`
	State   string         `json:"state,omitempty"`
	Visible *EntityWitness `json:"visible,omitempty"`
}

type EntityWitness struct {
	Passage int    `json:"passage"`
	Hash    string `json:"sha256"`
	Text    string `json:"text"`
}

type EntityFinding struct {
	Code    string         `json:"code"`
	Layer   string         `json:"layer"`
	State   string         `json:"state"`
	Source  string         `json:"source"`
	Field   string         `json:"field,omitempty"`
	Value   string         `json:"value,omitempty"`
	Visible *EntityWitness `json:"visible,omitempty"`
	Reason  string         `json:"reason"`
}

var entityProperty = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,63}(\.[a-zA-Z][a-zA-Z0-9]{0,63}){0,2}$`)

func ValidateEntityProfiles(profiles []EntityProfile) error {
	if len(profiles) > 64 {
		return fmt.Errorf("entity_profiles allows at most 64 entries")
	}
	seen := map[string]bool{}
	for i, p := range profiles {
		switch p.Type {
		case "organization", "article", "breadcrumbs", "offer", "course":
		default:
			return fmt.Errorf("entity_profiles[%d] has an unknown type", i)
		}
		u, err := url.ParseRequestURI(p.Prefix)
		if err != nil || !strings.HasPrefix(p.Prefix, "/") || strings.HasPrefix(p.Prefix, "//") || len(p.Prefix) > 1024 ||
			strings.ContainsAny(p.Prefix, "?# \\") || u.Path != p.Prefix || strings.Contains("/"+u.Path+"/", "/../") || strings.Contains("/"+u.Path+"/", "/./") {
			return fmt.Errorf("entity_profiles[%d] requires an absolute path prefix", i)
		}
		key := p.Type + " " + p.Prefix
		if seen[key] || len(p.Required) > 16 {
			return fmt.Errorf("duplicate profile or too many properties in entity_profiles[%d]", i)
		}
		seen[key] = true
		fields := map[string]bool{}
		for _, name := range p.Required {
			if !entityProperty.MatchString(name) || fields[name] {
				return fmt.Errorf("invalid or duplicate field in entity_profiles[%d]", i)
			}
			fields[name] = true
		}
	}
	return nil
}

// Add computes independent page-level coverage. A mixed page contributes
// both a typed observation and a malformed observation.
func (c *EntityCoverage) Add(p EntityPage) {
	c.Pages++
	var typed, malformed bool
	for _, b := range p.Blocks {
		typed = typed || b.Status == "typed"
		malformed = malformed || b.Status == "malformed"
	}
	if typed {
		c.Typed++
	}
	if malformed {
		c.Invalid++
	}
	if p.Markup != nil {
		c.MarkupObserved++
		if p.Markup.Microdata {
			c.Microdata++
		}
		if p.Markup.RDFa {
			c.RDFa++
		}
	}
	if p.PassagesObserved {
		c.Visible++
	}
	if p.Truncated {
		c.Truncated++
	}
	if len(p.Findings) > 0 {
		c.Review++
		onlyUnverified := true
		for _, f := range p.Findings {
			if f.Code != "unverified_field" {
				onlyUnverified = false
			}
			if f.Code == "visible_conflict" && f.Visible != nil {
				c.VisibleConflicts++
				break
			}
		}
		if onlyUnverified {
			c.UnverifiedOnly++
		}
	}
}
