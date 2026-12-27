package adapter

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// AuditIntent is a read-only review of explicit page pairs and stated goals.
// Provider rows are consulted only through the IDs named in the plan.
func AuditIntent(db *storage.DB, snap report.RunSnapshot, raw []byte) (*seo.IntentAudit, error) {
	if db == nil || snap.RunID < 1 || snap.SiteID < 1 {
		return nil, fmt.Errorf("invalid intent run")
	}
	var cfg seo.RuntimeConfig
	if snap.ConfigJSON != "" && json.Unmarshal([]byte(snap.ConfigJSON), &cfg) != nil {
		return nil, fmt.Errorf("invalid saved run settings")
	}
	graph, err := AuditGraph(db, snap.RunID, snap)
	if err != nil {
		return nil, err
	}
	base := cmp.Or(cfg.SeedURL, snap.BaseURL)
	if graph != nil && graph.Root != "" {
		base = graph.Root
	}
	plan, err := analytics.ParseIntentPlan(raw, base)
	if err != nil {
		return nil, err
	}
	demand, err := intentDemand(db, snap, plan)
	if err != nil {
		return nil, err
	}
	overlap, err := AuditOverlap(db, snap.RunID, snap)
	if err != nil {
		return nil, err
	}
	a := &seo.IntentAudit{Version: 1, RunID: snap.RunID, CreatedAt: snap.CreatedAt, SourceRevision: cfg.SourceRevision, ContractHash: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Counts: map[string]int{"keep": 0, "clarify": 0, "consider_merge": 0, "investigate": 0}}
	if graph == nil {
		a.GraphLimitations = []string{"no_graph"}
	} else {
		a.GraphLimitations = graph.Limitations
	}
	if overlap == nil {
		a.OverlapLimitations = []string{"no_text"}
	} else {
		a.OverlapLimitations = overlap.Limitations
	}
	a.Incomplete = len(a.GraphLimitations) > 0 || len(a.OverlapLimitations) > 0
	inputs := intentInputs(snap, graph, overlap, plan)
	for _, req := range plan.Reviews {
		r := inputs.review(req, demand[req.ID])
		if r.Demand.Completeness != "complete" || r.Demand.State != "shared_impressions" && r.Demand.State != "zero_on_one_or_both" || r.Left.State == "unobserved" || r.Right.State == "unobserved" {
			a.Incomplete = true
		}
		a.Reviews = append(a.Reviews, r)
		a.Counts[r.Recommendation]++
	}
	return a, nil
}

func intentDemand(db *storage.DB, snap report.RunSnapshot, p seo.IntentPlan) (map[string]seo.IntentDemand, error) {
	groups := map[int64][]seo.IntentRequest{}
	var order []int64
	out := map[string]seo.IntentDemand{}
	for _, r := range p.Reviews {
		if r.ObservationID == nil {
			empty := seo.IntentMetrics{State: "not_provided"}
			out[r.ID] = seo.IntentDemand{State: empty.State, Left: empty, Right: empty}
			continue
		}
		id := *r.ObservationID
		if len(groups[id]) == 0 {
			order = append(order, id)
		}
		groups[id] = append(groups[id], r)
	}
	// Read one pinned dataset at a time. Only requested rows survive.
	for _, id := range order {
		set, err := db.GetObservations(snap.SiteID, id)
		if err != nil {
			return nil, err
		}
		results, err := analytics.IntentDemand(snap.BaseDomain, snap.NormalizationVersion, set, groups[id])
		if err != nil {
			return nil, err
		}
		for name, d := range results {
			out[name] = d
		}
	}
	return out, nil
}

type intentEvidence struct {
	nav                       map[string]seo.IntentNavigation
	referrers                 map[string]map[string]bool
	matches                   map[[2]string]*seo.OverlapPair
	partialGraph, partialText bool
}

func intentInputs(s report.RunSnapshot, g *seo.GraphAudit, a *seo.OverlapAudit, p seo.IntentPlan) intentEvidence {
	e := intentEvidence{nav: map[string]seo.IntentNavigation{}, referrers: map[string]map[string]bool{}, matches: map[[2]string]*seo.OverlapPair{}, partialGraph: g == nil || g.Incomplete, partialText: a == nil || a.Incomplete}
	if a != nil {
		for i := range a.Pairs {
			pair := &a.Pairs[i]
			e.matches[[2]string{pair.Left.URL, pair.Right.URL}] = pair
		}
	}
	if g == nil {
		return e
	}
	indexing := map[string]string{}
	for _, d := range s.Indexing {
		indexing[d.URL] = d.Index
		// Demand comes from Google web results. Its named crawler can
		// have stricter directives than the generic policy.
		for _, product := range d.Products {
			if product.Product == "googlebot" && product.Index != "unrestricted" {
				indexing[d.URL] = product.Index
			}
		}
	}
	wanted := map[string]bool{}
	for _, r := range p.Reviews {
		wanted[r.Left.URL] = true
		wanted[r.Right.URL] = true
	}
	aliases := map[string]string{}
	for _, row := range g.Rows {
		e.nav[row.URL] = seo.IntentNavigation{State: row.State, Distance: row.Distance, Referrers: new(row.Inbound), RequiredBy: new(row.RequiredBy), Index: cmp.Or(indexing[row.URL], "unknown"), Canonical: row.CanonicalState, Language: row.Language, Family: row.Family}
		if wanted[row.URL] {
			e.referrers[row.URL] = map[string]bool{}
			for _, alias := range row.Aliases {
				aliases[alias] = row.URL
			}
		}
	}
	for _, l := range s.Links {
		read := l.ReadURL()
		if read == "" {
			continue
		}
		target := cmp.Or(aliases[read], read)
		if src, ok := e.nav[l.SourceURL]; ok && src.Distance != nil && target != l.SourceURL && e.referrers[target] != nil {
			e.referrers[target][l.SourceURL] = true
		}
	}
	return e
}

func (e intentEvidence) review(r seo.IntentRequest, d seo.IntentDemand) seo.IntentReview {
	left, right := r.Left.URL, r.Right.URL
	item := seo.IntentReview{Request: r, Demand: d, Recommendation: "investigate", Left: e.nav[left], Right: e.nav[right], Content: "no_qualifying_pair"}
	if e.partialText {
		item.Content = "unverified"
	}
	if match := e.matches[[2]string{left, right}]; match != nil {
		item.Match = match
	} else if match = e.matches[[2]string{right, left}]; match != nil {
		reverse := *match
		reverse.Left, reverse.Right = match.Right, match.Left
		item.Match = &reverse
	}
	if item.Match != nil {
		item.Content = item.Match.Kind
		item.Counterexamples = append(item.Counterexamples, item.Match.Considerations...)
	}
	for _, nav := range []*seo.IntentNavigation{&item.Left, &item.Right} {
		if nav.State == "" {
			*nav = seo.IntentNavigation{State: "unobserved", Index: "unknown"}
		}
	}
	if item.Left.State != "unobserved" && item.Right.State != "unobserved" {
		shared := 0
		for source := range e.referrers[left] {
			if e.referrers[right][source] {
				shared++
			}
		}
		item.SharedReferrers = &shared
	}
	sameIntent := strings.EqualFold(r.Left.Intent, r.Right.Intent)
	sameAudience := strings.EqualFold(r.Left.Audience, r.Right.Audience)
	if !sameIntent {
		item.Counterexamples = append(item.Counterexamples, "different_goals")
	}
	if !sameAudience {
		item.Counterexamples = append(item.Counterexamples, "different_audiences")
	}
	if e.partialText {
		item.Counterexamples = append(item.Counterexamples, "limited_text_evidence")
	}
	if e.partialGraph {
		item.Counterexamples = append(item.Counterexamples, "limited_graph")
	}
	if d.Completeness == "partial" {
		item.Counterexamples = append(item.Counterexamples, "partial_demand_sample")
	}
	for _, nav := range []seo.IntentNavigation{item.Left, item.Right} {
		signal := ""
		switch {
		case nav.State == "unobserved":
			signal = "document_unobserved"
		case nav.Distance == nil:
			signal = "missing_navigation_path"
		case *nav.Distance == 0:
			signal = "seed_page"
		case nav.RequiredBy != nil && *nav.RequiredBy > 0:
			signal = "required_intermediate_page"
		case nav.Index != "unrestricted":
			signal = "indexing_uncertain_or_restricted"
		case nav.Canonical != "" && nav.Canonical != "self":
			signal = "canonical_review"
		}
		if signal != "" && !slices.Contains(item.Counterexamples, signal) {
			item.Counterexamples = append(item.Counterexamples, signal)
		}
	}
	switch d.State {
	case "shared_impressions":
		item.Status = "shared_query"
	case "zero_on_one_or_both":
		item.Status = "no_shared_impressions"
		if item.Match != nil {
			item.Status = "related_without_shared_impressions"
		}
	default:
		item.Status = "demand_unknown"
		if item.Match != nil {
			item.Status = "related_demand_unknown"
		}
	}
	item.Basis = []string{d.State, item.Content}
	switch {
	case item.SharedReferrers == nil:
		item.Basis = append(item.Basis, "check_document_coverage")
	case r.ApprovedVariant:
		item.Recommendation = "keep"
		item.Basis = append(item.Basis, "owner_approved_variant")
	case !sameIntent || !sameAudience:
		if d.State == "shared_impressions" && item.Match != nil {
			item.Recommendation = "clarify"
			item.Basis = append(item.Basis, "distinguish_declared_goals")
		} else {
			item.Recommendation = "keep"
			item.Basis = append(item.Basis, "separate_declared_goals")
		}
	case d.State != "shared_impressions":
		item.Basis = append(item.Basis, "no_inference_from_missing_or_zero_demand")
	case item.Match == nil:
		item.Basis = append(item.Basis, "check_search_result_context")
	case item.Match.Review == "check_intended_variant":
		item.Basis = append(item.Basis, "confirm_variant_with_owner")
	case item.Content == "exact" && d.Completeness == "complete" && *item.SharedReferrers > 0 && len(item.Counterexamples) == 0:
		item.Recommendation = "consider_merge"
		item.Basis = append(item.Basis, "matching_declared_goals", "common_referring_page", "both_paths_observed")
	default:
		item.Recommendation = "clarify"
		item.Basis = append(item.Basis, "check_page_purpose_and_navigation")
	}
	return item
}
