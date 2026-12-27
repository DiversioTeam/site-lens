package adapter

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// AuditGraph joins saved navigation evidence only. Sitemap and inventory
// membership annotate documents but never introduce artificial click paths.
func AuditGraph(db *storage.DB, runID int64, snap report.RunSnapshot) (*seo.GraphAudit, error) {
	if snap.RunID != runID || runID < 1 {
		return nil, fmt.Errorf("graph: run ID mismatch")
	}
	var cfg seo.RuntimeConfig
	if snap.ConfigJSON != "" {
		if err := json.Unmarshal([]byte(snap.ConfigJSON), &cfg); err != nil {
			return nil, fmt.Errorf("graph: invalid crawl settings")
		}
	}
	a := &seo.GraphAudit{Version: 1, AnchorCoverage: "none", Rows: make([]seo.GraphPage, 0, len(snap.Pages))}
	limit := func(reason string) {
		a.Incomplete = true
		if !slices.Contains(a.Limitations, reason) {
			a.Limitations = append(a.Limitations, reason)
		}
	}
	if cfg.SeedURL != "" {
		var err error
		a.Seed, err = normalize.Normalize(cfg.SeedURL)
		if err != nil {
			return nil, fmt.Errorf("graph: invalid seed URL")
		}
	}
	base, err := url.Parse(cmp.Or(a.Seed, snap.BaseURL))
	if err != nil || base.Hostname() == "" {
		return nil, nil
	}
	host, err := normalize.HTTPHost(base)
	if err != nil {
		return nil, fmt.Errorf("graph: invalid seed host")
	}
	internal := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != base.Scheme && !(base.Scheme == "http" && u.Scheme == "https" && base.Port() == "" && u.Port() == "")) {
			return false
		}
		h, err := normalize.HTTPHost(u)
		return err == nil && h == host
	}
	g := graphBuilder{audit: a, internal: internal, limit: limit, asWritten: cfg.CrawlExternal || oldRules(snap.RuleVersion)}
	g.coverage(cfg, snap)
	g.documents(snap)
	if a.Pages == 0 {
		return nil, nil
	}
	g.destinations(snap)
	g.connect(snap.Links)
	g.navigate()
	if err := g.anchors(db, runID, snap.Links); err != nil {
		return nil, err
	}
	return a, nil
}

// oldRules reports a run whose rules left out old HTTP links and called every
// refused address broken. Its report keeps that view.
func oldRules(version string) bool {
	n := extract.OldestRules(version)
	return n > 0 && n < 27
}

type graphBuilder struct {
	asWritten bool // see report.LinkFact
	audit     *seo.GraphAudit
	internal  func(string) bool
	limit     func(string)
	index     map[string]int
	results   map[string]string
	out, in   [][]int
}

func (g *graphBuilder) coverage(cfg seo.RuntimeConfig, snap report.RunSnapshot) {
	limit, internal := g.limit, g.internal
	if !snap.Exhausted() {
		limit("unfinished_or_limited_crawl")
	}
	if snap.NormalizationVersion == "" || snap.NormalizationVersion == "url-v1" {
		limit("legacy_url_identity")
	}
	if snap.Discovery != nil && snap.Discovery.Partial {
		limit("partial_discovery")
	}
	if cfg.IncludeRules+cfg.ExcludeRules > 0 {
		limit("filtered_scope")
	}
	for raw, d := range snap.Dispositions {
		switch d {
		case "blocked", "budget", "request_limit", "sign_in", "depth", "scope", "filter", "extraction_failed", "unobserved", "paused", "stopped", "failed", "robots_unavailable", "rate_limited", "file_too_large", "incomplete_body", "session_limit", "query_family_limit", "calendar_limit", "template_limit":
			if internal(raw) {
				limit("incomplete_internal_coverage")
			}
		}
	}
}

func (g *graphBuilder) documents(snap report.RunSnapshot) {
	a, internal := g.audit, g.internal
	for _, p := range snap.Pages {
		if p.RefreshURL != "" || !internal(p.URL) || p.StatusCode < 200 || p.StatusCode >= 300 || !isDocument(p.ContentType) {
			continue
		}
		switch snap.Dispositions[p.URL] {
		case "extraction_failed", "incomplete_body", "file_too_large":
			continue
		}
		row := seo.GraphPage{URL: p.URL, Language: p.Lang, NoIndex: p.NoIndex, Canonical: p.CanonicalURL}
		if p.CanonicalCount > 0 && p.CanonicalURL == "" {
			row.CanonicalState = "ambiguous_or_invalid"
		}
		a.Rows = append(a.Rows, row)
	}
	a.Pages = len(a.Rows)
	slices.SortFunc(a.Rows, func(x, y seo.GraphPage) int { return strings.Compare(x.URL, y.URL) })
}

// Each successful redirect folds its requested address into the final
// HTML page. No canonical, alias policy or failed redirect becomes a link.
func (g *graphBuilder) destinations(snap report.RunSnapshot) {
	a, internal, limit := g.audit, g.internal, g.limit
	idx := make(map[string]int, a.Pages)
	for i, row := range a.Rows {
		idx[row.URL] = i
	}
	results := make(map[string]string)
	g.index, g.results = idx, results
	rows := maps.Clone(idx)
	moves := map[string]string{}
	var order []string
	move := func(from, to string) {
		if moves[from] == "" {
			order = append(order, from)
		}
		moves[from] = to
	}
	for _, attempt := range snap.Attempts {
		key := attempt.URL
		if attempt.ErrorType == string(seo.AttemptOutOfScope) && seo.Fails(seo.AttemptOutOfScope, 0, key, attempt.Hops) {
			results[key] = "broken" // It forwards from HTTPS to HTTP.
			continue
		}
		if seo.AttemptStatus(attempt.ErrorType).IsRedirectFailure() && !oldRules(snap.RuleVersion) {
			results[key] = "broken"
			continue
		}
		if attempt.StatusCode == nil {
			continue
		}
		code := *attempt.StatusCode
		if seo.AsksForAccess(code) && !oldRules(snap.RuleVersion) {
			results[key] = "closed"
			continue
		}
		if code >= 400 && !seo.RetryLater(code, attempt.ErrorType) {
			results[key] = "broken"
			continue
		}
		if code < 200 || code >= 300 || code == 206 || (attempt.ErrorType != "" && attempt.ErrorType != string(seo.AttemptSuccess)) {
			continue
		}
		dest := cmp.Or(attempt.FinalURL, key)
		if !isDocument(attempt.ContentType) && attempt.ContentType != "" {
			results[key] = "non_html"
			continue
		}
		if dest != key {
			move(key, dest)
		}
	}
	// A page that forwards by HTML counts as a redirect. Chains can mix both.
	for _, p := range snap.Pages {
		if p.RefreshURL != "" {
			move(p.URL, p.RefreshURL)
		}
	}
	for _, key := range order {
		dest, found := key, false
		for range moves {
			next := moves[dest]
			if _, saved := rows[next]; !saved && moves[next] == "" {
				next, _ = normalize.Normalize(next)
			}
			dest = next
			if _, found = rows[dest]; found || moves[dest] == "" {
				break
			}
		}
		if !found || dest == key || !internal(key) {
			continue
		}
		if _, direct := rows[key]; direct {
			limit("ambiguous_redirect")
			continue
		}
		i := rows[dest]
		idx[key] = i
		a.Rows[i].Aliases = append(a.Rows[i].Aliases, key)
	}
	if d := snap.Discovery; d != nil {
		for _, m := range d.Memberships {
			page := m.Page()
			if i, ok := idx[page]; ok {
				a.Rows[i].Manifest = true
			} else if internal(page) && results[page] != "non_html" {
				limit("unobserved_discovery_pages")
			}
		}
		for _, intent := range d.Inventory {
			if i, ok := idx[intent.URL]; ok {
				row := &a.Rows[i]
				row.Inventory = true
				if row.URL == intent.URL || row.Family == "" {
					row.Family = intent.Family
				}
			} else if internal(intent.URL) && results[intent.URL] != "non_html" {
				limit("unobserved_discovery_pages")
			}
		}
	}
	for i := range a.Rows {
		row := &a.Rows[i]
		slices.Sort(row.Aliases)
		if row.Canonical == "" {
			continue
		}
		canonical, err := normalize.Normalize(row.Canonical)
		if err != nil {
			row.CanonicalState = "ambiguous_or_invalid"
			continue
		}
		row.Canonical = canonical
		j, known := idx[canonical]
		switch {
		case canonical == row.URL:
			row.CanonicalState = "self"
		case !internal(canonical):
			row.CanonicalState = "external"
		case results[canonical] == "broken":
			row.CanonicalState = "broken"
		case !known:
			row.CanonicalState = "unverified"
		case a.Rows[j].URL != canonical:
			row.CanonicalState = "redirect"
		case a.Rows[j].NoIndex:
			row.CanonicalState = "noindex"
		default:
			row.CanonicalState = "other_page"
		}
	}
}

// Use integer adjacency lists for topology. Retain only one predecessor per
// destination instead of retaining an anchor record for every edge.
func (g *graphBuilder) connect(links []report.LinkFact) {
	a := g.audit
	g.out, g.in = make([][]int, a.Pages), make([][]int, a.Pages)
	type missing struct {
		from   int
		target string
	}
	unseen := map[missing]bool{}
	for _, l := range links {
		target := l.ReadURL()
		if target == "" {
			continue
		}
		from, ok := g.index[l.SourceURL]
		if !ok || a.Rows[from].URL != l.SourceURL {
			continue
		}
		to, ok := g.index[target]
		if !ok {
			key := missing{from, target}
			if unseen[key] || g.results[target] == "non_html" || g.results[target] == "closed" || !g.internal(target) {
				continue
			}
			unseen[key] = true
			if g.results[target] == "broken" {
				a.Rows[from].Broken++
			} else {
				a.Rows[from].Unobserved++
				g.limit("unobserved_link_targets")
			}
			continue
		}
		if from != to {
			g.out[from] = append(g.out[from], to)
		}
	}
	for i, targets := range g.out {
		slices.Sort(targets)
		targets = slices.Compact(targets)
		g.out[i] = targets
		a.Rows[i].Outbound = len(targets)
		a.Edges += len(targets)
		for _, j := range targets {
			g.in[j] = append(g.in[j], i)
			a.Rows[j].Inbound++
		}
	}
}

func (g *graphBuilder) anchors(db *storage.DB, runID int64, links []report.LinkFact) error {
	a := g.audit
	if a.Edges == 0 {
		return nil
	}
	older, newer := false, false
	accept := func(anchor seo.GraphAnchor, internal bool) {
		link := report.LinkFact{SourceURL: anchor.Source, TargetURL: anchor.Target, IsInternal: internal, AsWritten: g.asWritten}
		from, source := g.index[anchor.Source]
		to, target := g.index[link.ReadURL()]
		if !source || !target || from == to || a.Rows[from].URL != anchor.Source {
			return
		}
		if anchor.Position == 0 {
			older = true
		} else {
			newer = true
		}
		row := &a.Rows[to]
		row.Anchors++
		if row.Examples == nil {
			row.Examples = make([]seo.GraphAnchor, 0, min(5, row.Inbound))
		}
		// The occurrence table is read in edge order. Sort the bounded
		// examples by source and DOM position without buffering every anchor.
		if n, _ := slices.BinarySearchFunc(row.Examples, anchor, compareGraphAnchors); n < 5 {
			if len(row.Examples) == 5 {
				row.Examples = row.Examples[:4]
			}
			row.Examples = slices.Insert(row.Examples, n, anchor)
		}
		if prev := row.Predecessor; prev != nil && prev.Source == anchor.Source && (prev.Target == "" || compareGraphAnchors(anchor, *prev) < 0) {
			*prev = anchor
		}
	}
	used := false
	if db != nil {
		var err error
		used, err = db.VisitGraphAnchors(runID, accept)
		if err != nil {
			return fmt.Errorf("graph anchors: %w", err)
		}
	}
	if !used {
		for _, l := range links {
			accept(seo.GraphAnchor{Source: l.SourceURL, Target: l.TargetURL, Placement: l.Placement, Text: normalize.Redact(l.AnchorText)}, l.IsInternal)
		}
	}
	switch {
	case older && newer:
		a.AnchorCoverage = "mixed"
	case older:
		a.AnchorCoverage = "deduplicated"
	case newer:
		a.AnchorCoverage = "occurrences"
	}
	for _, row := range a.Rows {
		if row.Anchors < row.Inbound || row.Predecessor != nil && row.Predecessor.Target == "" {
			return fmt.Errorf("graph: missing anchor evidence")
		}
	}
	return nil
}

func (g *graphBuilder) navigate() {
	a, out, in, idx := g.audit, g.out, g.in, g.index
	root, known := idx[a.Seed]
	if !known {
		g.limit("seed_unobserved")
	} else {
		a.Root = a.Rows[root].URL
		a.Rows[root].Distance = new(0)
		queue := []int{root}
		for head := 0; head < len(queue); head++ {
			p := queue[head]
			for _, j := range out[p] {
				if a.Rows[j].Distance != nil {
					continue
				}
				a.Rows[j].Distance = new(*a.Rows[p].Distance + 1)
				a.Rows[j].Predecessor = &seo.GraphAnchor{Source: a.Rows[p].URL}
				queue = append(queue, j)
			}
		}
		a.Reachable = len(queue)
		for i, count := range graphDominated(root, out, in) {
			if i == root || count == 0 {
				continue
			}
			a.Rows[i].RequiredBy = count
			a.Bottlenecks++
		}
	}
	a.Unreachable = a.Pages - a.Reachable
	slices.Sort(a.Limitations)
	// Weak components of the unreachable subgraph include isolated pages.
	// Omit components entirely without a measured seed.
	for i := range a.Rows {
		row := &a.Rows[i]
		switch {
		case !known:
			row.State = "seed_unobserved"
		case i == root:
			row.State = "seed"
		case row.Distance != nil:
			row.State = "reachable"
		case a.Incomplete:
			row.State = "no_path_observed"
		case row.Inbound == 0:
			row.State = "no_observed_inbound"
		default:
			row.State = "disconnected"
		}
		if !known || row.Distance != nil || row.Cluster != 0 {
			continue
		}
		id := len(a.Clusters) + 1
		queue := []int{i}
		row.Cluster = id
		for head := 0; head < len(queue); head++ {
			v := queue[head]
			for _, list := range [][]int{out[v], in[v]} {
				for _, other := range list {
					next := &a.Rows[other]
					if next.Distance == nil && next.Cluster == 0 {
						next.Cluster = id
						queue = append(queue, other)
					}
				}
			}
		}
		reason := "no_path_from_seed"
		if a.Incomplete {
			reason = "incomplete_sample"
		}
		a.Clusters = append(a.Clusters, seo.GraphCluster{ID: id, Pages: len(queue), Representative: row.URL, Reason: reason})
	}
	if known && a.Unreachable > 0 {
		g.clusterEntries()
	}
}

func compareGraphAnchors(x, y seo.GraphAnchor) int {
	return cmp.Or(strings.Compare(x.Source, y.Source), cmp.Compare(x.Position, y.Position), strings.Compare(x.Target, y.Target), strings.Compare(x.Placement, y.Placement), strings.Compare(x.Text, y.Text))
}
