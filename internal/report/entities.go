package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// FilterEntities counts all matches before limiting the query response.
func FilterEntities(audit *seo.EntityAudit, urlContains string, limit int) (*seo.EntityAudit, int) {
	if audit == nil {
		return nil, 0
	}
	result := &seo.EntityAudit{Version: audit.Version}
	needle := strings.ToLower(strings.TrimSpace(urlContains))
	for _, p := range audit.Pages {
		if !strings.Contains(strings.ToLower(p.URL), needle) {
			continue
		}
		result.Coverage.Add(p)
		if limit <= 0 || len(result.Pages) < limit {
			result.Pages = append(result.Pages, p)
		}
	}
	return result, result.Coverage.Pages
}

// Rank only presentation copies. The query and JSON contracts preserve source
// order, including the order of declarations within each document.
func entityPriority(f seo.EntityFinding) int {
	switch {
	case f.Code == "visible_conflict" && f.Visible != nil:
		return 0
	case f.Code == "unverified_field" || f.State == "unverified":
		return 3
	case f.Layer == "provider" || f.Layer == "owner" || f.Layer == "policy" || f.State == "invalid" || f.State == "review":
		return 1
	default:
		return 2
	}
}

type entityExample struct {
	URL string
	seo.EntityFinding
}

type entityView struct {
	Coverage        seo.EntityCoverage
	Examples        []entityExample
	Pages           []*seo.EntityPage
	OmittedFindings int
	OmittedPages    int
	OutsideQuery    int
}

// Walk bounded priority tiers in document order. Applying either cap before
// ranking would let an early page of unverified names hide a later conflict.
func entityReview(audit *seo.EntityAudit, maxPages, maxPerPage, maxFindings int) entityView {
	view := entityView{Coverage: audit.Coverage, OutsideQuery: max(0, audit.Coverage.Pages-len(audit.Pages))}
	shown := make(map[int]int)
	for rank := 0; rank <= 3; rank++ {
		for i := range audit.Pages {
			p := &audit.Pages[i]
			for _, f := range p.Findings {
				if entityPriority(f) != rank {
					continue
				}
				if len(view.Examples) >= maxFindings || shown[i] >= maxPerPage || shown[i] == 0 && len(view.Pages) >= maxPages {
					view.OmittedFindings++
					continue
				}
				if shown[i] == 0 {
					view.Pages = append(view.Pages, p)
				}
				shown[i]++
				view.Examples = append(view.Examples, entityExample{p.URL, f})
			}
		}
	}
	for i := range audit.Pages {
		p := &audit.Pages[i]
		if shown[i] > 0 || len(p.Findings) == 0 && len(p.Blocks) == 0 && len(p.Checks) == 0 && len(p.Nodes) == 0 && !p.Truncated {
			continue
		}
		if len(view.Pages) < maxPages {
			view.Pages = append(view.Pages, p)
		} else {
			view.OmittedPages++
		}
	}
	return view
}

func EntitiesMarkdown(audit *seo.EntityAudit) string {
	if audit == nil || audit.Coverage.Pages == 0 {
		return ""
	}
	var b strings.Builder
	c := audit.Coverage
	fmt.Fprintf(&b, "## Structured entities and visible facts\n\n%d of %d pages have typed JSON-LD · %d contain malformed scripts · %d need review · %d truncated\n\n", c.Typed, c.Pages, c.Invalid, c.Review, c.Truncated)
	fmt.Fprintf(&b, "Of the pages for review, %d have a conflicting passage and %d have only unverified fields. Missing corroboration alone cannot establish an error.\n\n", c.VisibleConflicts, c.UnverifiedOnly)
	fmt.Fprintf(&b, "Alternate markup checked on %d pages. Microdata found on %d. RDFa found on %d. Passage evidence available on %d pages. Review results do not affect scores or predict search display.\n\n", c.MarkupObserved, c.Microdata, c.RDFa, c.Visible)
	view := entityReview(audit, 20, 20, 20)
	for _, f := range view.Examples {
		fmt.Fprintf(&b, "- %s · %s · %s · %s · %s", indexCell(f.URL), indexCell(f.Layer), indexCell(f.Source), indexCell(f.Code), indexCell(f.Reason))
		if f.Field != "" {
			fmt.Fprintf(&b, " · %s", indexCell(f.Field))
		}
		if f.Value != "" {
			fmt.Fprintf(&b, " · %s", indexCell(f.Value))
		}
		if f.Visible != nil {
			fmt.Fprintf(&b, " · passage %d · %s", f.Visible.Passage, indexCell(f.Visible.Text))
		}
		b.WriteByte('\n')
	}
	if view.OmittedFindings > 0 {
		fmt.Fprintf(&b, "\nAdditional findings in JSON · %d\n", view.OmittedFindings)
	}
	if view.OutsideQuery > 0 {
		fmt.Fprintf(&b, "\nMatching pages beyond the query limit · %d\n", view.OutsideQuery)
	}
	b.WriteByte('\n')
	return b.String()
}

var entityTemplate = template.Must(template.New("entities").Funcs(template.FuncMap{"join": strings.Join}).Parse(`
<h2>Structured entities and visible facts</h2>
<p>{{.Coverage.Typed}} of {{.Coverage.Pages}} pages have typed JSON-LD · {{.Coverage.Invalid}} contain malformed scripts · {{.Coverage.Review}} need review · {{.Coverage.Truncated}} truncated.</p>
<p>Of the pages for review, {{.Coverage.VisibleConflicts}} have a conflicting passage and {{.Coverage.UnverifiedOnly}} have only unverified fields. Missing corroboration alone cannot establish an error.</p>
<p class="muted">Alternate markup checked on {{.Coverage.MarkupObserved}} pages. Microdata found on {{.Coverage.Microdata}}. RDFa found on {{.Coverage.RDFa}}. Inspect the full JSON for all sources. This review does not change health scores or guarantee search display.</p>
{{if .Examples}}<table style="overflow-wrap:anywhere"><thead><tr><th>Document</th><th>Review</th><th>Evidence</th></tr></thead><tbody>
{{range .Examples}}<tr><td><bdi>{{.URL}}</bdi></td><td>{{.Layer}} · <strong>{{.Code}}</strong> · {{.State}}</td>
<td><code>{{.Source}} {{.Field}} {{.Value}}</code>
{{with .Visible}}<p>Passage {{.Passage}} · {{.Text}}</p>{{end}}
<details><summary>Why review this?</summary>{{.Reason}}</details></td></tr>
{{end}}</tbody></table>{{end}}
{{if .OmittedFindings}}<p>Additional findings in JSON · {{.OmittedFindings}}</p>{{end}}
{{if .OmittedPages}}<p>Additional documents with entity evidence in JSON · {{.OmittedPages}}</p>{{end}}
{{if .OutsideQuery}}<p>Matching pages beyond the query limit · {{.OutsideQuery}}</p>{{end}}
{{if .Pages}}<details><summary>View declarations and profile checks for {{len .Pages}} documents</summary>
<table style="overflow-wrap:anywhere"><thead><tr><th>Document</th><th>Nodes and profiles</th></tr></thead><tbody>
{{range .Pages}}<tr><td><bdi>{{.URL}}</bdi><br>{{if .Truncated}}Incomplete scan{{end}}{{if not .PassagesObserved}}Passages unavailable{{end}}</td>
<td>{{len .Nodes}} nodes · {{len .Checks}} profile checks
{{range .Nodes}}<div>{{.Source}} · {{join .Types ", "}} · <code>{{.ID}}</code></div>{{end}}
{{range .Checks}}<div>{{.Layer}} · {{.Profile}} · {{.State}}</div>{{end}}</td></tr>{{end}}
</tbody></table></details>{{end}}`))

func EntitiesHTML(audit *seo.EntityAudit) template.HTML {
	if audit == nil || audit.Coverage.Pages == 0 {
		return ""
	}
	view := entityReview(audit, 30, 5, 150)
	var b strings.Builder
	if err := entityTemplate.Execute(&b, view); err != nil {
		return "<p>Entity review unavailable.</p>"
	}
	return template.HTML(b.String())
}
