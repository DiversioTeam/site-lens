package adapter

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func (c *profileReview) evaluate(path string, t *seo.ProfileTemplate, check string) profileResult {
	if check == "permanent_redirect" {
		return c.redirect(path, t.Evidence.Destination)
	}
	key := c.origin + path
	p, ok := c.pages[key]
	complete := ok && p.StatusCode >= 200 && p.StatusCode < 300 && p.StatusCode != 206 && !incompleteProfileEvidence(c.dispositions[key])
	if check == "canonical" && (complete || c.a.CanonicalOrigin != "") {
		return c.canonical(path, p.CanonicalURL, complete)
	}
	if !complete {
		return missingEvidence(check, "no complete HTML document")
	}
	switch check {
	case "title", "description":
		text := p.Title
		if check == "description" {
			text = p.MetaDescription
		}
		return compareEvidence("nonempty "+check, fmt.Sprintf("%d trimmed bytes", len(strings.TrimSpace(text))), strings.TrimSpace(text) != "")
	case "single_h1":
		return compareEvidence("one nonempty H1", fmt.Sprintf("%d headings", p.H1Count), p.H1Count == 1 && strings.TrimSpace(p.H1) != "")
	case "locale":
		lang, err := language.Parse(p.Lang)
		return compareEvidence(strings.Join(t.Locales, " or "), cmp.Or(p.Lang, "missing HTML language"), err == nil && !strings.Contains(p.Lang, "_") && slices.Contains(t.Locales, lang.String()))
	case "alternates":
		const expected = "self and reciprocal hreflang"
		row := c.locales[key]
		if row == nil {
			return missingEvidence(expected, "locale evidence unavailable")
		}
		if row.Disposition == "conflict" {
			return compareEvidence(expected, strings.Join(row.Reasons, ", "), false)
		}
		if row.Disposition == "unknown" {
			return missingEvidence(expected, strings.Join(row.Reasons, ", "))
		}
		self, other := false, false
		for _, a := range row.Alternates {
			if !a.Valid || a.Google == "unsupported" || a.Reciprocal == "missing" {
				return compareEvidence(expected, "invalid or missing return link", false)
			}
			if a.Reciprocal == "unknown" {
				return missingEvidence(expected, "alternate target not verified")
			}
			self = self || a.Reciprocal == "self"
			other = other || a.Reciprocal == "present"
		}
		return compareEvidence(expected, fmt.Sprintf("self=%t reciprocal=%t", self, other), self && other)
	case "snippet":
		state := c.index[key].Preview
		if state == "" || state == "unknown" {
			return missingEvidence(t.Evidence.Snippet, "preview controls unavailable")
		}
		return compareEvidence(t.Evidence.Snippet, state, state == t.Evidence.Snippet)
	case "entity_types", "visible_fields":
		return profileEntities(c.entities[key], t.Evidence, check)
	case "link_targets":
		var missing []string
		for _, target := range t.Evidence.LinkTargets {
			if !c.links[key][c.origin+target] {
				missing = append(missing, target)
			}
		}
		expected := strings.Join(t.Evidence.LinkTargets, ", ")
		if len(missing) > 0 {
			return compareEvidence(expected, "missing "+strings.Join(missing, ", "), false)
		}
		return compareEvidence(expected, "direct links recorded", true)
	case "rendered_content":
		const expected = "browser content without recorded loss or metadata changes"
		row := c.renders[key]
		if row == nil {
			return missingEvidence(expected, "no browser observation")
		}
		if row.Status != "observed" || row.After == nil {
			return missingEvidence(expected, row.Reason)
		}
		return compareEvidence(expected, row.Reason, row.Reason != "possible_loss" && row.Reason != "empty_shell" && row.Reason != "metadata_changed" && row.After.TextBytes > 0)
	case "initial_axe":
		const expected = "initial automated scan without violations"
		scans := c.scans[key]
		if len(scans) == 0 {
			return missingEvidence(expected, "no initial scan recorded")
		}
		// A rule may flag the same DOM node in multiple scans. These
		// counters describe observations across scans, not unique nodes.
		violations, review, empty := 0, 0, 0
		for _, s := range scans {
			violations += s.Violations
			review += s.NeedsReview
			if s.PassedRules == 0 {
				empty++
			}
		}
		if len(scans) == 1 && violations > 0 {
			return compareEvidence(expected, fmt.Sprintf("%d violating nodes", violations), false)
		}
		observed := fmt.Sprintf("Initial scans %d", len(scans))
		if violations > 0 {
			observed += fmt.Sprintf(" · violating node observations %d", violations)
		}
		if review > 0 {
			label := "nodes"
			if len(scans) > 1 {
				label = "node observations"
			}
			observed += fmt.Sprintf(" · %s needing human review %d", label, review)
		}
		if empty > 0 {
			observed += fmt.Sprintf(" · scans with no passed rules %d", empty)
		}
		if violations > 0 {
			return compareEvidence(expected, observed, false)
		}
		if review > 0 || empty > 0 {
			return missingEvidence(expected, observed)
		}
		return compareEvidence(expected, observed, true)
	case "mobile_vitals":
		const expected = "mobile URL field p75 within targets"
		rows := c.vitals[key]
		if len(rows) != 1 {
			return missingEvidence(expected, "need one unambiguous URL-level mobile sample")
		}
		switch row := rows[0]; row.Result {
		case "above_target":
			return compareEvidence(expected, row.End+" · "+strings.Join(row.Exceeded, ", "), false)
		case "good":
			return compareEvidence(expected, row.End+" · good", true)
		default:
			return missingEvidence(expected, "incomplete field sample")
		}
	}
	return missingEvidence(check, "unsupported check")
}

// Compare declarations against the optional public origin. All lookups,
// including public eligibility for an approved variant, use crawl evidence.
func (c *profileReview) canonical(path, declared string, complete bool) profileResult {
	variant, approved := c.variants[path]
	preferred := cmp.Or(variant.Canonical, path)
	origin := cmp.Or(c.a.CanonicalOrigin, c.origin)
	expected := preferred
	note := ""
	if c.a.CanonicalOrigin != "" {
		expected = origin + preferred
		note = "Declaration only. No remote verification."
	}
	finish := func(r profileResult) profileResult {
		if note != "" {
			r.reason = strings.TrimSpace(note + " " + r.reason)
		}
		return r
	}
	if !complete {
		return finish(missingEvidence(expected, "no complete HTML document"))
	}
	index := c.index[c.origin+path]
	for _, d := range index.Canonicals {
		if d.Error != "" {
			return finish(compareEvidence(expected, "invalid declaration", false))
		}
	}
	if declared == "" && index.Index != "restricted" && index.Index != "unrestricted" {
		return finish(missingEvidence(expected, "canonical coverage unavailable"))
	}
	target, err := normalize.Normalize(declared)
	observed := target
	if c.a.CanonicalOrigin == "" && strings.HasPrefix(target, c.origin+"/") {
		observed = strings.TrimPrefix(target, c.origin)
	}
	result := compareEvidence(expected, cmp.Or(observed, "missing or conflicting declarations"), err == nil && target == origin+preferred)
	if approved {
		result.reason = variant.Reason
		if result.state == "pass" {
			local := c.intent(preferred, "public")
			result.state = local.state
			if c.a.CanonicalOrigin != "" {
				result.reason += " · Local target " + preferred + " · " + local.observed
			} else {
				result.observed += " · target " + local.observed
			}
		}
	}
	return finish(result)
}

func profileEntities(page *seo.EntityPage, e *seo.ProfileEvidence, check string) profileResult {
	required := e.EntityTypes
	if check == "visible_fields" {
		required = e.VisibleFields
	}
	expected := strings.Join(required, ", ")
	if page == nil {
		return missingEvidence(expected, "structured data unavailable")
	}
	partial := page.Truncated || page.Markup == nil || page.Markup.Microdata || page.Markup.RDFa
	var witnesses []string
	for _, typ := range e.EntityTypes {
		var fields []string
		if check == "visible_fields" {
			for _, f := range required {
				if strings.HasPrefix(f, typ+".") {
					fields = append(fields, strings.TrimPrefix(f, typ+"."))
				}
			}
			if len(fields) == 0 {
				continue
			}
		}
		found, ambiguous := false, false
		for _, n := range page.Nodes {
			if n.Vocabulary == "unsupported" {
				partial = true
				continue
			}
			if !slices.Contains(n.Types, typ) {
				continue
			}
			var sources []string
			for _, name := range fields {
				for _, field := range n.Fields {
					if field.Name != name {
						continue
					}
					if field.State == "matched" && field.Visible != nil {
						sources = append(sources, fmt.Sprintf("%s → passage %d", field.Source, field.Visible.Passage))
						break
					}
					if field.State == "unverified" || field.State == "unknown" {
						ambiguous = true
					}
				}
			}
			if len(sources) == len(fields) {
				found = true
				if len(sources) == 0 {
					sources = append(sources, n.Source+" "+typ)
				}
				witnesses = append(witnesses, sources...)
				break
			}
		}
		if found {
			continue
		}
		if partial || ambiguous || check == "visible_fields" && !page.PassagesObserved {
			return missingEvidence(expected, typ+" evidence inconclusive")
		}
		return compareEvidence(expected, typ+" missing or incomplete", false)
	}
	return compareEvidence(expected, strings.Join(witnesses, ", "), true)
}
