package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// SimulateLinks adds proposed body links to a private copy of the observed
// graph. No hypothetical occurrence enters an evidence table or issue score.
func SimulateLinks(snap report.RunSnapshot, original *seo.GraphAudit, raw []byte) (*report.LinkSimulation, error) {
	if original == nil || original.Root == "" {
		return nil, fmt.Errorf("a saved starting document is required for simulation")
	}
	var plan struct {
		Version int                   `json:"version"`
		Links   []report.LinkProposal `json:"links"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 256<<10 || dec.Decode(&plan) != nil || dec.Decode(new(any)) != io.EOF || plan.Version != 1 || len(plan.Links) < 1 || len(plan.Links) > 64 {
		return nil, fmt.Errorf("expected one v1 link plan with 1–64 links, up to 256 KiB")
	}
	root, err := url.Parse(original.Root)
	if err != nil {
		return nil, fmt.Errorf("invalid starting URL")
	}
	known := map[string]string{}
	for _, row := range original.Rows {
		known[row.URL] = row.URL
		for _, alias := range row.Aliases {
			known[alias] = row.URL
		}
	}
	resolve := func(value string) (string, error) {
		u, err := url.Parse(value)
		if err != nil || len(value) > 8192 || u.User != nil || strings.ContainsAny(value, "# \t\n\r\\") || strings.HasPrefix(value, "//") || (!u.IsAbs() && !strings.HasPrefix(value, "/")) || normalize.Redact(value) != value {
			return "", fmt.Errorf("expected a saved URL or root-relative path")
		}
		normalize.PreserveEncodedPath(u)
		if !u.IsAbs() {
			u = root.ResolveReference(u)
		}
		key, err := normalize.Normalize(u.String())
		if err != nil || known[key] != key || key == "" {
			return "", fmt.Errorf("use an observed final internal HTML document")
		}
		return key, nil
	}
	type edge struct{ src, dst string }
	edges := map[edge]bool{}
	for _, l := range snap.Links {
		if target := l.ReadURL(); target != "" {
			edges[edge{l.SourceURL, known[target]}] = true
		}
	}
	snap.Links = slices.Clone(snap.Links)
	for i := range plan.Links {
		l := &plan.Links[i]
		if l.Source, err = resolve(l.Source); err != nil {
			return nil, fmt.Errorf("link %d source: %w", i+1, err)
		}
		if l.Target, err = resolve(l.Target); err != nil {
			return nil, fmt.Errorf("link %d target: %w", i+1, err)
		}
		pair := edge{l.Source, l.Target}
		if l.Source == l.Target || edges[pair] {
			return nil, fmt.Errorf("link %d repeats an existing connection or links to itself", i+1)
		}
		for _, f := range []*string{&l.Anchor, &l.Owner, &l.Retest} {
			*f = normalize.Redact(strings.TrimSpace(*f))
			if *f == "" || len(*f) > 512 || strings.ContainsAny(*f, "\t\n\r") {
				return nil, fmt.Errorf("link %d requires a short anchor, owner and retest", i+1)
			}
		}
		edges[pair] = true
		snap.Links = append(snap.Links, report.LinkFact{SourceURL: l.Source, TargetURL: l.Target, AnchorText: l.Anchor, IsInternal: true, Placement: "body"})
	}
	after, err := AuditGraph(nil, snap.RunID, snap)
	if err != nil {
		return nil, err
	}
	if after == nil || after.Root != original.Root || len(after.Rows) != len(original.Rows) {
		return nil, fmt.Errorf("simulation changed the document set")
	}
	s := &report.LinkSimulation{Version: 1, RunID: snap.RunID, Kind: "simulation", Incomplete: original.Incomplete, Pages: original.Pages, Before: original.Reachable, After: after.Reachable, Links: plan.Links, Changes: []report.PathChange{}}
	for i, page := range after.Rows {
		old := original.Rows[i]
		if old.URL != page.URL {
			return nil, fmt.Errorf("inconsistent graph ordering")
		}
		if page.Distance == nil || old.Distance != nil && *old.Distance <= *page.Distance {
			continue
		}
		s.Improved++
		if len(s.Changes) < 1000 {
			s.Changes = append(s.Changes, report.PathChange{URL: page.URL, Before: old.Distance, After: *page.Distance})
		}
	}
	s.Omitted = s.Improved - len(s.Changes)
	return s, nil
}
