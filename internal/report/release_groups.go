package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
)

func ReleaseAction(code string) string {
	switch code {
	case "migration_redirect":
		return "Send the old URL directly to the declared destination with HTTP 301 or 308, then verify a 200 response."
	case "http_failure":
		return "Restore the expected page and retest its HTTP response."
	case "unexpected_redirect":
		return "Check the redirect map and the terminal destination."
	case "public_noindex":
		return "Inspect the final X-Robots-Tag and page robots directives for an unintended exclusion."
	case "missing_exclusion":
		return "Restore the intended generic noindex on the final response."
	case "snippet_restricted":
		return "Review nosnippet and max-snippet directives on the affected template."
	case "canonical_changed":
		return "Compare HTML and HTTP canonical declarations with the preferred destination."
	case "provider_policy_mismatch":
		return "Review the recorded provider, purpose and owner intent before changing access."
	}
	if def, ok := extract.IssueRuleDefinition(code); ok && len(def.HowToFix) > 0 {
		return def.HowToFix[0]
	}
	return "Inspect the recorded evidence and repeat the check."
}

// A route with several broken targets counts once per control. Keep every
// finding on the route but only a small sample in the human summary.
func (r *ReleaseResult) groupFindings() {
	type key struct{ family, owner, code string }
	grouped := map[key]*ReleaseGroup{}
	eligible := map[key]int{}
	for _, route := range r.Routes {
		for _, code := range route.Eligible {
			eligible[key{route.Family, route.Owner, code}]++
		}
		seen := map[string]bool{}
		for _, f := range route.Findings {
			if f.Waiver != nil || seen[f.Code] {
				continue
			}
			seen[f.Code] = true
			k := key{route.Family, route.Owner, f.Code}
			g := grouped[k]
			if g == nil {
				g = &ReleaseGroup{Code: f.Code, Owner: k.owner, Family: k.family, Action: ReleaseAction(k.code)}
				grouped[k] = g
			}
			g.Affected++
			if len(g.Examples) < 5 {
				g.Examples = append(g.Examples, route.Path)
			}
		}
	}
	for k, g := range grouped {
		g.Eligible = max(g.Affected, eligible[k])
		r.Groups = append(r.Groups, *g)
	}
	slices.SortFunc(r.Groups, func(a, b ReleaseGroup) int {
		return cmp.Or(cmp.Compare(b.Affected, a.Affected), strings.Compare(a.Family, b.Family), strings.Compare(a.Owner, b.Owner), strings.Compare(a.Code, b.Code))
	})
}

func ReleaseMarkdown(r ReleaseResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Release check · %s\n\nRuns %d → %d · %s · %s UTC\n\n", r.Verdict, r.Base.RunID, r.Target.RunID, r.Environment, r.AsOf)
	fmt.Fprintf(&b, "Verified %d of %d route pairs · %d%% required · %s unknown · %s failing · %s waived\n\n", r.Observed, r.Total, r.RequiredPercent, count(r.UnknownCritical, "critical route"), count(r.Failing, "route"), count(r.Waived, "finding"))
	for _, reason := range r.IncompleteReasons {
		fmt.Fprintf(&b, "- %s\n", indexCell(reason))
	}
	for _, w := range r.Expired {
		fmt.Fprintf(&b, "- Expired waiver %s on %s (%s)\n", indexCell(w.Code), indexCell(w.Path), w.Expires)
	}
	for _, g := range r.Groups {
		fmt.Fprintf(&b, "\n## %s · %s · %s\n\n%d of %d eligible routes. %s\n\n", indexCell(g.Family), indexCell(g.Code), indexCell(g.Owner), g.Affected, g.Eligible, g.Action)
		for _, s := range g.Examples {
			fmt.Fprintf(&b, "- %s\n", indexCell(s))
		}
	}
	for _, d := range r.Routes {
		if len(d.Unknown) > 0 {
			fmt.Fprintf(&b, "\nUnverified %s · %s · %s\n", indexCell(d.Path), indexCell(d.Owner), indexCell(strings.Join(d.Unknown, ", ")))
		}
		for _, f := range d.Findings {
			if w := f.Waiver; w != nil {
				fmt.Fprintf(&b, "\nWaived %s · %s · %s until %s · %s\n", indexCell(d.Path), indexCell(w.Code), indexCell(w.Owner), w.Expires, indexCell(w.Reason))
			}
		}
	}
	b.WriteString("\nUse the JSON result for all route evidence and bounded retest arguments.\n")
	return b.String()
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}
