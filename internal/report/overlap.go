package report

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// FilterOverlap matches either URL of each pair. Document and pair totals are
// always calculated over the full review, independently of the query limit.
func FilterOverlap(a *seo.OverlapAudit, urlContains string, limit int) (*seo.OverlapAudit, int) {
	if a == nil {
		return nil, 0
	}
	view := *a
	view.Pairs = []seo.OverlapPair{}
	needle := strings.ToLower(strings.TrimSpace(urlContains))
	n := 0
	for _, p := range a.Pairs {
		if !strings.Contains(strings.ToLower(p.Left.URL), needle) && !strings.Contains(strings.ToLower(p.Right.URL), needle) {
			continue
		}
		n++
		if limit <= 0 || len(view.Pairs) < limit {
			view.Pairs = append(view.Pairs, p)
		}
	}
	return &view, n
}

func overlapMeasure(p seo.OverlapPair) string {
	if p.Jaccard == nil {
		return "Exact main text"
	}
	return fmt.Sprintf("Near · %.1f%% · %d/%d shared", *p.Jaccard*100, p.Shared, p.Union)
}

func overlapReview(key string) string {
	switch key {
	case "check_intended_variant":
		return "Check whether this is an intended variant."
	case "compare_intents":
		return "Compare titles, headings and audience goals."
	default:
		return "Check why these pages share text."
	}
}

func OverlapMarkdown(a *seo.OverlapAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Content overlap\n\n%d of %d pages eligible · %d with distinctive text for similarity checks · exact pairs %d · near pairs %d.\n\n", a.Eligible, a.Pages, a.NearEligible, a.Exact, a.Near)
	if a.Incomplete {
		fmt.Fprintf(&b, "Incomplete sample · %s. Missing pairs remain unverified.\n\n", indexCell(strings.Join(a.Limitations, ", ")))
	}
	fmt.Fprintf(&b, "Near pairs require %.0f%% Jaccard similarity on distinct %d-token sequences after common template text is removed. Similarity alone cannot establish competing search intent.\n\n", a.Minimum*100, a.ShingleSize)
	pairs := a.Pairs[:min(25, len(a.Pairs))]
	for _, p := range pairs {
		fmt.Fprintf(&b, "- %s and %s · %s · %s", indexCell(p.Left.URL), indexCell(p.Right.URL), overlapMeasure(p), overlapReview(p.Review))
		if len(p.Considerations) > 0 {
			fmt.Fprintf(&b, " %s", indexCell(strings.Join(p.Considerations, ", ")))
		}
		b.WriteByte('\n')
	}
	if len(pairs) < a.Exact+a.Near {
		fmt.Fprintf(&b, "\nShowing %d of %d captured pairs. Totals refer to the complete review.\n", len(pairs), a.Exact+a.Near)
	}
	b.WriteByte('\n')
	return b.String()
}

var overlapTemplate = template.Must(template.New("overlap").Funcs(template.FuncMap{"join": strings.Join, "measure": overlapMeasure, "review": overlapReview, "total": func(a seo.OverlapAudit) int { return a.Exact + a.Near }, "percent": func(x float64) string { return fmt.Sprintf("%.0f%%", x*100) }}).Parse(`
{{define "doc"}}<bdi>{{.URL}}</bdi><br>{{.Language}}{{if .Family}} · <bdi>{{.Family}}</bdi>{{end}}{{if .NoIndex}} · noindex{{end}}
<details><summary>Page evidence</summary>
{{if .Title}}Title · <bdi>{{.Title}}</bdi><br>{{end}}{{if .Heading}}H1 · <bdi>{{.Heading}}</bdi><br>{{end}}
{{if .Canonical}}Canonical · <bdi>{{.Canonical}}</bdi><br>{{end}}
{{.Tokens}} tokens · {{.Retained}} retained sequences · {{.Removed}} removed<br>Text SHA-256 <code>{{.Hash}}</code>
</details>{{end}}
<h2>Content overlap</h2>
<p>{{.Eligible}} of {{.Pages}} pages eligible · {{.NearEligible}} with distinctive text for similarity checks · exact pairs {{.Exact}} · near pairs {{.Near}}.</p>
{{if .Incomplete}}<p><strong>Incomplete sample</strong> · {{join .Limitations ", "}}. Missing pairs remain unverified.</p>{{end}}
{{if .Skipped}}<details><summary>Excluded documents</summary><ul>{{range $reason,$n:=.Skipped}}<li>{{$reason}} · {{$n}}</li>{{end}}</ul></details>{{end}}
<p>Near pairs require {{percent .Minimum}} Jaccard similarity on distinct {{.ShingleSize}}-token sequences after common template text is removed. Review audience goals and intentional variants before changing either URL. Similarity alone cannot establish competing search intent.</p>
{{if .Pairs}}<table><thead><tr><th scope="col">First page</th><th scope="col">Second page</th><th scope="col">Evidence</th><th scope="col">Review</th></tr></thead><tbody>
{{range .Pairs}}<tr><td>{{template "doc" .Left}}</td><td>{{template "doc" .Right}}</td><td>{{measure .}}</td>
<td>{{review .Review}}{{if .Considerations}}<br>{{join .Considerations ", "}}{{end}}</td></tr>{{end}}
</tbody></table>{{end}}
{{if lt (len .Pairs) (total .)}}<p>Showing {{len .Pairs}} of {{total .}} captured pairs. See report JSON for the full review.</p>{{end}}`))

func OverlapHTML(a *seo.OverlapAudit) template.HTML {
	if a == nil {
		return ""
	}
	view := *a
	view.Pairs = view.Pairs[:min(25, len(view.Pairs))]
	var b strings.Builder
	if err := overlapTemplate.Execute(&b, view); err != nil {
		return "<p>Overlap evidence unavailable.</p>"
	}
	return template.HTML(b.String())
}
