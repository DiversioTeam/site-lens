package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type policyDisplay struct {
	*seo.ProviderPolicySnapshot
	Rows       []seo.ProviderDecision
	Specified  int
	Unexpected int
	Unknown    int
	Omitted    int
}

func policyView(snapshot *seo.ProviderPolicySnapshot) policyDisplay {
	v := policyDisplay{ProviderPolicySnapshot: snapshot}
	const maxRows = 60
	// Put mismatches first without changing the stable order of the underlying
	// snapshot or using a name-based sort that hides an entire language.
	for _, mismatches := range []bool{true, false} {
		for _, d := range snapshot.Decisions {
			unexpected := strings.HasPrefix(d.Verdict, "unexpected_") || strings.HasPrefix(d.PreviewVerdict, "unexpected_")
			if unexpected != mismatches {
				continue
			}
			if d.Intent == "wanted" || d.Intent == "excluded" {
				v.Specified++
			}
			if unexpected {
				v.Unexpected++
			}
			if d.State == "unknown" {
				v.Unknown++
			}
			if len(v.Rows) < maxRows {
				v.Rows = append(v.Rows, d)
			} else {
				v.Omitted++
			}
		}
	}
	return v
}

var policyTemplate = template.Must(template.New("provider policy").Parse(`
<h2>Provider access by URL and purpose</h2>
<p>{{len .Decisions}} decisions · {{if .Specified}}{{.Unexpected}} mismatches across {{.Specified}} stated intentions including previews{{else}}No owner intent supplied{{end}} · {{.Unknown}} unknown current states</p>
<p>Registry {{.RegistryVersion}} · verified {{.Verified}} · review due {{.ReviewDue}}{{if .ReviewRecommended}} · <strong>Recheck provider guidance</strong>{{end}}</p>
<p>These are simulated controls. Actual visits, indexing and citations need separate evidence.</p>
<table><thead><tr><th>URL and purpose</th><th>Evidence</th><th>Intent</th><th>As of {{.AsOf}}</th>{{if .PreviewDate}}<th>Preview {{.PreviewDate}}</th>{{end}}</tr></thead>
<tbody>{{range .Rows}}<tr><td>{{.URL}}<br>{{.Product}} · {{.Purpose}}</td>
<td><a href="{{.Source}}" rel="noreferrer">{{.Token}}</a> · {{.RegistryType}}<br>{{.RobotsState}} {{.MatchedRule}}
{{if .SharedRule}}<br>Shared {{.SharedRule}}{{end}}
{{if .Owner}}<br>{{.Owner.Source}} {{.Owner.Value}} · {{.Owner.ObservedAt}} · {{.OwnerFreshness}}{{if .OwnerInherited}} · inherited{{end}}{{end}}</td>
<td>{{.Intent}}{{if .IntentPrefix}}<br>{{.IntentPrefix}}{{end}}</td><td><strong>{{.State}}</strong> · {{.Verdict}}<br>{{.Reason}}</td>
{{if $.PreviewDate}}<td>{{.PreviewState}} · {{.PreviewVerdict}}<br>{{.PreviewReason}}</td>{{end}}</tr>{{end}}</tbody></table>
{{if .Omitted}}<p>{{.Omitted}} additional decisions in report.json.</p>{{end}}
`))

// ProviderPolicyHTML returns only output of the escaping HTML template.
func ProviderPolicyHTML(snapshot *seo.ProviderPolicySnapshot) template.HTML {
	if snapshot == nil {
		return ""
	}
	var b strings.Builder
	if err := policyTemplate.Execute(&b, policyView(snapshot)); err != nil {
		return "<p>Provider policy unavailable</p>"
	}
	return template.HTML(b.String())
}

func ProviderPolicyMarkdown(snapshot *seo.ProviderPolicySnapshot) string {
	return providerMarkdown(snapshot, false)
}

func ProviderPolicyQueryMarkdown(snapshot *seo.ProviderPolicySnapshot) string {
	return providerMarkdown(snapshot, true)
}

func providerMarkdown(snapshot *seo.ProviderPolicySnapshot, query bool) string {
	if snapshot == nil {
		return ""
	}
	view := policyView(snapshot)
	if query {
		view.Rows = snapshot.Decisions
		view.Omitted = 0
	}
	var b strings.Builder
	intent := "No owner intent supplied"
	if view.Specified > 0 {
		intent = fmt.Sprintf("%d mismatches across %d stated intentions including previews", view.Unexpected, view.Specified)
	}
	fmt.Fprintf(&b, "## Provider access by URL and purpose\n\n%d decisions · %s · %d unknown current states\n\n", len(snapshot.Decisions), intent, view.Unknown)
	fmt.Fprintf(&b, "Registry %s · verified %s · review due %s", snapshot.RegistryVersion, snapshot.Verified, snapshot.ReviewDue)
	if snapshot.ReviewRecommended {
		b.WriteString(" · **Recheck provider guidance**")
	}
	fmt.Fprintf(&b, "\n\nSimulated controls as of %s. Actual visits, indexing and citations need separate evidence.\n\n", snapshot.AsOf)
	for _, d := range view.Rows {
		fmt.Fprintf(&b, "- %s / %s · %s · %s · %s · %s · %s", d.Product, d.Purpose, d.URL, d.Intent, d.State, d.Verdict, d.Reason)
		if d.Owner != nil {
			fmt.Fprintf(&b, " · %s %s %s", d.Owner.Source, d.Owner.ObservedAt, d.OwnerFreshness)
		}
		if snapshot.PreviewDate != "" {
			fmt.Fprintf(&b, " · Preview %s · %s · %s · %s", snapshot.PreviewDate, d.PreviewState, d.PreviewVerdict, d.PreviewReason)
		}
		b.WriteByte('\n')
	}
	if view.Omitted > 0 {
		fmt.Fprintf(&b, "\n%d additional decisions in report.json.\n", view.Omitted)
	}
	b.WriteByte('\n')
	return b.String()
}
