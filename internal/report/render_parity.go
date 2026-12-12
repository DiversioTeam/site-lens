package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type RenderAudit struct {
	Plan     *seo.RenderPlan         `json:"plan"`
	Observed int                     `json:"observed"`
	Unknown  int                     `json:"unknown"`
	Changed  int                     `json:"changed"`
	Pages    []seo.RenderObservation `json:"pages"`
}

func RenderEvidence(plan *seo.RenderPlan, rows []seo.RenderObservation) *RenderAudit {
	if plan == nil && len(rows) == 0 {
		return nil
	}
	a := &RenderAudit{Plan: plan, Pages: rows}
	for _, row := range rows {
		if row.Status == "observed" {
			a.Observed++
			if len(row.Changes) > 0 {
				a.Changed++
			}
		} else {
			a.Unknown++
		}
	}
	return a
}

func ParityMarkdown(a *RenderAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Source and browser comparison\n\n%d observed · %d changed · %d unknown. Browser observations do not affect the source score.\n\n", a.Observed, a.Changed, a.Unknown)
	if len(a.Pages) == 0 {
		b.WriteString("No selected page produced browser evidence.\n\n")
		return b.String()
	}
	for _, p := range a.Pages {
		fmt.Fprintf(&b, "- %s · %s · %s", indexCell(p.URL), indexCell(p.Status), indexCell(p.Reason))
		if len(p.Changes) > 0 {
			fmt.Fprintf(&b, " · %s", indexCell(strings.Join(p.Changes, ", ")))
		}
		if p.After != nil {
			fmt.Fprintf(&b, " · text bytes %d → %d · links %d → %d", p.Before.TextBytes, p.After.TextBytes, p.Before.LinkCount, p.After.LinkCount)
			if p.Before.NoIndex != p.After.NoIndex || p.Before.NoSnippet != p.After.NoSnippet {
				fmt.Fprintf(&b, " · meta noindex %t → %t · meta nosnippet %t → %t", p.Before.NoIndex, p.After.NoIndex, p.Before.NoSnippet, p.After.NoSnippet)
			}
		}
		if len(p.Diagnostics) > 0 {
			fmt.Fprintf(&b, " · %s", indexCell(strings.Join(p.Diagnostics, ", ")))
		}
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return b.String()
}

var parityTmpl = template.Must(template.New("render").Funcs(template.FuncMap{"join": strings.Join}).Parse(`
<h2>Source and browser comparison</h2>
<p>{{.Observed}} observed · {{.Changed}} changed · {{.Unknown}} unknown. The source score uses HTTP evidence only.</p>
{{with .Plan}}<p class="mono">{{.Width}} × {{.Height}} · {{.Locale}} · {{.SettleMS}} ms settling · {{.TimeoutMS}} ms timeout · up to {{.MaxPages}} pages</p>{{end}}
{{if .Pages}}
<table><thead><tr><th>Effective URL</th><th>Result</th><th>Source → browser</th><th>Resource requests</th></tr></thead>
<tbody>{{range .Pages}}
<tr><td class="mono"><bdi>{{.URL}}</bdi>{{if .Browser}}<br>Chromium {{.Browser}} · Playwright {{.Playwright}}{{end}}</td>
<td><strong>{{.Status}}</strong> · {{.Reason}}<br>{{join .Changes ", "}}<br>{{join .Diagnostics ", "}}</td>
<td>{{if .After}}Text bytes {{.Before.TextBytes}} → {{.After.TextBytes}}<br>Links {{.Before.LinkCount}} → {{.After.LinkCount}}<br>Media elements {{.Before.MediaCount}} → {{.After.MediaCount}}<br>JSON-LD {{.Before.Blocks}} → {{.After.Blocks}}<br>Meta noindex {{.Before.NoIndex}} → {{.After.NoIndex}}<br>Meta nosnippet {{.Before.NoSnippet}} → {{.After.NoSnippet}}{{else}}Unavailable{{end}}</td>
<td>{{.Requests}} broker requests · {{.ResourceBytes}} bytes<br>{{.Blocked}} blocked by broker · {{.Failed}} failed</td></tr>
{{end}}</tbody></table>
{{else}}<p>No matching HTML page was observed.</p>{{end}}`))

func ParityHTML(a *RenderAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := parityTmpl.Execute(&b, a); err != nil {
		return "<p>Browser evidence unavailable</p>"
	}
	return template.HTML(b.String())
}
