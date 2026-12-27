package report

import (
	"cmp"
	"fmt"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// DiscoveryAudit is an evidence join. Findings here are independent of the
// extraction score and can be rebuilt without visiting any linked destination.
type DiscoveryAudit struct {
	InventoryCounts map[string]int `json:"inventory_counts,omitempty"`
	Declared        bool           `json:"discover_sitemaps"`
	Version         int            `json:"version"`
	Partial         bool           `json:"partial"`
	SampleLimit     int            `json:"sample_limit,omitempty"`
	Manifests       []seo.Manifest `json:"manifests,omitempty"`
	Counts          map[string]int `json:"counts"`
	InventoryCount  int            `json:"inventory_count"`
	Rows            []RouteCheck   `json:"routes"`
}

// SampleOnly reports discovery that stopped by choice and met no fault.
func (d DiscoveryAudit) SampleOnly() bool {
	stopped := false
	for _, m := range d.Manifests {
		stopped = stopped || m.PartialReason == "sample_limit"
		if m.PartialReason != "" && m.PartialReason != "sample_limit" && m.PartialReason != "other_site" {
			return false
		}
	}
	return stopped
}

// OtherSites counts sitemaps in robots.txt that belong to other websites.
func (d DiscoveryAudit) OtherSites() int {
	n := 0
	for _, m := range d.Manifests {
		if m.PartialReason == "other_site" {
			n++
		}
	}
	return n
}

// Faults names up to three page lists that could not be read, in plain words.
func (d DiscoveryAudit) Faults() []string {
	var out []string
	for _, m := range d.Manifests {
		problem := ""
		switch m.PartialReason {
		case "invalid_or_incomplete":
			problem = "could not be read to the end. Check its code"
		case "web_page":
			problem = "opens a web page, not a list. Correct the address where it is named"
		case "invalid_location":
			problem = "lists entries that are no web addresses"
		case "http_error", "fetch_failed":
			problem = "did not open for us"
		case "scope":
			if onlyWWWDiffers(m.URL, m.Parent) {
				problem = "has the other form of this address, with or without www, so we did not read it. Start the review there to include it"
			}
		}
		if problem != "" && m.URL != "" && len(out) < 3 {
			out = append(out, fmt.Sprintf("The page list %s %s.", m.URL, problem))
		}
	}
	return out
}

type RouteCheck struct {
	TargetState         string           `json:"canonical_target_state,omitempty"`
	RestrictedProducts  []string         `json:"restricted_products,omitempty"`
	DestinationIndex    string           `json:"destination_index,omitempty"`
	DestinationLanguage string           `json:"destination_language,omitempty"`
	URL                 string           `json:"url"`
	Intent              *seo.RouteIntent `json:"intent,omitempty"`
	AliasFor            string           `json:"alias_for,omitempty"`
	Memberships         []seo.Membership `json:"memberships,omitempty"`
	InternalSources     int              `json:"internal_sources"`
	Status              int              `json:"status,omitempty"`
	FinalURL            string           `json:"final_url,omitempty"`
	Canonical           string           `json:"canonical,omitempty"`
	Language            string           `json:"language,omitempty"`
	Observed            string           `json:"observed"`
	Index               string           `json:"index"`
	Disposition         string           `json:"disposition"`
	Reasons             []string         `json:"reasons"`
}

func (r *RouteCheck) flag(disposition, reason string) {
	if !slices.Contains(r.Reasons, reason) {
		r.Reasons = append(r.Reasons, reason)
	}
	if r.Disposition == "consistent" || disposition == "conflict" {
		r.Disposition = disposition
	}
}

// AuditDiscovery also audits canonical edges when no manifest was supplied.
func AuditDiscovery(run RunSnapshot) *DiscoveryAudit { return auditDiscovery(indexRun(run)) }

func auditDiscovery(e evidence) *DiscoveryAudit {
	audit := &DiscoveryAudit{Version: 1, Counts: map[string]int{"consistent": 0, "conflict": 0, "unknown": 0}}
	rows := map[string]*RouteCheck{}
	get := func(key string) *RouteCheck {
		if rows[key] == nil {
			rows[key] = &RouteCheck{URL: key, Disposition: "consistent", Index: "unknown"}
		}
		return rows[key]
	}
	hasSitemap := false
	if d := e.run.Discovery; d != nil {
		audit.Partial, audit.SampleLimit = d.Partial, d.SampleLimit
		audit.Declared = d.Declared
		if len(d.Inventory) > 0 {
			audit.InventoryCounts = map[string]int{"consistent": 0, "conflict": 0, "unknown": 0}
		}
		audit.Manifests = d.Manifests
		audit.InventoryCount = len(d.Inventory)
		for _, m := range d.Manifests {
			if m.Kind == "urlset" {
				hasSitemap = true
			}
		}
		for idx := range d.Inventory {
			intent := &d.Inventory[idx]
			get(intent.URL).Intent = intent
			for _, alias := range intent.Aliases {
				get(alias).AliasFor = intent.URL
			}
		}
		for _, m := range d.Memberships {
			row := get(m.Page())
			row.Memberships = append(row.Memberships, m)
		}
	}
	decisions := make(map[string]seo.IndexingDecision, len(e.run.Indexing))
	edges := make(map[string]string)
	for _, d := range e.run.Indexing {
		decisions[d.URL] = d
		if len(d.Canonicals) == 0 {
			continue
		}
		var target string
		conflict := false
		for _, decl := range d.Canonicals {
			if decl.Error != "" || decl.URL == "" {
				get(d.URL).flag("conflict", "invalid_canonical")
				continue
			}
			key, err := normalize.Normalize(decl.URL)
			if err != nil {
				get(d.URL).flag("conflict", "invalid_canonical")
				continue
			}
			if target != "" && target != key {
				conflict = true
			}
			target = key
		}
		if conflict {
			get(d.URL).flag("conflict", "conflicting_canonicals")
			continue
		}
		if target != "" {
			edges[d.URL] = target
			if target != d.URL {
				get(d.URL)
			}
		}
	}
	// Count distinct observed referring pages once, without expanding the
	// report to every navigation edge in the corpus.
	counted := map[[2]string]bool{}
	for _, l := range e.run.Links {
		target := e.linkAddress(l)
		edge := [2]string{l.SourceURL, target}
		if row := rows[target]; row != nil && l.SourceURL != target && !counted[edge] {
			counted[edge] = true
			row.InternalSources++
		}
	}
	cycles := canonicalCycles(edges)
	ctx := routeContext{e, decisions, edges, cycles, hasSitemap, audit}
	for _, row := range rows {
		ctx.evaluate(row)
		if row.Intent != nil {
			audit.InventoryCounts[row.Disposition]++
		}
		audit.Counts[row.Disposition]++
		audit.Rows = append(audit.Rows, *row)
	}
	if len(audit.Rows) == 0 && e.run.Discovery == nil {
		return nil
	}
	slices.SortFunc(audit.Rows, func(a, b RouteCheck) int {
		rank := func(r RouteCheck) int {
			switch r.Disposition {
			case "conflict":
				return 0
			case "unknown":
				return 1
			}
			return 2
		}
		priority := func(r RouteCheck) int {
			if r.Intent != nil {
				return r.Intent.Priority
			}
			return 0
		}
		// Put conflicts first, then the owner inventory before untested
		// sitemap entries, even when most of the manifest was outside budget.
		if (a.Disposition == "conflict") != (b.Disposition == "conflict") {
			return cmp.Compare(rank(a), rank(b))
		}
		if (a.Intent != nil) != (b.Intent != nil) {
			if a.Intent != nil {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(priority(b), priority(a)), strings.Compare(a.URL, b.URL))
	})
	return audit
}

type routeContext struct {
	evidence   evidence
	decisions  map[string]seo.IndexingDecision
	edges      map[string]string
	cycles     map[string]bool
	hasSitemap bool
	audit      *DiscoveryAudit
}

func (ctx routeContext) evaluate(row *RouteCheck) {
	url, e, decisions := row.URL, ctx.evidence, ctx.decisions
	a, attempted := e.attempts[url]
	if a.StatusCode != nil {
		row.Status = *a.StatusCode
	}
	d := decisions[url]
	row.Observed = e.run.Dispositions[url]
	if row.Observed == "" {
		row.Observed = d.Crawl
	}
	if row.Observed == "" {
		row.Observed = "unobserved"
	}
	if d.Index != "" {
		row.Index = d.Index
	}
	row.Language = e.pages[url].Lang
	row.Canonical = ctx.edges[url]
	row.FinalURL = a.FinalURL
	if !attempted && d.Crawl == "fetched" {
		row.Status = e.pages[url].StatusCode
	}
	listed, feed := row.inspectMemberships(ctx.audit.Manifests)
	if ctx.cycles[url] {
		row.flag("conflict", "canonical_cycle")
	}
	moved := attempted && redirected(a)
	if moved && a.FinalURL != "" && a.FinalURL != url {
		d = decisions[a.FinalURL]
		row.DestinationLanguage = e.pages[a.FinalURL].Lang
		row.DestinationIndex = cmp.Or(d.Index, "unknown")
		if e.observedSuccess(url) {
			row.Observed = "moved"
		}
	}
	for _, product := range d.Products {
		if product.Index == "restricted" && d.Index != "restricted" {
			row.RestrictedProducts = append(row.RestrictedProducts, product.Product)
		}
	}
	if len(row.RestrictedProducts) > 0 && (listed || feed || row.Intent != nil && row.Intent.Visibility == "public") {
		row.flag("conflict", "product_noindex")
	}
	observed := (decisions[url].Crawl == "fetched" || e.observedSuccess(url)) && !e.incompleteBody(url) && row.Observed != "extraction_failed"
	public := row.Intent != nil && row.Intent.Visibility == "public"
	broken := a.StatusCode != nil && *a.StatusCode >= 400 && !seo.RetryLater(*a.StatusCode, a.ErrorType) && (public || !e.closed(a)) || seo.AttemptStatus(a.ErrorType).IsRedirectFailure()
	switch {
	case broken:
		row.flag("conflict", "broken_destination")
	case moved && (a.FinalURL == "" || a.FinalURL == url || !e.observedSuccess(url)):
		row.flag("unknown", "redirect_unverified")
	case !observed && !moved:
		row.flag("unknown", "not_verified")
	case !moved && row.Index == "unknown":
		row.flag("unknown", "index_directives_unknown")
	}
	if listed {
		row.checkPublication("sitemap", moved)
	}
	if feed {
		row.checkPublication("feed", moved)
	}
	ctx.checkCanonicalTarget(row)
	if row.AliasFor != "" && observed && !broken {
		if moved && a.FinalURL != row.AliasFor || !moved && row.Canonical != row.AliasFor {
			row.flag("conflict", "alias_mismatch")
		}
	}
	if row.Intent != nil {
		row.checkIntent(listed, ctx.hasSitemap, ctx.audit.Partial, observed, moved, broken)
	}
	if len(row.Reasons) == 0 {
		reason := "observations_consistent"
		if row.AliasFor != "" {
			reason = "expected_alias"
		}
		if row.Intent != nil && row.Intent.MigrationTarget != "" {
			reason = "expected_move"
		}
		row.Reasons = []string{reason}
	}
}

func (row *RouteCheck) inspectMemberships(manifests []seo.Manifest) (bool, bool) {
	var sitemap *seo.Membership
	second := false
	feedCount := 0
	for _, m := range row.Memberships {
		if manifests[m.Manifest].Kind == "urlset" {
			// A separate image listing complements the page listing.
			if second || sitemap != nil && (sitemap.Manifest == m.Manifest || sitemap.HasImages == m.HasImages) {
				row.flag("conflict", "duplicate_sitemap_entry")
			}
			if sitemap == nil {
				sitemap = &m
			} else {
				second = true
			}
		} else {
			feedCount++
		}
		for _, reason := range m.LocationErrors {
			row.flag("conflict", reason)
		}
		if m.InvalidLastmod {
			row.flag("conflict", "invalid_lastmod")
		}
	}
	if feedCount > 1 {
		row.flag("conflict", "duplicate_feed_entry")
	}

	return sitemap != nil, feedCount > 0
}

func (row *RouteCheck) checkPublication(source string, moved bool) {
	if moved {
		row.flag("conflict", source+"_redirect")
	}
	if row.Index == "restricted" {
		row.flag("conflict", source+"_noindex")
	}
	if row.Canonical != "" && row.Canonical != row.URL {
		row.flag("conflict", source+"_noncanonical")
	}
	r := row.Intent
	if row.AliasFor != "" || r != nil && (r.Visibility == "excluded" || r.MigrationTarget != "" || r.Preferred != "" && r.Preferred != row.URL) {
		row.flag("conflict", source+"_nonpreferred")
	}
}

func (ctx routeContext) checkCanonicalTarget(row *RouteCheck) {
	url, e, edges, decisions := row.URL, ctx.evidence, ctx.edges, ctx.decisions
	if row.Canonical != "" && row.Canonical != url {
		target := row.Canonical
		dest := e.attempts[target]
		switch {
		case dest.StatusCode != nil && *dest.StatusCode >= 400 && !seo.RetryLater(*dest.StatusCode, dest.ErrorType) && !e.closed(dest) || seo.AttemptStatus(dest.ErrorType).IsRedirectFailure():
			row.TargetState = "broken"
			row.flag("conflict", "canonical_target_broken")
		case redirected(dest):
			row.TargetState = "redirect"
			row.flag("conflict", "canonical_target_redirect")
		case decisions[target].Index == "restricted":
			row.TargetState = "restricted"
			row.flag("conflict", "canonical_target_noindex")
		case edges[target] != "" && edges[target] != target:
			row.TargetState = "noncanonical"
			row.flag("conflict", "canonical_chain")
		case decisions[target].Crawl != "fetched" || decisions[target].Index == "unknown" || e.incompleteBody(target):
			row.TargetState = "unknown"
			row.flag("unknown", "canonical_target_unverified")
		default:
			row.TargetState = "observed"
		}
	}

}

func (row *RouteCheck) checkIntent(listed, hasSitemap, partial, observed, moved, broken bool) {
	r := row.Intent
	if r.Visibility == "public" && r.MigrationTarget == "" && (r.Preferred == "" || r.Preferred == r.URL) && !listed {
		switch {
		case partial:
			row.flag("unknown", "sitemap_incomplete")
		case hasSitemap:
			row.flag("conflict", "missing_from_sitemap")
		}
	}
	if broken {
		return
	}
	if !observed {
		if r.MigrationTarget != "" {
			row.flag("unknown", "migration_unverified")
		}
		return
	}
	lang, index := row.Language, row.Index
	if moved {
		lang, index = row.DestinationLanguage, row.DestinationIndex
		if index == "unknown" || index == "" {
			row.flag("unknown", "destination_directives_unknown")
		}
		switch {
		case r.MigrationTarget != "":
			if row.FinalURL != r.MigrationTarget {
				row.flag("conflict", "migration_target_mismatch")
			}
		case r.Preferred != "" && row.FinalURL != r.Preferred || r.Visibility == "public" && r.Preferred == "":
			row.flag("conflict", "unexpected_redirect")
		}
	} else {
		if r.MigrationTarget != "" {
			row.flag("conflict", "migration_redirect_missing")
		}
		if r.Preferred != "" && row.Canonical != r.Preferred || r.Preferred == "" && r.Visibility == "public" && row.Canonical != "" && row.Canonical != r.URL {
			row.flag("conflict", "preferred_mismatch")
		}
	}
	if r.Visibility == "excluded" && index == "unrestricted" {
		row.flag("conflict", "missing_exclusion")
	}
	if r.Visibility == "public" && index == "restricted" {
		if moved {
			row.flag("conflict", "migration_target_noindex")
		} else {
			row.flag("conflict", "unexpected_noindex")
		}
	}
	if r.Locale != "" {
		switch {
		case lang == "":
			row.flag("unknown", "language_unknown")
		case !strings.EqualFold(lang, r.Locale):
			row.flag("conflict", "locale_mismatch")
		}
	}
}

// The graph has at most one unambiguous outgoing edge per document.
// Walk iteratively with memoized finished paths, including long chains.
func canonicalCycles(edges map[string]string) map[string]bool { return extract.CanonicalCycles(edges) }

// DiscoveryMarkdown is a bounded digest. The full machine-readable report
// includes every source and every row, including unobserved inventory URLs.
func DiscoveryMarkdown(d *DiscoveryAudit) string {
	return discoveryMarkdown(d, 20)
}

func DiscoveryQueryMarkdown(d *DiscoveryAudit) string {
	if d == nil {
		return ""
	}
	return discoveryMarkdown(d, len(d.Rows))
}

// routeCounts leaves out what did not occur. "0 consistent" reads like a
// verdict on a site that gave nothing to compare.
func routeCounts(counts map[string]int) string {
	var parts []string
	for _, c := range []struct{ key, one, many string }{{"conflict", "conflict", "conflicts"}, {"unknown", "unknown", "unknown"}, {"consistent", "consistent", "consistent"}} {
		if n := counts[c.key]; n == 1 {
			parts = append(parts, "1 "+c.one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, c.many))
		}
	}
	if len(parts) == 0 {
		return "nothing to compare"
	}
	return strings.Join(parts, " · ")
}

func discoveryMarkdown(d *DiscoveryAudit, limit int) string {
	if d == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Inventory, sitemaps and preferred URLs\n\n")
	if d.InventoryCount > 0 {
		fmt.Fprintf(&b, "Owner inventory · %d routes · %s\n\n", d.InventoryCount, routeCounts(d.InventoryCounts))
	}
	fmt.Fprintf(&b, "All routes · %s\n\n", routeCounts(d.Counts))
	if d.Partial {
		b.WriteString("Some discovery sources are incomplete. Missing entries cannot be confirmed.\n\n")
	}
	for _, m := range d.Manifests[:min(len(d.Manifests), 12)] {
		for _, reason := range m.LocationErrors {
			fmt.Fprintf(&b, "- Source %s · %s\n", discoveryCode(m.URL), reason)
		}
		if m.PartialReason != "" || m.InvalidLastmod {
			fmt.Fprintf(&b, "- Source %s · %s · invalid lastmod %t\n", discoveryCode(m.URL), m.PartialReason, m.InvalidLastmod)
		}
	}
	for _, r := range d.Rows[:min(len(d.Rows), limit)] {
		fmt.Fprintf(&b, "- %s · %s · %s", r.Disposition, discoveryCode(r.URL), strings.Join(r.Reasons, ", "))
		if r.Canonical != "" {
			fmt.Fprintf(&b, " · canonical %s", discoveryCode(r.Canonical))
		}
		b.WriteString("\n")
	}
	if len(d.Rows) > limit {
		fmt.Fprintf(&b, "\n%d more route checks in JSON.\n", len(d.Rows)-limit)
	}
	b.WriteString("\n")
	return b.String()
}

func discoveryCode(s string) string {
	return "`" + strings.NewReplacer("`", "%60", "\n", "%0A", "\r", "%0D", "|", "%7C").Replace(s) + "`"
}
