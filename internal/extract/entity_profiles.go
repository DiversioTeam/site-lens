package extract

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func (n *graphNode) first(key string) string {
	if n != nil {
		for _, v := range n.fields[key] {
			if v.value != "" {
				return v.value
			}
		}
	}
	return ""
}

// Only traverse the finite property path requested, even on cyclic graphs.
func (n *graphNode) has(path string) bool {
	if n == nil || n.data.Vocabulary == "unsupported" {
		return false
	}
	if n.present == nil {
		n.present = make(map[string]bool)
	}
	if present, ok := n.present[path]; ok {
		return present
	}
	found := n.hasPath(path)
	n.present[path] = found
	return found
}

func (n *graphNode) hasPath(path string) bool {
	key, tail, nested := strings.Cut(path, ".")
	for _, v := range n.fields[key] {
		if nested {
			if v.target.has(tail) {
				return true
			}
		} else if v.value != "" || v.id != "" || v.target != nil {
			return true
		}
	}
	return false
}

func (n *graphNode) missing(fields ...string) []string {
	var out []string
	for _, key := range fields {
		if !n.has(key) {
			out = append(out, key)
		}
	}
	return out
}

func (g *entityGraph) check(layer, profile, source, state string, missing []string) {
	if len(g.page.Checks) >= 192 {
		g.page.Truncated = true
		return
	}
	if len(missing) > 0 {
		code, reason := "recommended_fields", "Recommended properties are absent. Review applicability."
		switch state {
		case "unknown":
			code, reason = "incomplete_evidence", "Incomplete evidence prevents a profile determination."
		case "incomplete":
			code, reason = "missing_fields", "Expected fields are missing for this profile."
		}
		g.finding(seo.EntityFinding{Layer: layer, Source: source, Code: code, State: state, Field: strings.Join(missing, ", "), Reason: profile + " · " + reason})
	}
	g.page.Checks = append(g.page.Checks, seo.EntityCheck{Layer: layer, Profile: profile, Source: source, State: state, Missing: missing})
}

func breadcrumbGaps(n *graphNode) []string {
	items := n.fields["itemListElement"]
	if len(items) < 2 {
		return []string{"itemListElement (at least two)"}
	}
	var gaps []string
	positions := map[int]bool{}
	for i, v := range items {
		item := v.target
		name := fmt.Sprintf("itemListElement[%d]", i)
		if item == nil || !slices.Contains(item.data.Types, "ListItem") {
			gaps = append(gaps, name+".@type")
			continue
		}
		if !item.has("name") && !item.has("item.name") {
			gaps = append(gaps, name+".name")
		}
		pos, err := strconv.Atoi(item.first("position"))
		if err != nil || pos < 1 || positions[pos] {
			gaps = append(gaps, name+".position")
		}
		positions[pos] = true
		if i < len(items)-1 && !item.has("item") {
			gaps = append(gaps, name+".item")
		}
	}
	return gaps
}

// Provider checks concern a subset of the published field requirements.
// They never predict display, indexing or completion of a multi-page list.
func (g *entityGraph) profiles(n *graphNode) {
	if n.data.Vocabulary == "unsupported" {
		return
	}
	for _, typ := range n.data.Types {
		var profile string
		var required, recommended []string
		switch typ {
		case "Organization", "LocalBusiness", "Corporation", "EducationalOrganization", "NGO":
			profile = "organization"
			recommended = n.missing("name", "url")
		case "Article", "NewsArticle", "BlogPosting":
			profile = "article"
			recommended = n.missing("headline", "datePublished", "author.name")
		case "BreadcrumbList":
			profile = "breadcrumbs"
			required = breadcrumbGaps(n)
		case "Course":
			profile = "course"
			required = n.missing("name", "description")
			recommended = n.missing("provider.name")
		case "Offer":
			profile = "offer"
			if !n.has("price") && !n.has("priceSpecification.price") {
				required = []string{"price or priceSpecification.price"}
			}
			if !n.has("priceCurrency") && !n.has("priceSpecification.priceCurrency") {
				recommended = []string{"priceCurrency"}
			}
		case "AggregateOffer":
			profile = "offer"
			required = n.missing("lowPrice", "priceCurrency")
		case "Product":
			profile = "product"
			required = n.missing("name")
			if !n.has("offers") && !n.has("review") && !n.has("aggregateRating") {
				required = append(required, "offers, review or aggregateRating")
			}
		default:
			continue
		}
		if slices.Contains(n.data.Profiles, profile) {
			continue
		}
		n.data.Profiles = append(n.data.Profiles, profile)
		state, missing := "fields_observed", required
		switch {
		case len(required) > 0:
			state = "incomplete"
		case len(recommended) > 0:
			state, missing = "advisory", recommended
		}
		g.check("provider", profile, n.data.Source, state, missing)
	}
}

func (g *entityGraph) ownerChecks(profiles []seo.EntityProfile) {
	u, err := url.Parse(g.page.URL)
	if err != nil {
		return
	}
	path := normalize.PathKey(*u)
	for i, p := range profiles {
		prefix := strings.TrimSuffix(normalize.PathKey(url.URL{Path: p.Prefix}), "/")
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			continue
		}
		// One node must satisfy the whole profile. A page may also contain
		// unrelated products, authors and other language variants.
		var best *graphNode
		var missing []string
		for _, n := range g.nodes {
			if !slices.Contains(n.data.Profiles, p.Type) || !sameLanguage(g.page.Locale, n.data.Locale) {
				continue
			}
			gaps := n.missing(p.Required...)
			if best == nil || len(gaps) < len(missing) {
				best, missing = n, gaps
			}
			if len(gaps) == 0 {
				break
			}
		}
		source := fmt.Sprintf("entity_profiles[%d]", i)
		if best == nil {
			missing = []string{"@type"}
		} else {
			source += " → " + best.data.Source
		}
		state := "fields_observed"
		if len(missing) > 0 {
			state = "incomplete"
			if g.page.Truncated || g.page.Markup == nil || g.page.Markup.Microdata || g.page.Markup.RDFa || slices.ContainsFunc(g.page.Findings, func(f seo.EntityFinding) bool { return f.Code == "unsupported_context" }) {
				state = "unknown"
			}
		}
		g.check("owner", p.Type, source, state, missing)
	}
}

// Regional variants are distinct. A bare language can match a regional tag.
func sameLanguage(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == "" || b == "" || a == b {
		return true
	}
	return !strings.Contains(a, "-") && strings.HasPrefix(b, a+"-") || !strings.Contains(b, "-") && strings.HasPrefix(a, b+"-")
}
