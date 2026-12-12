package ruleaudit

import (
	"fmt"
	"html"
	"strings"
)

func literal(s string) string {
	return "`" + strings.NewReplacer("`", "&#96;", "|", "&#124;").Replace(html.EscapeString(s)) + "`"
}
func notes(items []string) string { return strings.ReplaceAll(strings.Join(items, ", "), "_", " ") }
func percentage(v *float64) string {
	if v == nil {
		return "unavailable"
	}
	return fmt.Sprintf("%.2f%%", *v*100)
}
func number(v *int64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprint(*v)
}

// Markdown keeps the underlying counts beside every estimate. The complete
// timing samples and provider documentation URLs remain in the JSON form.
func Markdown(a *Result) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Quarterly rule review · %s\n\nEvidence through %s · %s · %s · %d of %d active checks measured.\n\n", a.Quarter, a.AsOf, a.EvidenceType, a.Catalog.Version, len(a.Rules), a.Catalog.Active)
	if a.EvidenceType == "synthetic" {
		b.WriteString("**Synthetic fixture.** These numbers demonstrate the calculation only.\n\n")
	}
	b.WriteString("Review findings with the owner. This command leaves rules, scores and release decisions unchanged.\n\n")
	if len(a.Warnings) > 0 {
		fmt.Fprintf(&b, "Review limits · %s\n\n", notes(a.Warnings))
	}
	for _, r := range a.Rules {
		fmt.Fprintf(&b, "## %s · %s\n\n%s · %s · evidence %s\n\n", literal(r.Code), r.Title, r.Severity, r.Category, literal(r.Evidence))
		fmt.Fprintf(&b, "Judged %d · true positives %d · false positives %d · true negatives %d · false negatives %d · unjudged %d\n\n", r.Judged, *r.TP, *r.FP, *r.TN, *r.FN, *r.Unjudged)
		fmt.Fprintf(&b, "Precision %s (%d/%d) · recall %s (%d/%d) · miss rate %s (%d/%d).\n\n", percentage(r.Precision), *r.TP, r.Flagged, percentage(r.Recall), *r.TP, r.ActualPositives, percentage(r.MissRate), *r.FN, r.ActualPositives)
		if *r.FN > 0 {
			fmt.Fprintf(&b, "Reviewed misses %s of %d · ", number(r.MissesReviewed), *r.FN)
		}
		fmt.Fprintf(&b, "Templates %s · locales %s\n\n", number(r.Templates), number(r.Locales))
		if r.Fixes == nil {
			b.WriteString("Fix timing unavailable.\n\n")
		} else {
			fmt.Fprintf(&b, "Timed fixes %d of %d eligible", len(r.Fixes.Minutes), *r.Fixes.Eligible)
			if r.MedianMinutes != nil {
				fmt.Fprintf(&b, " · median %.1f min · p90 %d min", *r.MedianMinutes, *r.P90Minutes)
			}
			b.WriteString(".\n\n")
		}
		fmt.Fprintf(&b, "Adoption %s", percentage(r.AdoptionRate))
		if r.Adoption != nil {
			fmt.Fprintf(&b, " (%d/%d)", *r.Adoption.Applied, *r.Adoption.Eligible)
		}
		fmt.Fprintf(&b, ".\n\nFollow-up · %s\n\n", notes(r.Advice))
	}
	if len(a.Unmeasured) > 0 {
		fmt.Fprintf(&b, "## Unmeasured active checks (%d)\n\n%s\n\n", len(a.Unmeasured), strings.Join(a.Unmeasured, ", "))
	}
	fmt.Fprintf(&b, "## Provider notes · %s\n\n", a.ProviderRegistry)
	if len(a.ProviderChecks) == 0 {
		b.WriteString("No provider observations supplied.\n\n")
	}
	for _, c := range a.ProviderChecks {
		fmt.Fprintf(&b, "- %s · %s · %s · %s · %s · %s\n", c.CheckedOn, literal(c.Product+"/"+c.Purpose), literal(c.Token), c.State, literal(c.Note), literal(c.Evidence))
	}
	fmt.Fprintf(&b, "\n## Catalog changes\n\nBaseline %.7s · %s · %d codes. Added %d and retired %d.\n\n", a.Catalog.BaselineRevision, a.Catalog.BaselineVersion, a.Catalog.BaselineCount, len(a.Catalog.Added), len(a.Catalog.Retired))
	if len(a.Catalog.Added) > 0 {
		fmt.Fprintf(&b, "New active codes · %s\n\n", strings.Join(a.Catalog.Added, ", "))
	}
	for _, r := range a.Catalog.Retired {
		target := "no replacement"
		if r.Replacement != "" {
			target = r.Replacement
		}
		fmt.Fprintf(&b, "- %s · %s · %s · %s · %s\n", literal(r.Code), r.RetiredIn, literal(target), literal(r.Reason), literal(r.Migration))
	}
	fmt.Fprintf(&b, "Input SHA-256 %s\n", literal(a.InputHash))
	return b.String()
}
