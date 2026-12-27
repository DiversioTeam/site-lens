package adapter

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type projectionEdge struct{ source, target string }

var projectionPlaceholder = regexp.MustCompile(`(?i)redacted-[0-9a-f]{32}`)

// Replace only the exact authority. Keep the complete escaped request target,
// including repeated slashes, trailing slash, query spelling and key order.
func projectedURL(raw, public, preview string) string {
	if !strings.HasPrefix(raw, public+"/") || strings.Contains(raw, "#") || projectionPlaceholder.MatchString(raw) || normalize.RedactURL(raw) != raw {
		return ""
	}
	return preview + raw[len(public):]
}

// A sitemap records membership only. Keep one stable cohort for both walks.
// Public-origin entries can label a saved page but cannot create a link.
func projectionSitemap(d *seo.Discovery, preview, public string) (map[string]bool, bool) {
	listed := map[string]bool{}
	seen := false
	if d != nil {
		for _, m := range d.Manifests {
			if m.Kind == "urlset" {
				seen = true
			}
		}
		for _, m := range d.Memberships {
			if m.Manifest < 0 || m.Manifest >= len(d.Manifests) || d.Manifests[m.Manifest].Kind != "urlset" {
				continue
			}
			if page := m.Page(); strings.HasPrefix(page, preview+"/") {
				listed[page] = false
			} else if key := projectedURL(page, public, preview); key != "" {
				if _, exists := listed[key]; !exists {
					listed[key] = true
				}
			}
		}
	}
	return listed, seen
}

func projectGraph(snap report.RunSnapshot, original *seo.GraphAudit, f QueryFilter) (*report.GraphProjection, int, error) {
	if original == nil || original.Root == "" || original.Pages != len(original.Rows) {
		return nil, 0, fmt.Errorf("projection requires a saved HTML starting document and the full graph")
	}
	if snap.NormalizationVersion != normalize.Version {
		return nil, 0, fmt.Errorf("projection requires %s URL identities", normalize.Version)
	}
	public := f.ProjectOrigin
	if !config.ValidHTTPSOrigin(public) {
		return nil, 0, fmt.Errorf("--project-origin requires a normalized HTTPS origin")
	}
	u, err := url.Parse(original.Root)
	if err != nil || u.User != nil {
		return nil, 0, fmt.Errorf("invalid graph root")
	}
	preview, err := config.ReleaseOrigin(u.Scheme + "://" + u.Host)
	if err != nil || public == preview {
		return nil, 0, fmt.Errorf("projection requires a distinct origin")
	}
	p := &report.GraphProjection{
		Version: 1, Kind: "hypothetical_preview_projection", RunID: snap.RunID, Root: original.Root,
		PreviewOrigin: preview, PublicOrigin: public, Pages: original.Pages, Rows: []report.ProjectionPage{},
		Incomplete: original.Incomplete, Limitations: slices.Clone(original.Limitations),
	}
	limit := func(reason string) {
		p.Incomplete = true
		if !slices.Contains(p.Limitations, reason) {
			p.Limitations = append(p.Limitations, reason)
		}
	}
	final := make(map[string]string, len(original.Rows))
	for _, r := range original.Rows {
		if strings.HasPrefix(r.URL, public+"/") {
			return nil, 0, fmt.Errorf("public origin already belongs to the observed graph")
		}
		final[r.URL] = r.URL
		for _, alias := range r.Aliases {
			final[alias] = r.URL
		}
	}
	// Only a saved final HTML route can receive a projected edge. The old
	// graph's redirect aliases remain usable for ordinary observed links.
	mapped := map[projectionEdge]report.LinkFact{}
	unknown := map[string]bool{}
	for _, link := range snap.Links {
		if final[link.SourceURL] != link.SourceURL || !strings.HasPrefix(link.SourceURL, preview+"/") || !strings.HasPrefix(link.TargetURL, public+"/") {
			continue
		}
		dst := projectedURL(link.TargetURL, public, preview)
		if dst == "" {
			p.ExcludedSensitive++
			continue
		}
		if final[dst] != dst {
			unknown[link.TargetURL] = true
			continue
		}
		if dst == link.SourceURL {
			continue
		}
		k := projectionEdge{link.SourceURL, dst}
		if old, ok := mapped[k]; !ok || link.Placement < old.Placement || link.Placement == old.Placement && link.AnchorText < old.AnchorText {
			mapped[k] = link
		}
	}
	p.MappedPairs = len(mapped)
	p.UnobservedTargets = len(unknown)
	if len(unknown) > 0 {
		limit("unobserved_public_targets")
		p.UnobservedExamples = slices.Sorted(maps.Keys(unknown))[:min(20, len(unknown))]
	}
	if p.ExcludedSensitive > 0 {
		limit("excluded_sensitive_links")
	}
	for _, l := range snap.Links {
		if target := l.ReadURL(); target != "" {
			delete(mapped, projectionEdge{l.SourceURL, final[target]})
		}
	}
	p.AddedPairs = len(mapped)
	// Separate backing storage is important even when snap.Links has spare
	// capacity. The ordinary graph, SQLite anchors and scores stay intact.
	links := make([]report.LinkFact, len(snap.Links), len(snap.Links)+len(mapped))
	copy(links, snap.Links)
	for k, l := range mapped {
		l.TargetURL, l.IsInternal = k.target, true
		links = append(links, l)
	}
	snap.Links = links
	after, err := AuditGraph(nil, snap.RunID, snap)
	if err != nil {
		return nil, 0, err
	}
	if after == nil || after.Root != original.Root || after.Pages != p.Pages || after.Edges-original.Edges != p.AddedPairs {
		return nil, 0, fmt.Errorf("inconsistent projection graph")
	}
	for _, reason := range after.Limitations {
		limit(reason)
	}
	slices.Sort(p.Limitations)
	listed, hasSitemap := projectionSitemap(snap.Discovery, preview, public)
	summarize := func(a *seo.GraphAudit) report.ProjectionCoverage {
		c := report.ProjectionCoverage{Reachable: a.Reachable, WithoutPath: a.Unreachable, Edges: a.Edges, Depth: map[int]int{}}
		if hasSitemap {
			c.Sitemap = &report.ProjectionSitemap{}
		}
		for _, r := range a.Rows {
			if r.Distance != nil {
				c.Depth[*r.Distance]++
			}
			if onlyPublic, ok := listed[r.URL]; ok {
				c.Sitemap.Listed++
				if onlyPublic {
					c.Sitemap.PublicOnly++
				}
				if r.Distance != nil {
					c.Sitemap.Reachable++
				}
			}
		}
		return c
	}
	p.Observed, p.Projected = summarize(original), summarize(after)
	step := func(v seo.GraphAnchor, destination string) *report.ProjectionStep {
		dst := &report.ProjectionStep{Kind: "observed", Source: v.Source, OriginalTarget: v.Target, Destination: destination, Placement: v.Placement, Anchor: v.Text}
		if l, ok := mapped[projectionEdge{v.Source, destination}]; ok {
			dst.Kind, dst.OriginalTarget = "mapped", l.TargetURL
		}
		return dst
	}
	target := ""
	if f.Destination != "" {
		raw := f.Destination
		if strings.Contains(raw, "#") || normalize.RedactURL(raw) != raw || projectionPlaceholder.MatchString(raw) {
			return nil, 0, fmt.Errorf("expected a non-sensitive destination without a fragment")
		}
		p.Requested, err = normalize.Normalize(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid projection destination")
		}
		target = p.Requested
		if strings.HasPrefix(target, public+"/") {
			target = projectedURL(target, public, preview)
		}
		if !strings.HasPrefix(target, preview+"/") {
			return nil, 0, fmt.Errorf("destination must use the preview or projected origin")
		}
		if final[target] == target {
			path, err := report.GraphPath(after, target)
			if err != nil {
				return nil, 0, err
			}
			for _, s := range path.Steps {
				p.Steps = append(p.Steps, *step(s.GraphAnchor, s.Destination))
			}
		}
	}
	matched := 0
	needle := strings.ToLower(strings.TrimSpace(f.URLContains))
	for i, r := range after.Rows {
		old := original.Rows[i]
		if r.URL != old.URL {
			return nil, 0, fmt.Errorf("projection changed document identities")
		}
		change := "unchanged"
		switch {
		case r.Distance == nil:
			change = "no_path"
		case old.Distance == nil:
			p.NewlyReachable++
			change = "newly_reachable"
		case *r.Distance < *old.Distance:
			p.Shorter++
			change = "shorter"
		}
		if target != "" && r.URL != target || !strings.Contains(strings.ToLower(r.URL), needle) {
			continue
		}
		matched++
		if f.Limit > 0 && len(p.Rows) >= f.Limit {
			continue
		}
		_, member := listed[r.URL]
		row := report.ProjectionPage{URL: r.URL, Change: change, Listed: member, Before: old.Distance, After: r.Distance}
		if r.Predecessor != nil {
			row.Via = step(*r.Predecessor, r.URL)
		}
		p.Rows = append(p.Rows, row)
	}
	return p, matched, nil
}
