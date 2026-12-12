package review

import (
	"fmt"
	"html/template"
	"strings"
)

func code(s string) string {
	if s == "" {
		return "—"
	}
	return "`" + strings.NewReplacer("`", "%60", "<", "%3C", ">", "%3E", "|", "%7C", "\n", " ", "\r", " ").Replace(s) + "`"
}
func Markdown(d *Desk) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Release review · %s\n\nBaseline %d · current %d · evaluated %s UTC · %d of %d routes observed\n\n", d.Decision.Verdict, d.Decision.Base.RunID, d.RunID, d.AsOf, d.Decision.Observed, d.Decision.Total)
	for _, reason := range d.Decision.IncompleteReasons {
		fmt.Fprintf(&b, "- Evidence gap · %s\n", code(reason))
	}
	for _, g := range d.Cohorts {
		fmt.Fprintf(&b, "- %s · %s · %d paths\n", code(g.Name), code(g.Annotation), len(g.Paths))
	}
	for _, v := range d.Visits {
		fmt.Fprintf(&b, "- Run %d · %s · %s · %s · %s\n", v.RunID, v.Role, code(v.At), code(v.Revision), code(v.State))
	}
	for _, i := range d.Items {
		fmt.Fprintf(&b, "\n### %s · %s · %s\n\n%s · %s · owner %s\n\n%s\n\n", i.State, code(i.Code), code(i.Path), code(i.ID), code(i.Family), code(i.Owner), code(i.Action))
		if i.Note != "" {
			fmt.Fprintf(&b, "Note · %s\n\n", code(i.Note))
		}
		if w := i.Waiver; w != nil {
			fmt.Fprintf(&b, "Waiver · %s · expires %s UTC · %s · expired %t\n\n", code(w.Owner), w.Expires, code(w.Reason), i.Expired)
		}
		for _, v := range i.Observations {
			fmt.Fprintf(&b, "- Run %d · %s · %s · %s\n", v.RunID, v.State, code(strings.Join(v.Evidence, " / ")), code(strings.Join(v.Gaps, " / ")))
		}
		fmt.Fprintf(&b, "\nRetest · %s\n", code(i.Retest))
	}
	fmt.Fprintf(&b, "\nPlan SHA-256 %s. Waivers affect review decisions only. Missing evidence cannot confirm a repair.\n", code(d.PlanHash))
	return b.String()
}

var deskView = template.Must(template.New("desk").Funcs(template.FuncMap{"join": strings.Join}).Parse(`
<style>
.desk{--edge:#c7d5cc;--good:#00594b;--paper:#fffefa;--ink:#173b36;--bad:#923916;color:var(--ink)}
.desk a{color:var(--good);text-underline-offset:3px}.desk a:focus-visible,.desk input:focus-visible,.desk summary:focus-visible{outline:3px solid var(--bad);outline-offset:4px}
.desk nav{display:flex;gap:10px 24px;flex-wrap:wrap}
.desk .top{background:#133d37;color:#fafffa;margin:18px 0 12px;padding:20px;display:flex;justify-content:space-between;align-items:center;gap:1rem;flex-wrap:wrap}
.desk .verdict{font:500 2.1rem/1.1 Georgia,serif}.desk .top small{display:block;color:#c4e6d5}
.desk .visits{list-style:none;display:flex;flex-wrap:wrap;padding:0;gap:12px}.desk .visits li{flex:1 1 11rem;border-top:3px solid #699181;padding:9px 0}
.desk .visits small{display:block;color:#415e58}.desk .meta{font-size:.88rem;color:#48615a}
.desk .control{border:1px solid var(--edge);border-left:4px solid #477666;margin:13px 0;background:var(--paper);padding:14px 16px}
.desk .open{border-left-color:#a1411c}.desk .unverified,.desk .waived{border-left-color:#8d6710}
.desk .state{font:700 .8rem ui-monospace,monospace;letter-spacing:.03em;text-transform:uppercase}
.desk .open .state{color:var(--bad)}.desk .verified .state{color:var(--good)}
.desk summary{font-size:1rem}.desk summary .owner{font-weight:400}.desk .control code{user-select:all}
.desk .dates{border-top:1px solid var(--edge);padding-top:4px;margin:12px 0 6px}
.desk label{display:inline-block;padding:4px 12px 4px 2px;cursor:pointer}
.desk input{accent-color:var(--good);width:1.1rem;height:1.1rem;vertical-align:middle}
.desk #attention:checked ~ .verified,.desk #attention:checked ~ .clear,.desk #attention:checked ~ .waived{display:none}
.desk #verified:checked ~ .control:not(.verified),.desk #waived:checked ~ .control:not(.waived){display:none}
.desk fieldset{margin:0;min-width:0;border:0;padding:0}
.desk legend{font-weight:600;padding:0;margin-bottom:6px}
</style>
<div class="desk">
<h2>Release review</h2>
<nav aria-label="Review sections"><a href="#timeline">Capture history</a><a href="#work">Controls</a><a href="#routes">Route evidence</a><a href="#audit">Review record</a></nav>
<div class="top"><div><small>Contract decision · {{.AsOf}} UTC</small><span class="verdict">{{.Decision.Verdict}}</span></div>
<div><strong>{{.Decision.Observed}} of {{.Decision.Total}}</strong> routes observed<br>Open {{index .Counts "open"}} · Unverified {{index .Counts "unverified"}} · Waived {{index .Counts "waived"}} · Verified {{index .Counts "verified"}}</div></div>
{{with .Decision.IncompleteReasons}}<p class="notice">Evidence limits · {{join . ", "}}</p>{{end}}
<p class="meta">This is a dated replay. A waiver leaves the finding visible. A verified repair needs a later eligible observation under the same baseline.</p>
<h3 id="timeline">Capture history</h3>
<ol class="visits">{{range .Visits}}<li><strong>#{{.RunID}} · {{.Role}}</strong><small>{{.At}}</small>{{.State}}{{with .Revision}} · <bdi>{{.}}</bdi>{{end}}</li>{{end}}</ol>
{{range .Cohorts}}<details><summary>{{.Name}} · {{len .Paths}} paths</summary><p>{{.Annotation}}</p><ul>{{range .Paths}}<li><bdi>{{.}}</bdi></li>{{end}}</ul></details>{{end}}
<h3 id="work">Controls</h3>
{{if .Items}}<fieldset><legend>Show controls</legend>
<input id="all" name="view" type="radio" checked><label for="all">All ({{len .Items}})</label>
<input id="attention" name="view" type="radio"><label for="attention">Open or unverified</label>
<input id="waived" name="view" type="radio"><label for="waived">Waived ({{index .Counts "waived"}})</label>
<input id="verified" name="view" type="radio"><label for="verified">Verified repairs ({{index .Counts "verified"}})</label>
{{range .Items}}
<details class="control {{.State}}" id="{{.ID}}">
<summary><span class="state">{{.State}}</span> · <bdi>{{.Path}}</bdi> · {{.Code}} · <span class="owner">{{.Owner}}</span></summary>
<p class="meta">Control <code>{{.ID}}</code> · {{.Family}}{{with .Cohorts}} · {{join . " / "}}{{end}}</p>
<p>{{.Action}}</p>{{with .Note}}<p><strong>Assignment</strong> · {{.}}</p>{{end}}
{{with .Waiver}}<p class="notice">Waiver · {{.Owner}} · expires {{.Expires}} UTC · {{.Reason}}</p>{{end}}
{{if .Expired}}<p><strong>Expired waiver. The original control applies.</strong></p>{{end}}
<div class="dates">{{range .Observations}}
<p><strong>Run {{.RunID}} · {{.State}}</strong>{{with .Status}} · HTTP {{.}}{{end}}{{with .Index}} · index {{.}}{{end}}</p>
{{range .Evidence}}<p><bdi>{{.}}</bdi></p>{{end}}
{{range .Gaps}}<p>Unverified · <bdi>{{.}}</bdi></p>{{end}}
{{end}}</div><p><strong>Retest</strong> · {{.Retest}}</p>
<details><summary>Local commands for this control</summary>
<p>Use the original database and replace the sample file names and owner. Assignment creates a new plan. A retest reads a later saved crawl.</p>
<p><code>site-lens desk explain --file plan.json --run {{$.RunID}} --id {{.ID}}</code></p>
<p><code>site-lens desk assign --file plan.json --run {{$.RunID}} --id {{.ID}} --owner "Review team" --note "Review this control" --retest "Repeat the route check" --out assigned.json</code></p>
{{if or (eq .State "open") (eq .State "waived") (eq .State "unverified")}}<p><code>site-lens desk retest --file assigned.json --run {{$.RunID}} --id {{.ID}} --target LATER_RUN_ID --out retested.json</code></p>{{end}}</details>
</details>{{end}}</fieldset>
{{else}}<p>No findings or assigned controls in this selection. Check the route table for any coverage gaps.</p>{{end}}
<h3 id="routes">Route evidence</h3>
<div style="overflow:auto" tabindex="0" role="region" aria-label="Release route observations"><table><thead><tr><th scope="col">Path</th><th scope="col">Family and owner</th><th scope="col">Baseline</th><th scope="col">Current</th><th scope="col">Decision</th></tr></thead>
<tbody>{{range .Decision.Routes}}<tr><td><bdi>{{.Path}}</bdi> · {{.Visibility}}</td><td>{{.Family}} · {{.Owner}}</td>
<td>{{template "point" .Base}}</td><td>{{template "point" .Target}}</td><td>{{.Verdict}}{{with .Unknown}} · {{join . ", "}}{{end}}</td></tr>{{end}}</tbody></table></div>
<details id="audit"><summary>Review record and keyboard controls</summary>
<p>Use Tab to move through controls, arrow keys to change the filter, and Enter or Space to open evidence. Copy the stable control ID to use with the local desk commands. No page action changes a record.</p>
<p>Plan SHA-256 <code>{{.PlanHash}}</code></p>{{with .Parent}}<p>Previous plan <code>{{.}}</code></p>{{end}}
<p>Contract SHA-256 <code>{{.Decision.ContractHash}}</code></p>
<p>Inventory observations{{range $key,$n:=.Inventory}} · {{$key}} {{$n}}{{else}} · none{{end}}</p></details>
</div>
{{define "point"}}{{if .Status}}HTTP {{.Status}}{{else}}No status{{end}} · {{.Disposition}}<br>Index {{.Index}} · preview {{.Preview}}{{with .Canonical}}<br>Canonical <bdi>{{.}}</bdi>{{end}}{{end}}`))

func HTML(d *Desk) template.HTML {
	var out strings.Builder
	if err := deskView.Execute(&out, d); err != nil {
		return "<p>Review unavailable.</p>"
	}
	return template.HTML(out.String())
}
