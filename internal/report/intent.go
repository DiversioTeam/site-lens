package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func intentCount[T int | int64](p *T) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprint(*p)
}

func intentAction(code string) string {
	switch code {
	case "keep":
		return "Keep the separate pages and preserve their intended audiences."
	case "clarify":
		return "Clarify each page’s purpose in its title, opening answer and link labels."
	case "consider_merge":
		return "Consider a merge only after checking unique tasks, conversions, incoming links and redirects."
	default:
		return "Investigate the recorded evidence before changing either page."
	}
}

func intentWindow(r seo.IntentReview) string {
	d := r.Demand
	if d.Window == nil {
		return "No observation set selected."
	}
	w := d.Window
	s := fmt.Sprintf("Search Console · set %s · %s · %s to %s · %s · revision %d · %s", intentCount(r.Request.ObservationID), w.PropertyID, w.PeriodStart, w.PeriodEnd, w.Timezone, d.Revision, d.Completeness)
	for _, k := range []string{"country", "device"} {
		if v := w.Filters[k]; v != "" {
			s += " · " + k + " " + v
		}
	}
	return s
}

func intentCues(items []string) string {
	return strings.ReplaceAll(strings.Join(items, ", "), "_", " ")
}

func IntentMarkdown(a *seo.IntentAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Search intent review\n\nRun %d · %s · %d pairs · plan SHA-256 %s\n\n", a.RunID, indexCell(a.CreatedAt), len(a.Reviews), indexCell(a.ContractHash))
	b.WriteString("Observed impressions on two URLs cannot establish lost traffic or competing intent. Review each suggestion with its owner. No changes were made.\n\n")
	if a.Incomplete {
		b.WriteString("Some observations are incomplete. Unknown figures remain unmeasured.\n\n")
	}
	for _, r := range a.Reviews {
		fmt.Fprintf(&b, "### %s · %s\n\n%s\n\n", indexCell(r.Request.ID), indexCell(r.Request.Query), intentAction(r.Recommendation))
		fmt.Fprintf(&b, "Decision %s · %s · %s\n\n", indexCell(r.Recommendation), indexCell(r.Status), indexCell(intentWindow(r)))
		b.WriteString("| Page | Audience and goal | Demand | Impressions | Clicks | Click distance | Referrers | Required by |\n|---|---|---|---:|---:|---:|---:|---:|\n")
		line := func(g seo.IntentGoal, m seo.IntentMetrics, n seo.IntentNavigation) {
			fmt.Fprintf(&b, "| %s | %s · %s | %s | %s | %s | %s | %s | %s |\n", indexCell(g.URL), indexCell(g.Audience), indexCell(g.Intent), indexCell(m.State), intentCount(m.Impressions), intentCount(m.Clicks), intentCount(n.Distance), intentCount(n.Referrers), intentCount(n.RequiredBy))
		}
		line(r.Request.Left, r.Demand.Left, r.Left)
		line(r.Request.Right, r.Demand.Right, r.Right)
		fmt.Fprintf(&b, "\nShared reachable referrers %s · %s", intentCount(r.SharedReferrers), indexCell(intentCues(r.Basis)))
		if r.Match != nil {
			fmt.Fprintf(&b, " · %s", overlapMeasure(*r.Match))
		}
		if len(r.Counterexamples) > 0 {
			fmt.Fprintf(&b, "\n\nCheck %s.", indexCell(intentCues(r.Counterexamples)))
		}
		if r.Request.ApprovedVariant {
			fmt.Fprintf(&b, "\n\nApproved variant · %s", indexCell(r.Request.VariantReason))
		}
		fmt.Fprintf(&b, "\n\nOwner · %s · Retest · %s\n\n", indexCell(r.Request.Owner), indexCell(r.Request.Retest))
	}
	return b.String()
}

var intentTemplate = template.Must(template.New("intent").Funcs(template.FuncMap{"count": intentCount[int], "observed": intentCount[int64], "window": intentWindow, "action": intentAction, "cues": intentCues, "measure": overlapMeasure}).Parse(`
<h2>Search intent review</h2>
<p>Run {{.RunID}} · {{.CreatedAt}} · pairs {{len .Reviews}}<br>Plan SHA-256 <code style="overflow-wrap:anywhere">{{.ContractHash}}</code></p>
<p>Observed impressions on two URLs cannot establish lost traffic or competing intent. Review each suggestion with its owner. No changes were made.</p>
{{if .Incomplete}}<p>Some observations are incomplete. Unknown figures remain unmeasured.</p>{{end}}
{{range .Reviews}}<section style="overflow-wrap:anywhere"><h3>{{.Request.ID}} · <bdi>{{.Request.Query}}</bdi></h3>
<p><strong>{{action .Recommendation}}</strong><br>{{.Recommendation}} · {{.Status}}</p>
<p>{{window .}}</p>
<div style="overflow:auto"><table><thead><tr><th scope="col">Page</th><th scope="col">Audience and goal</th><th scope="col">Demand</th><th scope="col">Impressions</th><th scope="col">Clicks</th><th scope="col">Click distance</th><th scope="col">Referrers</th><th scope="col">Required by</th></tr></thead>
<tbody>
<tr><td><bdi>{{.Request.Left.URL}}</bdi></td><td><bdi>{{.Request.Left.Audience}}</bdi> · <bdi>{{.Request.Left.Intent}}</bdi></td><td>{{.Demand.Left.State}}</td><td>{{observed .Demand.Left.Impressions}}</td><td>{{observed .Demand.Left.Clicks}}</td><td>{{count .Left.Distance}}</td><td>{{count .Left.Referrers}}</td><td>{{count .Left.RequiredBy}}</td></tr>
<tr><td><bdi>{{.Request.Right.URL}}</bdi></td><td><bdi>{{.Request.Right.Audience}}</bdi> · <bdi>{{.Request.Right.Intent}}</bdi></td><td>{{.Demand.Right.State}}</td><td>{{observed .Demand.Right.Impressions}}</td><td>{{observed .Demand.Right.Clicks}}</td><td>{{count .Right.Distance}}</td><td>{{count .Right.Referrers}}</td><td>{{count .Right.RequiredBy}}</td></tr>
</tbody></table></div>
<p>Shared reachable referrers {{count .SharedReferrers}} · {{cues .Basis}}{{with .Match}} · {{measure .}}{{end}}</p>
{{with .Counterexamples}}<p>Check {{cues .}}.</p>{{end}}
{{if .Request.ApprovedVariant}}<p>Approved variant · {{.Request.VariantReason}}</p>{{end}}
<p>Owner · <bdi>{{.Request.Owner}}</bdi><br>Retest · <bdi>{{.Request.Retest}}</bdi></p></section>{{end}}`))

func IntentHTML(a *seo.IntentAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := intentTemplate.Execute(&b, a); err != nil {
		return "<p>Search intent review unavailable.</p>"
	}
	return template.HTML(b.String())
}
