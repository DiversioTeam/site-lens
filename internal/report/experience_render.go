package report

import (
	"bytes"
	"fmt"
	"html/template"
	"strconv"
	"strings"
)

type experienceTable struct {
	Title, Method string
	Header        []string
	Rows          [][]string
}

func metric(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*v, 'g', 6, 64)
}

func experienceTables(s *ExperienceSummary) []experienceTable {
	field := experienceTable{Title: "Field observations", Method: "75th percentile by device. Origin fallback describes a different population from a single URL.", Header: []string{"URL and scope", "Device and dates", "Sample", "LCP ms / INP ms / CLS", "Field result"}}
	for _, r := range s.Field {
		scope := r.URL + " · " + r.Scope
		if r.FallbackFor != "" {
			scope += " fallback for " + r.FallbackFor
		}
		count := "count unknown"
		if r.SampleCount != nil {
			count = strconv.FormatInt(*r.SampleCount, 10) + " samples"
		}
		field.Rows = append(field.Rows, []string{scope, r.FormFactor + " · " + r.Start + " to " + r.End, r.Source + " · " + r.Availability + " · " + count, metric(r.LCP) + " / " + metric(r.INP) + " / " + metric(r.CLS), r.Result + " " + strings.Join(r.Exceeded, ", ")})
	}
	lab := experienceTable{Title: "Lighthouse lab budgets", Method: "Median of repeated lab runs. Total blocking time (TBT) is a lab diagnostic. It cannot establish field INP.", Header: []string{"Template and URL", "Sample", "Median LCP ms / TBT ms / CLS", "Budgets", "Result and diagnostics"}}
	resources := experienceTable{Title: "Lab resource examples", Method: "Peak transfer bytes across trials. Check the trace before attributing a regression to an individual file.", Header: []string{"Template", "Resource", "Type", "Bytes"}}
	for _, r := range s.Lab {
		for _, asset := range r.Resources {
			resources.Rows = append(resources.Rows, []string{r.Template, asset.URL, asset.Kind, strconv.FormatInt(asset.MaxBytes, 10)})
		}
		result := strings.TrimSpace(r.Result + " " + strings.Join(r.Exceeded, ", "))
		if len(r.Diagnostics) > 0 {
			result += " · " + strings.Join(r.Diagnostics, ", ")
		}
		lab.Rows = append(lab.Rows, []string{r.Template + " · " + r.URL, fmt.Sprintf("%d × %s · Lighthouse %s", len(r.Runs), r.FormFactor, r.Engine),
			metric(r.Median.LCP) + " / " + metric(r.Median.TBT) + " / " + metric(r.Median.CLS),
			metric(r.Budgets.LCP) + " / " + metric(r.Budgets.TBT) + " / " + metric(r.Budgets.CLS),
			result})
	}
	scans := experienceTable{Title: "Automated accessibility", Method: "One axe-core scan per recorded page state. Automated checks alone cannot establish WCAG 2.2 conformance.", Header: []string{"Scan", "Page and state", "axe-core", "Passed rules", "Violating nodes", "Nodes to review"}}
	for i, r := range s.Scans {
		scans.Rows = append(scans.Rows, []string{strconv.Itoa(i), r.URL + " · " + r.State, r.Version, strconv.Itoa(r.PassedRules), strconv.Itoa(r.Violations), strconv.Itoa(r.NeedsReview)})
	}
	components := experienceTable{Title: "Component findings", Method: "Repeated selector fingerprints are grouped by rule, result, severity and engine version. Confirm suspected shared causes manually.", Header: []string{"Rule", "WCAG 2.2", "Fingerprint", "Result and impact", "Nodes", "Scans"}}
	for _, c := range s.Components {
		components.Rows = append(components.Rows, []string{c.Rule, strings.Join(c.Criteria, ", "), c.Component, c.Result + " · " + c.Impact, strconv.Itoa(c.Nodes), fmt.Sprint(c.ScanIndexes)})
	}
	manual := experienceTable{Title: "Human checks", Method: "Only imported assessments appear here. Untested tasks remain unknown.", Header: []string{"Page and state", "Check", "Result", "Recorded"}}
	for _, r := range s.Manual {
		manual.Rows = append(manual.Rows, []string{r.URL + " · " + r.State, r.Check, r.Result, r.CollectedAt})
	}
	checklist := experienceTable{Title: "Manual review checklist", Method: "Repeat these tasks for important journeys and interactive states.", Header: []string{"Check", "WCAG 2.2", "Action"}}
	for _, r := range s.Checklist {
		checklist.Rows = append(checklist.Rows, []string{r.Check, r.Criteria, r.Action})
	}
	return []experienceTable{field, lab, resources, scans, components, manual, checklist}
}

func ExperienceMarkdown(s *ExperienceSummary) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Experience and accessibility evidence\n\n")
	for _, t := range experienceTables(s) {
		fmt.Fprintf(&b, "### %s (%d)\n\n%s\n\n", t.Title, len(t.Rows), t.Method)
		if len(t.Rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "| %s |\n|%s\n", strings.Join(t.Header, " | "), strings.Repeat("---|", len(t.Header)))
		for _, row := range t.Rows {
			for _, cell := range row {
				fmt.Fprintf(&b, "| %s ", indexCell(strings.TrimSpace(cell)))
			}
			b.WriteString("|\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

var experienceTemplate = template.Must(template.New("experience").Parse(`<h2>Experience and accessibility evidence</h2>
{{range .}}<h3>{{.Title}} ({{len .Rows}})</h3><p>{{.Method}}</p>
{{if .Rows}}<div style="overflow:auto"><table style="overflow-wrap:anywhere"><thead><tr>{{range .Header}}<th scope="col">{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{end}}</tbody></table></div>{{end}}{{end}}`))

// ExperienceHTML exposes only escaped, locally rendered template output.
func ExperienceHTML(s *ExperienceSummary) template.HTML {
	if s == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := experienceTemplate.Execute(&buf, experienceTables(s)); err != nil {
		return "<p>Experience summary unavailable.</p>"
	}
	return template.HTML(buf.String())
}
