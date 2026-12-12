package report

import (
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const claimsScope = "Each claim is compared with the approval effective on the run date. A match records wording in one captured passage. Check negation, conditions and source authority manually. Missing evidence cannot establish an error."

func claimRevisionText(r seo.ClaimRevision) string {
	fields := []string{"From " + r.From}
	for _, f := range [][2]string{{"until", r.Until}, {"value", r.Value}, {"unit", r.Unit}, {"qualifier", r.Qualifier}, {"method", r.Method}, {"version", r.Version}, {"source", r.Source}} {
		if f[1] != "" {
			fields = append(fields, f[0]+" "+f[1])
		}
	}
	if e := r.Entity; e != nil {
		fields = append(fields, strings.TrimSpace(e.Type+" "+e.ID))
		for _, name := range slices.Sorted(maps.Keys(e.Fields)) {
			fields = append(fields, name+"="+e.Fields[name])
		}
	}
	return strings.Join(fields, " · ")
}

func claimEntityText(e *seo.ClaimEntityEvidence) string {
	fields := []string{"Entity " + e.State}
	if e.Source != "" {
		fields = append(fields, strings.TrimSpace(e.Source+" "+e.ID))
	}
	for _, name := range slices.Sorted(maps.Keys(e.Observed)) {
		fields = append(fields, name+"="+strings.Join(e.Observed[name], ", "))
	}
	if len(e.Missing) > 0 {
		fields = append(fields, "missing "+strings.Join(e.Missing, ", "))
	}
	if len(e.Different) > 0 {
		fields = append(fields, "different "+strings.Join(e.Different, ", "))
	}
	if e.OlderFrom != "" {
		fields = append(fields, "earlier revision "+e.OlderFrom)
	}
	return strings.Join(fields, " · ")
}

func ClaimsMarkdown(a *seo.ClaimAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Dated claims · run %d\n\n%s\n\n", a.RunID, claimsScope)
	for _, r := range a.Runs {
		fmt.Fprintf(&b, "- Run %d · %s · revision %s · requested %s · %s\n", r.RunID, indexCell(r.CapturedAt), indexCell(r.SourceRevision), indexCell(r.RequestedLanguage), indexCell(r.Completion))
	}
	for _, c := range a.Claims {
		fmt.Fprintf(&b, "\n### %s · %s · %s\n\nOwner %s · Retest %s\n\n", indexCell(c.ID), indexCell(c.Subject), indexCell(c.Locale), indexCell(c.Owner), indexCell(c.Retest))
		for _, r := range c.Revisions {
			fmt.Fprintf(&b, "- %s\n", indexCell(claimRevisionText(r)))
		}
		b.WriteByte('\n')
		for _, v := range c.Observations {
			fmt.Fprintf(&b, "- Run %d · %s · HTML language %s · expected from %s · %s", v.RunID, indexCell(v.URL), indexCell(v.HTMLLanguage), indexCell(v.ExpectedFrom), indexCell(v.State))
			if len(v.Reasons) > 0 {
				fmt.Fprintf(&b, " · %s", indexCell(strings.Join(v.Reasons, ", ")))
			}
			if len(v.Changes) > 0 {
				fmt.Fprintf(&b, " · changes %s", indexCell(strings.Join(v.Changes, ", ")))
			}
			b.WriteByte('\n')
			for _, w := range []*seo.ClaimWitness{v.Witness, v.Older} {
				if w == nil {
					continue
				}
				fmt.Fprintf(&b, "  - Revision %s · passage %d · %s · section %s · source date %s · %s · SHA-256 %s\n", indexCell(w.Revision), w.Passage, indexCell(w.Locale), indexCell(w.Section), indexCell(w.SourceDate), indexCell(w.Text), indexCell(w.Hash))
			}
			if v.Entity != nil {
				fmt.Fprintf(&b, "  - %s\n", indexCell(claimEntityText(v.Entity)))
			}
			if v.SourceLink != "" {
				fmt.Fprintf(&b, "  - Source link %s\n", indexCell(v.SourceLink))
			}
			if len(v.VariantLinks) > 0 {
				fmt.Fprintf(&b, "  - Links to variants %s\n", indexCell(strings.Join(v.VariantLinks, ", ")))
			}
			for _, l := range v.LinkEvidence {
				fmt.Fprintf(&b, "  - Link %s · %s · %s\n", indexCell(l.Target), indexCell(l.Placement), indexCell(l.Text))
			}
		}
	}
	fmt.Fprintf(&b, "\nPlan SHA-256 %s\n", indexCell(a.PlanHash))
	return b.String()
}

var claimsTemplate = template.Must(template.New("claims").Funcs(template.FuncMap{"join": strings.Join, "revision": claimRevisionText, "entity": claimEntityText, "scope": func() string { return claimsScope }}).Parse(`
{{define "witness"}}<p>Revision {{.Revision}} · passage {{.Passage}} · {{.Locale}}{{with .Section}} · <bdi>{{.}}</bdi>{{end}}{{with .SourceDate}} · source date {{.}}{{end}}</p>
<blockquote><bdi>{{.Text}}</bdi></blockquote><details><summary>Source text SHA-256</summary><code>{{.Hash}}</code></details>{{end}}
<section style="overflow-wrap:anywhere">
<h2>Dated claims · run {{.RunID}}</h2>
<p>{{scope}}</p>
<p>Current observations{{range $state,$total:=.CurrentCounts}} · {{$state}} {{$total}}{{end}}</p>
<ul>{{range .Runs}}<li>Run {{.RunID}} · {{.CapturedAt}}{{with .SourceRevision}} · revision {{.}}{{end}}{{with .RequestedLanguage}} · requested {{.}}{{end}} · {{.Completion}}</li>{{end}}</ul>
{{range .Claims}}<h3><bdi>{{.ID}}</bdi> · <bdi>{{.Subject}}</bdi> · {{.Locale}}</h3>
<p>Owner <bdi>{{.Owner}}</bdi> · Retest <bdi>{{.Retest}}</bdi></p>
<ul>{{range .Revisions}}<li>{{revision .}}</li>{{end}}</ul>
<div style="overflow:auto"><table><thead><tr><th scope="col">Run and page</th><th scope="col">Review</th><th scope="col">Captured evidence</th></tr></thead><tbody>
{{range .Observations}}<tr><td>Run {{.RunID}}<br><bdi>{{.URL}}</bdi>{{with .HTMLLanguage}}<br>HTML language {{.}}{{end}}</td>
<td><strong>{{.State}}</strong>{{with .ExpectedFrom}} · expected from {{.}}{{end}}{{with .Reasons}}<p>{{join . ", "}}</p>{{end}}{{with .Changes}}Changes · {{join . ", "}}{{end}}</td>
<td>{{with .Witness}}{{template "witness" .}}{{end}}{{with .Older}}{{template "witness" .}}{{end}}
{{with .Entity}}<p>{{entity .}}</p>{{end}}{{with .SourceLink}}<p>Source link · {{.}}</p>{{end}}{{with .VariantLinks}}<p>Links to variants · {{join . ", "}}</p>{{end}}
{{with .LinkEvidence}}<details><summary>Observed links</summary><ul>{{range .}}<li><bdi>{{.Target}}</bdi> · {{.Placement}} · <bdi>{{.Text}}</bdi></li>{{end}}</ul></details>{{end}}</td></tr>{{end}}
</tbody></table></div>{{end}}<p>Plan SHA-256 <code>{{.PlanHash}}</code></p></section>`))

func ClaimsHTML(a *seo.ClaimAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := claimsTemplate.Execute(&b, a); err != nil {
		return "<p>Claim review unavailable.</p>"
	}
	return template.HTML(b.String())
}
