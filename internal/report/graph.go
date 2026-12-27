package report

import (
	"cmp"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// FilterGraph keeps the original graph metrics. A subset of documents cannot
// independently establish reachability, inbound counts or bottlenecks.
func FilterGraph(a *seo.GraphAudit, urlContains string, limit int) (*seo.GraphAudit, int) {
	if a == nil {
		return nil, 0
	}
	view := *a
	view.Rows = []seo.GraphPage{}
	view.Clusters = nil
	matched := 0
	selected := map[int]bool{}
	needle := strings.ToLower(strings.TrimSpace(urlContains))
	for _, row := range a.Rows {
		if !strings.Contains(strings.ToLower(row.URL), needle) {
			continue
		}
		matched++
		if limit <= 0 || len(view.Rows) < limit {
			view.Rows = append(view.Rows, row)
			selected[row.Cluster] = true
		}
	}
	for _, c := range a.Clusters {
		if selected[c.ID] {
			view.Clusters = append(view.Clusters, c)
		}
	}
	return &view, matched
}

func leadsTo(via seo.GraphAnchor, dest *seo.GraphPage) bool {
	secure := normalize.SecureKey(via.Source, via.Target)
	return via.Target == dest.URL || slices.Contains(dest.Aliases, via.Target) || secure != "" && (secure == dest.URL || slices.Contains(dest.Aliases, secure))
}

// GraphPath reconstructs a single shortest path from stored predecessor
// links. A chosen redirect alias resolves to the page the crawl actually saw.
func GraphPath(a *seo.GraphAudit, destination string) (*seo.GraphPath, error) {
	if a == nil {
		return nil, fmt.Errorf("no navigation evidence for this run")
	}
	u, err := url.Parse(destination)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("destination must be an absolute HTTP(S) URL without credentials")
	}
	key, err := normalize.Normalize(destination)
	if err != nil {
		return nil, fmt.Errorf("invalid graph destination")
	}
	result := &seo.GraphPath{Seed: a.Seed, Root: a.Root, Requested: key, Status: "destination_unobserved", Incomplete: a.Incomplete}
	byURL := make(map[string]*seo.GraphPage, len(a.Rows))
	var dest *seo.GraphPage
	for i := range a.Rows {
		row := &a.Rows[i]
		byURL[row.URL] = row
		if row.URL == key || slices.Contains(row.Aliases, key) {
			dest = row
		}
	}
	if dest == nil {
		return result, nil
	}
	result.Destination = dest.URL
	if dest.Distance == nil {
		result.Status = "no_path_observed"
		if a.Root == "" {
			result.Status = "seed_unobserved"
		}
		return result, nil
	}
	result.Distance = dest.Distance
	result.Status = "observed"
	for dest.URL != a.Root {
		via := dest.Predecessor
		if via == nil || dest.Distance == nil || len(result.Steps) >= len(a.Rows) {
			return nil, fmt.Errorf("inconsistent navigation path")
		}
		prev := byURL[via.Source]
		if prev == nil || prev.Distance == nil || *prev.Distance+1 != *dest.Distance || !leadsTo(*via, dest) {
			return nil, fmt.Errorf("incomplete navigation evidence")
		}
		result.Steps = append(result.Steps, seo.GraphStep{GraphAnchor: *via, Destination: dest.URL})
		dest = prev
	}
	if *result.Distance != len(result.Steps) {
		return nil, fmt.Errorf("inconsistent navigation distance")
	}
	slices.Reverse(result.Steps)
	return result, nil
}

func GraphPathMarkdown(p *seo.GraphPath) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Shortest observed path\n\nSeed %s · Requested %s · %s\n\n", indexCell(p.Seed), indexCell(p.Requested), indexCell(p.Status))
	if p.Incomplete {
		b.WriteString("The sample is incomplete. Other paths may exist.\n\n")
	}
	if p.Distance != nil {
		fmt.Fprintf(&b, "From %s to %s · clicks %d.\n\n", indexCell(p.Root), indexCell(p.Destination), *p.Distance)
		for n, step := range p.Steps {
			fmt.Fprintf(&b, "%d. %s · %s · %s → %s", n+1, indexCell(step.Source), indexCell(step.Placement), indexCell(step.Text), indexCell(step.Target))
			if step.Destination != step.Target {
				how := "redirects to"
				switch secure := normalize.SecureKey(step.Source, step.Target); secure {
				case "":
				case step.Destination:
					how = "read at"
				default:
					how = "read at " + indexCell(secure) + ", which redirects to"
				}
				fmt.Fprintf(&b, " · %s %s", how, indexCell(step.Destination))
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func graphClicks(row seo.GraphPage) string {
	if row.Distance == nil {
		return "Unknown"
	}
	return fmt.Sprint(*row.Distance)
}

type graphEntry struct {
	Cluster int
	URL     string
}

func graphEntries(clusters []seo.GraphCluster) []graphEntry {
	var entries []graphEntry
	for _, c := range clusters {
		for _, raw := range c.EntryURLs {
			entries = append(entries, graphEntry{c.ID, raw})
			if len(entries) == 20 {
				return entries
			}
		}
	}
	return entries
}

func graphRows(a *seo.GraphAudit, limit int) []seo.GraphPage {
	// Keep JSON and the underlying evidence in URL order. Present no-path
	// reviews, mandatory intermediaries and broken links before controls.
	out := make([]seo.GraphPage, 0, min(limit, len(a.Rows)))
	for tier := 0; tier <= 3 && len(out) < limit; tier++ {
		for _, row := range a.Rows {
			rank := 3
			switch {
			case row.Distance == nil && (row.Inventory || row.Manifest):
				rank = 0
			case row.Distance == nil:
				rank = 1
			case row.RequiredBy > 0 || row.Broken > 0 || row.CanonicalState == "broken":
				rank = 2
			}
			if rank == tier {
				out = append(out, row)
			}
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

func GraphMarkdown(a *seo.GraphAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Internal navigation graph\n\nRoot %s · %d of %d documents reachable · %d without observed paths · bottlenecks %d · distinct links %d.\n\n", indexCell(a.Root), a.Reachable, a.Pages, a.Unreachable, a.Bottlenecks, a.Edges)
	if a.Incomplete {
		fmt.Fprintf(&b, "Incomplete sample · %s. Unseen paths may change these counts.\n\n", indexCell(strings.Join(a.Limitations, ", ")))
	}
	if a.Root != "" && a.MinimumLinks > 0 {
		fmt.Fprintf(&b, "Minimum extra links in the full observed graph · %d. Each source component needs one entry from a reachable page. These examples illustrate reachability only. Verify intent before proposing changes.\n\n", a.MinimumLinks)
		for _, e := range graphEntries(a.Clusters) {
			fmt.Fprintf(&b, "- Cluster %d · %s\n", e.Cluster, indexCell(e.URL))
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Anchor evidence %s. Required by counts other pages whose every observed route passes through this page.\n\n", indexCell(a.AnchorCoverage))
	rows := graphRows(a, 40)
	if len(rows) > 0 {
		b.WriteString("| Document | Clicks | Referrers | Required by | Evidence |\n|---|---:|---:|---:|---|\n")
		for _, row := range rows {
			reasons := []string{row.State}
			if row.Cluster != 0 {
				reasons = append(reasons, fmt.Sprintf("cluster %d", row.Cluster))
			}
			if row.Inventory {
				reasons = append(reasons, cmp.Or(row.Family, "inventory"))
			}
			if row.Manifest {
				reasons = append(reasons, "manifest")
			}
			if row.CanonicalState != "" && row.CanonicalState != "self" {
				reasons = append(reasons, "canonical "+row.CanonicalState)
			}
			if row.NoIndex {
				reasons = append(reasons, "noindex")
			}
			if row.Broken > 0 {
				reasons = append(reasons, fmt.Sprintf("%d broken", row.Broken))
			}
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %s |\n", indexCell(row.URL), graphClicks(row), row.Inbound, row.RequiredBy, indexCell(strings.Join(reasons, ", ")))
		}
	}
	if len(rows) < a.Pages {
		fmt.Fprintf(&b, "\nShowing %d of %d documents. Totals cover the whole captured graph.\n", len(rows), a.Pages)
	}
	b.WriteByte('\n')
	return b.String()
}

var graphTemplate = template.Must(template.New("graph").Funcs(template.FuncMap{"join": strings.Join, "clicks": graphClicks, "entries": graphEntries}).Parse(`
<h2>Internal navigation graph</h2>
<p>{{.Reachable}} of {{.Pages}} documents reachable · {{.Unreachable}} without observed paths · bottlenecks {{.Bottlenecks}} · distinct links {{.Edges}}.</p>
<p>Root <bdi>{{if .Root}}{{.Root}}{{else}}unobserved{{end}}</bdi> · Anchor evidence {{.AnchorCoverage}}. A link to a successful redirect takes one click. Canonical hints and sitemap entries add no clicks.</p>
{{if .Incomplete}}<p><strong>Incomplete sample</strong> · {{join .Limitations ", "}}. Unseen paths may change these counts.</p>{{end}}
{{if and .Root .MinimumLinks}}<p><strong>Minimum extra links in the full observed graph · {{.MinimumLinks}}</strong>. Each source component needs one entry from a reachable page. These examples illustrate reachability only. Verify intent before proposing changes.</p>
{{with entries .Clusters}}<details><summary>Example entry pages (up to 20)</summary><ul>{{range .}}<li>Cluster {{.Cluster}} · <bdi>{{.URL}}</bdi></li>{{end}}</ul></details>{{end}}{{end}}
<p>Required by counts other pages whose every observed path passes through this page. Check for useful alternative routes and verify the intended destination before changing navigation.</p>
{{if .Rows}}<table><thead><tr><th scope="col">Page and evidence</th><th scope="col">Path from root</th><th scope="col">Referrers</th><th scope="col">Required by</th><th scope="col">Destinations</th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td><bdi>{{.URL}}</bdi>{{if .Language}} · <bdi>{{.Language}}</bdi>{{end}}{{if .Inventory}}<br>Inventory <bdi>{{.Family}}</bdi>{{end}}{{if .Manifest}} · manifest{{end}}{{if .NoIndex}} · noindex{{end}}
{{if .CanonicalState}}<br>Canonical {{.CanonicalState}} {{if ne .CanonicalState "self"}}<bdi>{{.Canonical}}</bdi>{{end}}{{end}}
{{if .Examples}}<details><summary>Anchor examples ({{len .Examples}} of {{.Anchors}})</summary>{{range .Examples}}<p><bdi>{{.Source}}</bdi> → <bdi>{{.Target}}</bdi><br>{{.Placement}}{{if .Position}} #{{.Position}}{{end}} · <bdi>{{if .Text}}{{.Text}}{{else}}No text{{end}}</bdi></p>{{end}}</details>{{end}}</td>
<td>{{clicks .}} · {{.State}}{{if .Cluster}} · cluster {{.Cluster}}{{end}}{{with .Predecessor}}<br>Via <bdi>{{.Source}}</bdi>{{end}}</td>
<td>{{.Inbound}}</td><td>{{.RequiredBy}}</td><td>{{.Outbound}} observed{{if .Broken}} · {{.Broken}} broken{{end}}{{if .Unobserved}} · {{.Unobserved}} unobserved{{end}}</td>
</tr>{{end}}</tbody></table>{{end}}
{{if lt (len .Rows) .Pages}}<p>Showing {{len .Rows}} of {{.Pages}} documents. See the complete report JSON for all rows and cluster membership.</p>{{end}}`))

func GraphHTML(a *seo.GraphAudit) template.HTML {
	if a == nil {
		return ""
	}
	view := *a
	view.Rows = graphRows(a, 40)
	var b strings.Builder
	if err := graphTemplate.Execute(&b, view); err != nil {
		return "<p>Navigation evidence unavailable.</p>"
	}
	return template.HTML(b.String())
}
