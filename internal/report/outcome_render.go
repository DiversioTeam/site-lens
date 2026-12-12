package report

import (
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const outcomeMethod = "Each matched URL pair contributes one change for the treatment page minus the change for its control. The average weights pairs equally. Counts are per page and rate changes are percentage points. No result proves that a release caused a change."
const outcomeInterval = "95% Student intervals use variation across matched pairs. At least five pairs with nonzero variation are required. Shared trends or audiences can invalidate independence. Intervals describe complete pairs for one metric at a time without multiple-testing adjustment. The two windows alone cannot test prior parallel trends."

type outcomeTable struct {
	Name, Note string
	Columns    []string
	Rows       [][]string
	Total      int
}

func (t *outcomeTable) add(values ...string) {
	t.Total++
	if len(t.Rows) < 80 {
		t.Rows = append(t.Rows, values)
	}
}
func cleanOutcome(s string) string { return strings.ReplaceAll(s, "_", " ") }
func outcomeNumber(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}
func displayEstimate(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*v, 'f', 3, 64)
}
func observedCount(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return strconv.FormatInt(*n, 10)
}

func rawMeasure(r OutcomeRow) string {
	if x := r.Local; x != nil {
		units := map[string]string{"delivery": "requests", "mentions": "reviewed answers", "qualified": "sessions", "branding": "impressions"}
		return observedCount(x.Count) + " of " + observedCount(x.Denominator) + " " + units[x.Kind]
	}
	x := r.Provider
	if x == nil {
		return "unknown"
	}
	if v := x.Inspection; v != nil {
		return fmt.Sprintf("%s · %s · last crawl %s · selected canonical %s", v.Verdict, v.CoverageState, emptyOutcome(v.LastCrawlTime), emptyOutcome(v.GoogleCanonical))
	}
	switch r.Source {
	case "gsc":
		return fmt.Sprintf("%s clicks · %s impressions · CTR fraction %s · average position %s", observedCount(x.Clicks), observedCount(x.Impressions), outcomeNumber(x.CTR), outcomeNumber(x.Position))
	case "bing":
		return observedCount(x.Citations) + " citations · share fraction " + outcomeNumber(x.CitationShare) + " · average pages " + outcomeNumber(x.AvgCitedPages)
	case "web":
		return observedCount(x.Sessions) + " sessions · " + observedCount(x.ActiveUsers) + " active users · " + observedCount(x.Views) + " views · " + outcomeNumber(x.KeyEvents) + " key events"
	}
	return "unknown"
}

func emptyOutcome(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
func describeRoute(r RouteEvidence) string {
	if r.RunID == 0 {
		return r.URL + " · no crawl selected"
	}
	status := "unknown"
	if r.HTTP != nil {
		status = fmt.Sprint(*r.HTTP)
	}
	parts := []string{r.URL, fmt.Sprintf("run %d · %s", r.RunID, r.ObservedAt), r.Disposition + " · HTTP " + status, "index directive " + r.Index}
	if r.Final != "" && r.Final != r.URL {
		parts = append(parts, "destination "+r.Final)
	}
	if r.Ambiguous {
		parts = append(parts, "ambiguous mapping")
	}
	if len(r.Permission) == 0 {
		parts = append(parts, "provider access unobserved")
	} else {
		parts = append(parts, "policy "+r.PolicyVersion)
		for _, key := range slices.Sorted(maps.Keys(r.Permission)) {
			parts = append(parts, key+" "+r.Permission[key])
		}
	}
	return strings.Join(parts, " · ")
}

func outcomeTables(a *OutcomeAudit) []outcomeTable {
	est := outcomeTable{Name: "Matched changes", Note: outcomeMethod, Columns: []string{"Series and slice", "Metric and denominator", "Pairs used", "Treatment mean", "Control mean", "Adjusted change", "95% interval and limits"}}
	for _, matched := range []bool{true, false} {
		for _, e := range a.Estimates {
			if (e.Matched > 0) != matched {
				continue
			}
			if len(est.Rows) >= 80 {
				est.Total++
				continue
			}
			ci := "unavailable"
			if e.Interval != nil {
				ci = fmt.Sprintf("%.3f to %.3f", e.Interval[0], e.Interval[1])
			}
			if len(e.Warnings) > 0 {
				ci += " · " + cleanOutcome(strings.Join(e.Warnings, ", "))
			}
			est.add(strings.Join([]string{e.Series, e.Source, e.Scope, e.Grain, e.Slice}, " "), cleanOutcome(e.Metric)+" · "+e.Unit+" · denominator "+e.Denominator,
				fmt.Sprintf("%d of %d", e.Matched, e.Total), displayEstimate(e.TreatmentBefore)+" → "+displayEstimate(e.TreatmentAfter), displayEstimate(e.ControlBefore)+" → "+displayEstimate(e.ControlAfter), displayEstimate(e.Delta), ci)
		}
	}
	sets := outcomeTable{Name: "Selected provider sets", Note: "Each reference pins a specific revision. Totals, subsets and filters stay separate.", Columns: []string{"Series", "Source and property", "Dimensions", "Inclusive dates", "Revision and retrieval", "Coverage"}}
	for _, s := range a.Sets {
		w := s.Window
		dims := []string{w.Scope, w.Type, w.Grain, w.Aggregation}
		for _, k := range slices.Sorted(maps.Keys(w.Filters)) {
			dims = append(dims, k+"="+w.Filters[k])
		}
		sets.add(fmt.Sprintf("%s · %s #%d", s.Label, s.Period, s.ID), w.Source+" · "+w.PropertyID, strings.Join(dims, " "), w.PeriodStart+" to "+w.PeriodEnd+" · "+w.Timezone, fmt.Sprintf("%d · %s", s.Revision, s.RetrievedAt), fmt.Sprintf("%s · %d rows %s", s.Completeness, s.Records, cleanOutcome(strings.Join(s.Warnings, ", "))))
	}
	facts := outcomeTable{Name: "Recorded observations", Note: "Only mapped, eligible observations can enter an estimate. A missing row is unmeasured. Local aggregates use the plan’s dates and timezone.", Columns: []string{"Stage and source", "Period and grain", "Pair and page", "Raw measurement", "Evidence", "Eligibility"}}
	for _, r := range a.Rows {
		if len(facts.Rows) >= 80 {
			facts.Total++
			continue
		}
		evidence := fmt.Sprintf("%s · set #%d", r.Series, r.StoredID)
		if x := r.Local; x != nil {
			evidence = x.Evidence + " · " + x.RetrievedAt + " · " + x.Completeness + " " + x.Verification
		}
		page := r.Page
		if r.Provider != nil && r.Provider.Query != "" {
			page = r.Provider.Query
		}
		facts.add(cleanOutcome(r.Stage)+" · "+r.Source+" · "+r.Scope+" "+r.Slice, r.Period+" · "+r.Grain, strings.TrimSpace(r.Pair+" "+r.Arm+" "+page), rawMeasure(r), evidence, cleanOutcome(r.State+" "+strings.Join(r.Reasons, ", ")))
	}
	routes := outcomeTable{Name: "Crawl evidence", Note: "The saved crawl describes response status and simulated permission. Verified delivery and indexed copies need independent observations.", Columns: []string{"Pair and arm", "Before", "After"}}
	for _, r := range a.Routes {
		if len(routes.Rows) >= 80 {
			routes.Total++
			continue
		}
		arm := r.Pair + " · " + r.Arm
		if r.Moved {
			arm += " · moved"
		}
		routes.add(arm, describeRoute(r.Before), describeRoute(r.After))
	}
	return []outcomeTable{est, sets, facts, routes}
}

func outcomeMeta(a *OutcomeAudit) string {
	return fmt.Sprintf("Run %d · release %s on %s · %s to %s compared with %s to %s · %s · %s · as of %s · windows comparable %t", a.RunID, a.Revision, a.ReleaseDate, a.Before.Start, a.Before.End, a.After.Start, a.After.End, a.Timezone, a.Mapping, emptyOutcome(a.AsOf), a.Comparable)
}
func outcomeCounts(a *OutcomeAudit) string {
	return fmt.Sprintf("%d mapped · %d ineligible · %d ambiguous · %d unmatched · %d context only", a.Counts["mapped"], a.Counts["ineligible"], a.Counts["ambiguous"], a.Counts["unmatched"], a.Counts["context_only"])
}

func OutcomesMarkdown(a *OutcomeAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Release outcomes\n\n%s\n\n%s\n\n", indexCell(outcomeMeta(a)), outcomeCounts(a))
	if len(a.Warnings) > 0 {
		fmt.Fprintf(&b, "Review limits · %s\n\n", indexCell(cleanOutcome(strings.Join(a.Warnings, ", "))))
	}
	for _, t := range outcomeTables(a) {
		fmt.Fprintf(&b, "### %s (%d)\n\n%s\n\n", t.Name, t.Total, t.Note)
		if t.Total == 0 {
			b.WriteString("No observations available.\n\n")
			continue
		}
		fmt.Fprintf(&b, "| %s |\n|%s\n", strings.Join(t.Columns, " | "), strings.Repeat("---|", len(t.Columns)))
		for _, r := range t.Rows {
			for _, cell := range r {
				fmt.Fprintf(&b, "| %s ", indexCell(cell))
			}
			b.WriteString("|\n")
		}
		b.WriteString("\n")
		if t.Total > len(t.Rows) {
			fmt.Fprintf(&b, "Rows shown · %d of %d. See JSON for the full selection.\n\n", len(t.Rows), t.Total)
		}
	}
	fmt.Fprintf(&b, "%s\n\nPlan SHA-256 %s\n", outcomeInterval, indexCell(a.PlanHash))
	return b.String()
}

var outcomesTmpl = template.Must(template.New("outcomes").Parse(`
<h2>Release outcomes</h2>
<p>{{.Meta}}</p><p><strong>{{.Counts}}</strong></p>
{{if .Warnings}}<p class="notice">Review limits · {{.Warnings}}</p>{{end}}
{{range .Tables}}<h3>{{.Name}} ({{.Total}})</h3><p>{{.Note}}</p>
{{if .Rows}}<div style="overflow:auto"><table><thead><tr>{{range .Columns}}<th scope="col">{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Rows}}<tr>{{range .}}<td><bdi>{{.}}</bdi></td>{{end}}</tr>{{end}}</tbody></table></div>
{{if gt .Total (len .Rows)}}<p>Showing {{len .Rows}} of {{.Total}} rows. See JSON for the full selection.</p>{{end}}
{{else}}<p>No observations available.</p>{{end}}{{end}}
<p>{{.Interval}}</p><p>Plan SHA-256 <code>{{.Hash}}</code></p>`))

func OutcomesHTML(a *OutcomeAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	data := struct {
		Meta, Counts, Warnings, Interval, Hash string
		Tables                                 []outcomeTable
	}{outcomeMeta(a), outcomeCounts(a), cleanOutcome(strings.Join(a.Warnings, ", ")), outcomeInterval, a.PlanHash, outcomeTables(a)}
	if err := outcomesTmpl.Execute(&b, data); err != nil {
		return "<p>Outcome review unavailable.</p>"
	}
	return template.HTML(b.String())
}
