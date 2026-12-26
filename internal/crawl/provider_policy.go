package crawl

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ProviderPolicy uses only a crawl's cached policies and observed directives.
// Unvisited origins stay unknown. No request is made for a simulated provider.
func (s *Scheduler) ProviderPolicy(urls []string, indexing []seo.IndexingDecision, cfg seo.ProviderPolicyConfig, asOf string) (seo.ProviderPolicySnapshot, error) {
	var snapshot seo.ProviderPolicySnapshot
	if err := cfg.Validate(); err != nil {
		return snapshot, err
	}
	if err := cfg.ValidateTargets(urls); err != nil {
		return snapshot, err
	}
	date, err := time.Parse(time.DateOnly, asOf)
	if err != nil {
		return snapshot, fmt.Errorf("invalid provider policy date")
	}
	registry := seo.ProviderRegistry()
	snapshot = seo.ProviderPolicySnapshot{
		RegistryVersion: seo.ProviderRegistryVersion, RegistryHash: seo.ProviderRegistryHash(registry), Registry: registry,
		AsOf: asOf, PreviewDate: cfg.PreviewDate, Verified: seo.ProviderRegistryVerified,
		ReviewDue: seo.ProviderRegistryReview, ReviewRecommended: asOf >= seo.ProviderRegistryReview,
	}
	pages := make(map[string]map[string]seo.ProductDecision)
	newMS := make(map[string]bool)
	for _, page := range indexing {
		key, err := normalize.Normalize(page.URL)
		if err != nil {
			continue
		}
		products := make(map[string]seo.ProductDecision)
		for _, product := range page.Products {
			products[product.Product] = product
			if product.Product == "bingbot" && (product.AITraining != "" || product.AIGrounding != "") {
				origin, _, _, _ := robotsRequestParts(key)
				newMS[origin] = true
			}
		}
		pages[key] = products
	}
	seen := make(map[string]bool)
	for _, raw := range append(append([]string(nil), urls...), cfg.PriorityURLs...) {
		origin, _, target, ok := robotsRequestParts(raw)
		if !ok {
			return seo.ProviderPolicySnapshot{}, fmt.Errorf("invalid provider policy priority URL")
		}
		id := origin + target
		if seen[id] {
			continue
		}
		seen[id] = true
		key, err := normalize.Normalize(raw)
		if err != nil {
			return seo.ProviderPolicySnapshot{}, fmt.Errorf("invalid provider policy URL identity")
		}
		s.robots.mu.Lock()
		rules := s.robots.rules[origin]
		s.robots.mu.Unlock()
		if rules == nil {
			rules = &robotsRules{failure: "no_robots_observation"}
		}
		path, query, hasQuery := strings.Cut(target, "?")
		url := origin + path
		if hasQuery {
			digest := sha256.Sum256([]byte(query))
			url += fmt.Sprintf("?redacted-%x", digest[:16])
		}
		facts := providerFacts{rules: rules, target: target, route: origin + path, newMS: newMS[origin] || rules.hasGroup(seo.SharedTrainingToken)}
		if rules.hasGroup(seo.SharedTrainingToken) {
			ok, match := rules.decision(target, seo.SharedTrainingToken)
			if match != "" {
				facts.shared = formatPolicyRule(ok, match, target)
			}
		}
		for _, def := range registry {
			if def.Type != "request_agent" && def.Type != "policy_token" {
				continue
			}
			p := seo.ProviderDecision{URL: url, Product: def.Product, Purpose: def.Purpose, Token: def.Token, RegistryType: def.Type, Source: def.Source, RobotsStatus: rules.status, SharedRule: facts.shared}
			if !rules.fetchedAt.IsZero() {
				p.CheckedAt = rules.fetchedAt.UTC().Format(time.RFC3339)
			}
			p.Intent, p.IntentPrefix = routeIntent(cfg.Intents, facts.route, def)
			facts.product = pages[key][strings.ToLower(def.Token)]
			p.Index = facts.product.Index
			p.Preview = facts.product.Preview
			if p.Product == "google_search" && p.Purpose == "grounding" {
				setOwner(&p, cfg.Controls, "google_search_console", facts.route, date)
			}
			if p.Product == "bing" && p.Purpose == "grounding" {
				setOwner(&p, cfg.Controls, "bing_webmaster_tools", facts.route, date)
				p.PagePreference = facts.product.AIGrounding
			}
			if p.Product == "bing" && p.Purpose == "training" {
				p.PagePreference = facts.product.AITraining
			}
			facts.evaluateRobots(&p)
			p.State, p.Reason = facts.evaluate(p, asOf, false)
			p.Verdict = policyVerdict(p.Intent, p.State)
			if cfg.PreviewDate != "" {
				p.PreviewState, p.PreviewReason = facts.evaluate(p, cfg.PreviewDate, true)
				p.PreviewVerdict = policyVerdict(p.Intent, p.PreviewState)
			}
			snapshot.Decisions = append(snapshot.Decisions, p)
		}
	}
	return snapshot, nil
}

type providerFacts struct {
	rules                 *robotsRules
	target, route, shared string
	newMS                 bool
	product               seo.ProductDecision
}

// Route families match whole path segments and a single origin. A broad
// owner observation can be inherited by a narrower property.
func routeMatch(prefix, route string) int {
	origin, _, path, ok := robotsRequestParts(prefix)
	if !ok {
		return 0
	}
	family := origin + strings.TrimSuffix(path, "/")
	if route == family || strings.HasPrefix(route, family+"/") {
		return len(family)
	}
	return 0
}

func routeIntent(intents []seo.ProviderIntent, route string, def seo.ProviderDefinition) (string, string) {
	best := 0
	intent, prefix := "unspecified", ""
	for _, v := range intents {
		if v.Product != def.Product || v.Purpose != def.Purpose {
			continue
		}
		if specificity := routeMatch(v.Prefix, route); specificity > best {
			best = specificity
			intent, prefix = v.Intent, v.Prefix
		}
	}
	return intent, prefix
}

func setOwner(d *seo.ProviderDecision, controls []seo.OwnerControl, source, route string, asOf time.Time) {
	var matching []seo.OwnerControl
	for _, v := range controls {
		if v.Source == source && routeMatch(v.Prefix, route) > 0 {
			matching = append(matching, v)
		}
	}
	sort.SliceStable(matching, func(i, j int) bool {
		return routeMatch(matching[i].Prefix, route) > routeMatch(matching[j].Prefix, route)
	})
	d.OwnerFreshness = "missing"
	for _, v := range matching {
		observed, _ := time.Parse(time.DateOnly, v.ObservedAt)
		d.Owner = &v
		switch {
		case observed.After(asOf):
			d.OwnerFreshness = "future"
		case observed.AddDate(0, 0, 30).Before(asOf):
			d.OwnerFreshness = "stale"
		case v.Value == "inherit":
			d.OwnerInherited = true
			d.OwnerFreshness = "missing_parent"
			continue
		default:
			d.OwnerFreshness = "fresh"
		}
		break
	}
}

func policyVerdict(intent, state string) string {
	switch {
	case state == "unknown":
		return "unknown"
	case state == "limited" || intent == "unspecified":
		return "review"
	case state == "restricted" && intent == "wanted":
		return "unexpected_denial"
	case state == "allowed" && intent == "excluded":
		return "unexpected_permission"
	default:
		return "matches"
	}
}

func (r *robotsRules) hasGroup(token string) bool {
	for _, group := range r.groups {
		for _, a := range group.agents {
			if strings.EqualFold(a, token) {
				return true
			}
		}
	}
	return false
}

func formatPolicyRule(ok bool, rule, target string) string {
	if rule == "" {
		return ""
	}
	if ok {
		return "allow " + redactedRule(rule, target)
	}
	return "disallow " + redactedRule(rule, target)
}

func (f providerFacts) evaluateRobots(d *seo.ProviderDecision) {
	if f.rules.simulationFailure() != "" {
		d.RobotsState = "unknown"
		return
	}
	token := d.Token
	if token == "Applebot" && !f.rules.hasGroup(token) && f.rules.hasGroup("Googlebot") {
		token = "Googlebot"
	}
	ok, matched := f.rules.decision(f.target, token)
	d.MatchedRule = formatPolicyRule(ok, matched, f.target)
	d.RobotsState = "allowed"
	if !ok {
		d.RobotsState = "restricted"
	}
}

func (f providerFacts) evaluate(d seo.ProviderDecision, date string, preview bool) (string, string) {
	if d.Product == "chatgpt" && d.Purpose == "user" {
		return "unknown", "user_action_robots_not_binding"
	}
	if d.RobotsState == "unknown" {
		return "unknown", f.rules.simulationFailure()
	}
	if d.Product == "google_extended" && preview && date >= "2027-01-01" && !f.rules.hasGroup(d.Token) && strings.HasPrefix(f.shared, "disallow ") {
		return "restricted", "proposed_shared_training_opt_out"
	}
	if d.RobotsState == "restricted" {
		return "restricted", "robots_disallow"
	}
	if d.Product == "bing" && d.Purpose != "search" {
		return f.microsoft(d, date)
	}
	if d.Product == "google_search" || d.Product == "bing" {
		if d.Index == "restricted" {
			return "restricted", "noindex"
		}
		if d.Purpose == "grounding" {
			if d.OwnerFreshness == "fresh" && d.Owner.Value == "exclude" {
				return "restricted", "owner_exclusion"
			}
			if d.Preview == "restricted" {
				return "restricted", "snippet_exclusion"
			}
			if d.OwnerFreshness != "fresh" {
				return "unknown", "owner_" + d.OwnerFreshness
			}
			if d.Preview == "limited" || d.Preview == "partial" {
				return "limited", "snippet_limits"
			}
			if d.Preview != "unrestricted" {
				return "unknown", "snippet_unknown"
			}
		}
		if d.Index != "unrestricted" {
			return "unknown", "index_controls_unknown"
		}
		return "allowed", "no_observed_restriction"
	}
	if f.rules.allowAll {
		return "allowed", "robots_missing"
	}
	if d.MatchedRule != "" {
		return "allowed", "robots_allow"
	}
	return "allowed", "no_matching_rule"
}

func (f providerFacts) microsoft(d seo.ProviderDecision, date string) (string, string) {
	if d.Index == "restricted" {
		return "restricted", "noindex"
	}
	if d.Index != "unrestricted" {
		return "unknown", "page_controls_unknown"
	}
	legacy := f.product.NoArchive || f.product.NoCache
	if date < seo.BingPreferencesBegin || date < seo.BingLegacyEnds && !f.newMS {
		if f.product.NoCache {
			return "limited", "legacy_nocache_review_before_2027_03_01"
		}
		if f.product.NoArchive {
			return "restricted", "legacy_noarchive_review_before_2027_03_01"
		}
		return "allowed", "no_legacy_restriction"
	}
	value := d.PagePreference
	reason := "page_preference"
	if d.Purpose == "training" && value == "" && f.shared != "" {
		value, _, _ = strings.Cut(f.shared, " ")
		reason = "shared_training_preference"
	}
	if d.Purpose == "grounding" && date < seo.BingTransitionEnds && (legacy || d.Owner != nil) {
		switch {
		case d.OwnerFreshness == "fresh" && d.Owner.Value == "recrawled":
			// Owner has confirmed the replacement page setting was discovered.
		case d.OwnerFreshness == "fresh":
			value = d.Owner.Value
			reason = "temporary_owner_preference"
		default:
			return "unknown", "transition_recrawl_unknown"
		}
	}
	switch value {
	case "disallow":
		return "restricted", reason
	case "disallowextended":
		return "limited", "microsoft_only_grounding"
	case "allow":
		return "allowed", reason
	case "":
		return "allowed", "default_allow"
	default:
		return "unknown", "invalid_page_preference"
	}
}
