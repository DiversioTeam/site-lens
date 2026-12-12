package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// IndexingMarkdown summarizes restrictive and uncertain results first. Full
// source positions and declarations are in the JSON and technical report.
func IndexingMarkdown(decisions []seo.IndexingDecision) string {
	return indexingMarkdown(decisions, 15)
}

// IndexingQueryMarkdown respects the CLI's URL filter and limit without
// applying a second cap to an already bounded list.
func IndexingQueryMarkdown(decisions []seo.IndexingDecision) string {
	return indexingMarkdown(decisions, len(decisions))
}

func indexingMarkdown(decisions []seo.IndexingDecision, limit int) string {
	if len(decisions) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Index and preview directives\n\n")
	fmt.Fprintf(&b, "%d URLs evaluated at %s. These controls describe observed declarations. Search index inclusion is unverified.\n\n", len(decisions), indexCell(decisions[0].AsOf))
	b.WriteString("| URL | Fetch | Generic index | Generic preview | Product differences |\n|---|---|---|---|---|\n")
	shown := 0
	// Keep query results in input order. Only prioritize exceptions when
	// building a report summary that omits some rows.
	bounded := len(decisions) > limit
	for _, review := range []bool{true, false} {
		for _, d := range decisions {
			if shown == limit || shown == len(decisions) {
				break
			}
			var differences []string
			for _, p := range d.Products {
				if p.Index != d.Index || previewLabel(p.Preview, p.MaxSnippet) != previewLabel(d.Preview, d.MaxSnippet) || p.ExpiresAt != d.ExpiresAt {
					differences = append(differences, p.Product+" "+p.Index+" / "+previewLabel(p.Preview, p.MaxSnippet))
				}
			}
			if bounded && (d.Index != "unrestricted" || d.Preview != "unrestricted" || len(differences) > 0 || len(d.Canonicals) > 1) != review {
				continue
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", indexCell(d.URL), indexCell(d.Crawl), indexCell(d.Index), indexCell(previewLabel(d.Preview, d.MaxSnippet)), indexCell(strings.Join(differences, ", ")))
			shown++
		}
	}
	if shown < len(decisions) {
		fmt.Fprintf(&b, "\nShowing %d of %d URLs. See report.json for the complete list.\n", shown, len(decisions))
	}
	b.WriteString("\n")
	return b.String()
}

func indexCell(s string) string {
	if s == "" {
		return "—"
	}
	return "`" + strings.NewReplacer("`", "%60", "|", "%7C", "\r", " ", "\n", " ", "<", "%3C", ">", "%3E").Replace(s) + "`"
}

func previewLabel(state string, limit *int) string {
	if limit != nil && *limit > 0 {
		return fmt.Sprintf("%s (%d characters)", state, *limit)
	}
	return state
}

var indexingTemplate = template.Must(template.New("indexing").Funcs(template.FuncMap{"preview": previewLabel}).Parse(`
<h2>Index and preview directives</h2>
<p class="muted">{{len .}} URLs · Observed declarations cannot establish actual search index inclusion. Expand a URL to see the evidence.</p>
<table style="overflow-wrap:anywhere">
<thead><tr><th>URL and evidence</th><th>Fetch</th><th>Generic index</th><th>Text preview</th></tr></thead>
<tbody>
{{range .}}
<tr><td><details>
<summary class="mono">{{.URL}}</summary>
<p class="muted">Evaluated {{.AsOf}} {{if .ExpiresAt}}· Expires {{.ExpiresAt}}{{end}}</p>
<ul class="ex-list">
{{range .Products}}<li>{{.Product}} · Index {{.Index}} · Preview {{preview .Preview .MaxSnippet}}{{if .ExpiresAt}} · Expires {{.ExpiresAt}}{{end}}</li>{{end}}
{{range .Directives}}<li>{{.Source}} #{{.Position}} · {{.Agent}} · <code>{{.Value}}</code>{{if .Error}} · {{.Error}}{{end}}</li>{{end}}
{{range .Canonicals}}<li>Canonical · {{.Source}} · <code>{{.Raw}}</code> {{if .Error}}· {{.Error}}{{else}}→ <code>{{.URL}}</code>{{end}}</li>{{end}}
{{range .Exclusions}}<li>data-nosnippet #{{.Ordinal}} · {{.Element}} · text bytes [{{.Start}}, {{.End}})</li>{{end}}
</ul></details></td><td>{{.Crawl}}</td><td>{{.Index}}</td><td>{{preview .Preview .MaxSnippet}}</td></tr>
{{end}}
</tbody></table>`))

// IndexingHTML returns only html/template output. URLs, invalid declarations
// and extracted values remain escaped text, never markup or clickable links.
func IndexingHTML(decisions []seo.IndexingDecision) template.HTML {
	if len(decisions) == 0 {
		return ""
	}
	var out strings.Builder
	if err := indexingTemplate.Execute(&out, decisions); err != nil {
		return "<p>Index and preview details are unavailable.</p>"
	}
	return template.HTML(out.String())
}
