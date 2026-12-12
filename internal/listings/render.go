package listings

import (
	"fmt"
	"html/template"
	"strings"
)

func cell(s string) string {
	return "`" + strings.NewReplacer("`", "%60", "|", "%7C", "<", "%3C", ">", "%3E", "\n", " ", "\r", " ").Replace(s) + "`"
}

const method = "Address checks compare the public export against the owner’s register. Page checks use the saved crawl. Review the original page for the displayed address. Provider notes apply only inside each pack’s scope and dates."

func addressSummary(r Row) string {
	s := r.Address
	if len(r.DifferentFields) > 0 {
		s += " · " + strings.Join(r.DifferentFields, ", ")
	}
	if len(r.UnverifiedFields) > 0 {
		s += " · unverified " + strings.Join(r.UnverifiedFields, ", ")
	}
	return s
}

func Markdown(a *Result) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Branch listings · run %d\n\nOwner %s · as of %s · capture %s · match %d · review %d · unknown %d\n\n%s\n\n", a.RunID, cell(a.Owner), a.AsOf, a.CrawlDate, a.Counts["match"], a.Counts["review"], a.Counts["unknown"], method)
	if a.Incomplete {
		b.WriteString("Some coverage or policy evidence is unavailable.\n\n")
	}
	for _, p := range a.Packs {
		fmt.Fprintf(&b, "- %s · %s · reviewed %s · active [%s, %s) · %s · [Source](%s)\n  %s %s\n", cell(p.Provider), p.Status, p.Reviewed, p.Effective, p.Sunset, p.Scope, p.Source, p.AddressRule, p.WebsiteRule)
	}
	b.WriteString("\n| Branch | Provider | Address | Website | Page | State | Evidence |\n|---|---|---|---|---|---|---|\n")
	for _, r := range a.Rows {
		fmt.Fprintf(&b, "| %s · %s · %s | %s · %s | %s | %s | %s | %s | %s |\n", cell(r.Branch), cell(r.Kind), cell(r.Path), cell(r.Provider), r.ObservedOn, addressSummary(r), r.Website, r.Page, r.State, strings.Join(r.Reasons, ", "))
	}
	b.WriteByte('\n')
	return b.String()
}

var listingTemplate = template.Must(template.New("listings").Funcs(template.FuncMap{"address": addressSummary, "join": strings.Join, "method": func() string { return method }}).Parse(`
<h2>Branch listings · run {{.RunID}}</h2>
<p>Owner <bdi>{{.Owner}}</bdi> · as of {{.AsOf}} · capture {{.CrawlDate}} · match {{index .Counts "match"}} · review {{index .Counts "review"}} · unknown {{index .Counts "unknown"}}</p>
<p>{{method}}</p>
{{if .Incomplete}}<p class="notice">Some coverage or policy evidence is unavailable.</p>{{end}}
<div style="overflow:auto"><table><thead><tr><th scope="col">Branch</th><th scope="col">Provider</th><th scope="col">Address</th><th scope="col">Website</th><th scope="col">Page</th><th scope="col">Review</th></tr></thead>
<tbody>{{range .Rows}}<tr><td>{{.Branch}} · {{.Kind}}<br><bdi>{{.Path}}</bdi></td><td>{{.Provider}}<br>{{.ObservedOn}} · {{.PackStatus}}</td>
<td>{{address .}}</td><td>{{.Website}}</td><td>{{.Page}}</td><td><strong>{{.State}}</strong><br>{{join .Reasons ", "}}</td></tr>{{end}}</tbody></table></div>
<h3>Guidance reviewed</h3>
{{range .Packs}}<p><a href="{{.Source}}" rel="noreferrer">{{.Provider}}</a> · version {{.Version}} · {{.Status}} · reviewed {{.Reviewed}} · active {{.Effective}} until {{.Sunset}} exclusive.<br>{{.Scope}}. {{.AddressRule}} {{.WebsiteRule}}</p>{{end}}`))

func HTML(a *Result) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := listingTemplate.Execute(&b, a); err != nil {
		return "<p>Listing evidence unavailable.</p>"
	}
	return template.HTML(b.String())
}
