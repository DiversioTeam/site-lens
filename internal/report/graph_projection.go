package report

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// GraphProjection is an offline hypothesis. Its paths are kept outside the
// saved graph and outside ReportData, which contains actual crawl evidence.
type GraphProjection struct {
	Version            int                `json:"version"`
	Kind               string             `json:"kind"`
	RunID              int64              `json:"run_id"`
	Root               string             `json:"root"`
	PreviewOrigin      string             `json:"preview_origin"`
	PublicOrigin       string             `json:"public_origin"`
	Pages              int                `json:"documents"`
	MappedPairs        int                `json:"mapped_pairs"`
	AddedPairs         int                `json:"added_pairs"`
	UnobservedTargets  int                `json:"unobserved_public_targets"`
	UnobservedExamples []string           `json:"unobserved_public_examples,omitempty"`
	ExcludedSensitive  int                `json:"excluded_sensitive_links,omitempty"`
	Incomplete         bool               `json:"incomplete_sample"`
	Limitations        []string           `json:"limitations,omitempty"`
	Observed           ProjectionCoverage `json:"observed"`
	Projected          ProjectionCoverage `json:"projected"`
	NewlyReachable     int                `json:"newly_reachable"`
	Shorter            int                `json:"shorter_paths"`
	Rows               []ProjectionPage   `json:"routes"`
	Requested          string             `json:"requested,omitempty"`
	Steps              []ProjectionStep   `json:"projected_steps,omitempty"`
}

type ProjectionCoverage struct {
	Reachable   int                `json:"reachable"`
	WithoutPath int                `json:"without_path"`
	Edges       int                `json:"distinct_edges"`
	Depth       map[int]int        `json:"click_depth"`
	Sitemap     *ProjectionSitemap `json:"sitemap"`
}

type ProjectionSitemap struct {
	Listed     int `json:"listed_documents"`
	Reachable  int `json:"reachable"`
	PublicOnly int `json:"listed_by_public_url_only"`
}

type ProjectionPage struct {
	URL    string          `json:"url"`
	Listed bool            `json:"sitemap_listed"`
	Change string          `json:"change"`
	Before *int            `json:"observed_clicks"`
	After  *int            `json:"projected_clicks"`
	Via    *ProjectionStep `json:"projected_via,omitempty"`
}

// OriginalTarget is the recorded anchor destination. Destination is the
// document reached by this step in the explicitly projected graph.
type ProjectionStep struct {
	Kind           string `json:"kind"`
	Source         string `json:"source"`
	OriginalTarget string `json:"original_target"`
	Destination    string `json:"destination"`
	Placement      string `json:"placement"`
	Anchor         string `json:"anchor,omitempty"`
}

func projectionDepth(d map[int]int) string {
	var values []string
	for _, depth := range slices.Sorted(maps.Keys(d)) {
		values = append(values, fmt.Sprintf("%d clicks · %d", depth, d[depth]))
	}
	return strings.Join(values, ", ")
}

func projectionStep(v *ProjectionStep) string {
	if v == nil {
		return "—"
	}
	s := v.Kind + " · " + indexCell(v.Source) + " → " + indexCell(v.OriginalTarget)
	if v.OriginalTarget != v.Destination {
		s += " → " + indexCell(v.Destination)
	}
	return s + " · " + indexCell(v.Placement) + " · " + indexCell(v.Anchor)
}

func ProjectionMarkdown(p *GraphProjection) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Hypothetical preview projection · run %d\n\nRoot %s · mapped origin %s → %s. The saved graph is unchanged. No public URLs were fetched or verified.\n\n", p.RunID, indexCell(p.Root), indexCell(p.PublicOrigin), indexCell(p.PreviewOrigin))
	fmt.Fprintf(&b, "%d observed HTML documents · %d distinct mapped pairs · %d additional edges · %d unobserved public targets · %d excluded sensitive links.\n\n", p.Pages, p.MappedPairs, p.AddedPairs, p.UnobservedTargets, p.ExcludedSensitive)
	fmt.Fprintf(&b, "| Measure | Observed | Projected |\n|---|---|---|\n| Reachable | %d | %d |\n| Without a path | %d | %d |\n| Click depth | %s | %s |\n", p.Observed.Reachable, p.Projected.Reachable, p.Observed.WithoutPath, p.Projected.WithoutPath, projectionDepth(p.Observed.Depth), projectionDepth(p.Projected.Depth))
	if a, c := p.Observed.Sitemap, p.Projected.Sitemap; a != nil && c != nil {
		fmt.Fprintf(&b, "| Reachable sitemap documents | %d of %d | %d of %d |\n\n%d listed documents matched only through the declared public origin.\n", a.Reachable, a.Listed, c.Reachable, c.Listed, c.PublicOnly)
	} else {
		b.WriteString("| Sitemap evidence | Unavailable | Unavailable |\n")
	}
	fmt.Fprintf(&b, "\n%d newly reachable · %d shorter paths.\n\n", p.NewlyReachable, p.Shorter)
	if p.Incomplete {
		fmt.Fprintf(&b, "Incomplete sample · %s. Missing paths cannot establish orphans.\n\n", indexCell(strings.Join(p.Limitations, ", ")))
	}
	for _, u := range p.UnobservedExamples {
		fmt.Fprintf(&b, "- Unobserved public target %s\n", indexCell(u))
	}
	if p.Requested != "" {
		fmt.Fprintf(&b, "\n### Projected path to %s\n\n", indexCell(p.Requested))
		if len(p.Rows) == 0 {
			b.WriteString("No matching saved HTML document.\n")
		}
		for i := range p.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, projectionStep(&p.Steps[i]))
		}
	}
	if len(p.Rows) > 0 {
		b.WriteString("\n| Saved document | Change | Observed clicks | Projected clicks | Projected last link |\n|---|---|---:|---:|---|\n")
		clicks := func(n *int) string {
			if n == nil {
				return "No path"
			}
			return fmt.Sprint(*n)
		}
		for _, row := range p.Rows {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", indexCell(row.URL), row.Change, clicks(row.Before), clicks(row.After), projectionStep(row.Via))
		}
	}
	return b.String()
}
