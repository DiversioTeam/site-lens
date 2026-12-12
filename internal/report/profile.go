package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Apply the human display limit after prioritizing failures and gaps. JSON
// preserves the full stable path/check order for independent replay.
func profileRows(a *seo.ProfileAudit) []seo.ProfileCheck {
	rows := make([]seo.ProfileCheck, 0, min(80, len(a.Rows)))
	for _, state := range []string{"fail", "unknown", "excepted", "pass"} {
		for _, r := range a.Rows {
			if r.State == state {
				rows = append(rows, r)
			}
			if len(rows) == 80 {
				return rows
			}
		}
	}
	return rows
}

func ProfileMarkdown(a *seo.ProfileAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Site profile · %s · %s\n\nRun %d · %s · revision %s · owner %s\n\n", indexCell(a.ProfileID), indexCell(a.Status), a.RunID, indexCell(a.AsOf), indexCell(a.Revision), indexCell(a.Owner))
	fmt.Fprintf(&b, "Effective %s until %s exclusive · matched paths %d · pass %d · fail %d · unknown %d · excepted %d.\n\n", indexCell(a.Effective), indexCell(a.Expires), a.Paths, a.Counts["pass"], a.Counts["fail"], a.Counts["unknown"], a.Counts["excepted"])
	b.WriteString("These owner expectations apply to saved evidence only. They do not change crawl scores or guarantee eligibility for search features.\n\n")
	if a.CanonicalOrigin != "" {
		fmt.Fprintf(&b, "Canonical declarations use %s. The review did not fetch the declared URLs.\n\n", indexCell(a.CanonicalOrigin))
	}
	if a.Incomplete {
		fmt.Fprintf(&b, "Incomplete evaluation · %s\n\n", indexCell(strings.Join(a.Limitations, ", ")))
	}
	for _, x := range a.Expired {
		fmt.Fprintf(&b, "- Expired exception · %s · %s · %s · %s\n", indexCell(x.Path), indexCell(x.Check), indexCell(x.Owner), indexCell(x.Expires))
	}
	rows := profileRows(a)
	if len(rows) > 0 {
		b.WriteString("\n| Path and template | Check | Expected | Observed | Result | Notes |\n|---|---|---|---|---|---|\n")
	}
	for _, r := range rows {
		note := r.Reason
		if x := r.Exception; x != nil {
			if note != "" {
				note += " · "
			}
			note += x.Owner + " · " + x.Reason + " · expires " + x.Expires
		}
		fmt.Fprintf(&b, "| %s · %s | %s | %s | %s | %s | %s |\n", indexCell(r.Path), indexCell(r.Template), indexCell(r.Check), indexCell(r.Expected), indexCell(r.Observed), indexCell(r.State), indexCell(note))
	}
	if len(rows) < len(a.Rows) {
		fmt.Fprintf(&b, "\nShowing %d of %d captured checks. See JSON for all captured rows.\n", len(rows), len(a.Rows))
	}
	b.WriteByte('\n')
	return b.String()
}

var profileTemplate = template.Must(template.New("profile").Funcs(template.FuncMap{"join": strings.Join, "rows": profileRows}).Parse(`
<h2>Site profile · {{.ProfileID}} · {{.Status}}</h2>
<p>Run {{.RunID}} · {{.AsOf}} · revision {{.Revision}} · owner <bdi>{{.Owner}}</bdi><br>Effective {{.Effective}} until {{.Expires}} exclusive.</p>
<p>Matched paths {{.Paths}} · pass {{index .Counts "pass"}} · fail {{index .Counts "fail"}} · unknown {{index .Counts "unknown"}} · excepted {{index .Counts "excepted"}}.</p>
<p>These owner expectations apply to saved evidence only. They do not change crawl scores or guarantee eligibility for search features.</p>
{{if .CanonicalOrigin}}<p>Canonical declarations use <bdi>{{.CanonicalOrigin}}</bdi>. The review did not fetch the declared URLs.</p>{{end}}
{{if .Incomplete}}<p class="notice">Incomplete evaluation · {{join .Limitations ", "}}</p>{{end}}
{{if .Expired}}<details><summary>Expired exceptions ({{len .Expired}})</summary>
<ul>{{range .Expired}}<li><bdi>{{.Path}}</bdi> · {{.Check}} · <bdi>{{.Owner}}</bdi> · {{.Expires}}</li>{{end}}</ul></details>{{end}}
{{$items:=rows .}}{{if $items}}<div style="overflow:auto"><table style="overflow-wrap:anywhere"><thead><tr><th scope="col">Path and template</th><th scope="col">Check</th><th scope="col">Expected</th><th scope="col">Observed</th><th scope="col">Result</th></tr></thead>
<tbody>{{range $items}}<tr><td><bdi>{{.Path}}</bdi><br>{{.Template}}</td><td>{{.Check}}</td><td><bdi>{{.Expected}}</bdi></td><td><bdi>{{.Observed}}</bdi></td><td><strong>{{.State}}</strong>{{with .Reason}}<br>{{.}}{{end}}{{with .Exception}}<br>{{.Reason}}<br><bdi>{{.Owner}}</bdi> · expires {{.Expires}}{{end}}</td></tr>{{end}}</tbody></table></div>{{end}}
{{if lt (len $items) (len .Rows)}}<p>Showing {{len $items}} of {{len .Rows}} captured checks. See JSON for all captured rows.</p>{{end}}`))

func ProfileHTML(a *seo.ProfileAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := profileTemplate.Execute(&b, a); err != nil {
		return "<p>Profile evidence unavailable.</p>"
	}
	return template.HTML(b.String())
}
