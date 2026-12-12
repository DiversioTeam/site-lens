// Package ruleaudit reviews owner-supplied aggregate labels against the
// compiled rule registry. It has no clock, storage or network dependency.
package ruleaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type plan struct {
	Version          int             `json:"version"`
	Quarter          string          `json:"quarter"`
	AsOf             string          `json:"as_of"`
	EvidenceType     string          `json:"evidence_type"`
	RuleVersion      string          `json:"rule_version"`
	ProviderRegistry string          `json:"provider_registry,omitempty"`
	Rules            []Sample        `json:"rules"`
	Providers        []ProviderCheck `json:"provider_checks,omitempty"`
}

// Required counts use pointers to distinguish an observed zero from a
// missing input. A missing optional study leaves its measures unavailable.
type Sample struct {
	Code           string    `json:"code"`
	Evidence       string    `json:"evidence"`
	TP             *int64    `json:"tp"`
	FP             *int64    `json:"fp"`
	TN             *int64    `json:"tn"`
	FN             *int64    `json:"fn"`
	Unjudged       *int64    `json:"unjudged"`
	MissesReviewed *int64    `json:"misses_reviewed,omitempty"`
	Templates      *int64    `json:"templates,omitempty"`
	Locales        *int64    `json:"locales,omitempty"`
	Fixes          *Times    `json:"fixes,omitempty"`
	Adoption       *Adoption `json:"adoption,omitempty"`
}
type Times struct {
	Eligible *int64 `json:"eligible"`
	Minutes  []int  `json:"minutes"`
}
type Adoption struct {
	Eligible *int64 `json:"eligible"`
	Applied  *int64 `json:"applied"`
}

type ProviderCheck struct {
	Product   string `json:"product"`
	Purpose   string `json:"purpose"`
	Token     string `json:"token"`
	CheckedOn string `json:"checked_on"`
	State     string `json:"state"`
	Evidence  string `json:"evidence"`
	Note      string `json:"note"`
}

type ProviderResult struct {
	ProviderCheck
	Reference      string `json:"reference"`
	RegistryStatus string `json:"registry_status"`
}

type RuleResult struct {
	Sample
	Title           string            `json:"title"`
	Severity        seo.IssueSeverity `json:"severity"`
	Category        seo.IssueCategory `json:"category"`
	Judged          int64             `json:"judged"`
	Flagged         int64             `json:"flagged"`
	ActualPositives int64             `json:"actual_positives"`
	Precision       *float64          `json:"precision"`
	Recall          *float64          `json:"recall"`
	MissRate        *float64          `json:"miss_rate"`
	MedianMinutes   *float64          `json:"median_fix_minutes"`
	P90Minutes      *int              `json:"p90_fix_minutes"`
	AdoptionRate    *float64          `json:"adoption_rate"`
	Advice          []string          `json:"advice"`
}

type Result struct {
	Version          int              `json:"version"`
	Quarter          string           `json:"quarter"`
	AsOf             string           `json:"as_of"`
	EvidenceType     string           `json:"evidence_type"`
	InputHash        string           `json:"input_sha256"`
	Catalog          Catalog          `json:"catalog"`
	Rules            []RuleResult     `json:"rules"`
	Unmeasured       []string         `json:"unmeasured"`
	ProviderRegistry string           `json:"provider_registry"`
	ProviderHash     string           `json:"provider_registry_sha256"`
	ProviderChecks   []ProviderResult `json:"provider_checks"`
	Warnings         []string         `json:"warnings"`
}

var (
	receipt     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)
	quarterName = regexp.MustCompile(`^[0-9]{4}-Q[1-4]$`)
)

func reviewText(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && len(s) <= 512 && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}

func count(n *int64) bool { return n != nil && *n >= 0 && *n <= 1_000_000_000 }
func fraction(n, d int64) *float64 {
	if d == 0 {
		return nil
	}
	return new(float64(n) / float64(d))
}

func evaluateSample(s Sample) (RuleResult, error) {
	d, ok := extract.IssueRuleDefinition(s.Code)
	var row RuleResult
	if !ok || d.Code != s.Code || !receipt.MatchString(s.Evidence) || !count(s.TP) || !count(s.FP) || !count(s.TN) || !count(s.FN) || !count(s.Unjudged) {
		return row, errors.New("expected an active code, evidence ID and explicit tp, fp, tn, fn and unjudged counts")
	}
	flagged, positives := *s.TP+*s.FP, *s.TP+*s.FN
	judged := flagged + *s.TN + *s.FN
	if judged == 0 || s.MissesReviewed != nil && (!count(s.MissesReviewed) || *s.MissesReviewed > *s.FN) {
		return row, errors.New("empty labelled sample or impossible reviewed miss count")
	}
	for _, n := range []*int64{s.Templates, s.Locales} {
		if n != nil && (*n < 1 || *n > judged) {
			return row, errors.New("invalid template or locale count")
		}
	}
	row = RuleResult{
		Sample: s, Title: d.Title, Category: d.Category, Severity: d.Severity,
		Judged: judged, Flagged: flagged, ActualPositives: positives,
		Precision: fraction(*s.TP, flagged), Recall: fraction(*s.TP, positives), MissRate: fraction(*s.FN, positives),
	}
	note := func(s string) { row.Advice = append(row.Advice, s) }
	if flagged < 100 {
		note("expand_flagged_sample")
	}
	if row.Precision == nil {
		note("precision_unavailable")
	} else if *s.TP*100 < 98*flagged {
		note("review_false_positives")
	}
	if positives == 0 {
		note("recall_unavailable")
	}
	if *s.FN > 0 {
		note("add_missed_cases_to_tests")
		if s.MissesReviewed == nil || *s.MissesReviewed != *s.FN {
			note("review_remaining_misses")
		}
	}
	if *s.Unjudged > 0 {
		note("resolve_unjudged_cases")
	}
	if s.Templates == nil || *s.Templates < 2 || s.Locales == nil || *s.Locales < 2 {
		note("check_template_and_language_coverage")
	}
	if f := s.Fixes; f != nil {
		if !count(f.Eligible) || f.Minutes == nil || int64(len(f.Minutes)) > *f.Eligible {
			return row, errors.New("invalid eligible fix count or missing minutes")
		}
		times := slices.Clone(f.Minutes)
		for _, v := range times {
			if v < 0 || v > 1_000_000_000 {
				return row, errors.New("invalid fix duration")
			}
		}
		slices.Sort(times)
		if n := len(times); n > 0 {
			row.MedianMinutes = new((float64(times[(n-1)/2]) + float64(times[n/2])) / 2)
			row.P90Minutes = new(times[(9*n-1)/10])
		}
		if int64(len(times)) < *f.Eligible {
			note("check_unresolved_fix_times")
		}
	}
	if row.MedianMinutes == nil {
		note("fix_time_unavailable")
	}
	if a := s.Adoption; a != nil {
		if !count(a.Eligible) || !count(a.Applied) || *a.Applied > *a.Eligible {
			return row, errors.New("invalid adoption population")
		}
		row.AdoptionRate = fraction(*a.Applied, *a.Eligible)
	}
	if row.AdoptionRate == nil {
		note("adoption_unavailable")
	}
	if d.Category == seo.IssueCategoryAIGEO {
		note("confirm_owner_intent_and_provider_policy")
	}
	if len(row.Advice) == 0 {
		note("independent_review_required")
	}
	return row, nil
}

// Evaluate checks the versioned inputs against both source-owned catalogs.
// Thresholds describe areas for investigation. They never alter severity,
// score weights, provider rules, or release gates.
func Evaluate(raw []byte) (*Result, error) {
	var p plan
	dec := json.NewDecoder(bytes.NewReader(raw))
	if len(raw) > 1<<20 || !utf8.Valid(raw) || !validShape(dec, 0, "") || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one review object up to 1 MiB with unique fields")
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || p.Version != 1 || p.RuleVersion != extract.DefaultIssueRuleVersion || p.Rules == nil || !slices.Contains([]string{"synthetic", "reviewed"}, p.EvidenceType) {
		return nil, fmt.Errorf("expected version 1, rule_version %s, evidence_type synthetic or reviewed and a rules array", extract.DefaultIssueRuleVersion)
	}
	if !quarterName.MatchString(p.Quarter) {
		return nil, errors.New("quarter requires YYYY-Q1 through YYYY-Q4")
	}
	asOf, err := time.Parse(time.DateOnly, p.AsOf)
	if err != nil || asOf.Year() == 0 || p.Quarter != fmt.Sprintf("%04d-Q%d", asOf.Year(), (int(asOf.Month())-1)/3+1) {
		return nil, errors.New("as_of must fall within the selected quarter")
	}
	defs := extract.IssueRuleDefinitions()
	c, err := ruleCatalog(defs, retirements)
	if err != nil {
		return nil, err
	}
	reg := seo.ProviderRegistry()
	if (p.ProviderRegistry != "" || len(p.Providers) > 0) && p.ProviderRegistry != seo.ProviderRegistryVersion {
		return nil, errors.New("provider checks require the current provider_registry")
	}
	a := &Result{
		Version: 1, Quarter: p.Quarter, AsOf: p.AsOf, EvidenceType: p.EvidenceType,
		InputHash: fmt.Sprintf("%x", sha256.Sum256(raw)), Catalog: c,
		Rules: []RuleResult{}, Unmeasured: []string{},
		ProviderRegistry: seo.ProviderRegistryVersion, ProviderHash: seo.ProviderRegistryHash(reg),
		ProviderChecks: []ProviderResult{}, Warnings: []string{},
	}
	warn := func(s string) { a.Warnings = append(a.Warnings, s) }
	if p.EvidenceType == "synthetic" {
		warn("synthetic_example_only")
	}
	if asOf.AddDate(0, 0, 1).Month() == asOf.Month() || int(asOf.Month())%3 != 0 {
		warn("partial_quarter")
	}
	if p.AsOf >= seo.ProviderRegistryReview {
		warn("registry_review_due")
	}
	seen := map[string]bool{}
	for i, s := range p.Rules {
		if seen[s.Code] {
			return nil, fmt.Errorf("rule %d duplicates an earlier sample", i+1)
		}
		row, err := evaluateSample(s)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
		a.Rules = append(a.Rules, row)
		seen[s.Code] = true
	}
	slices.SortFunc(a.Rules, func(x, y RuleResult) int { return strings.Compare(x.Code, y.Code) })
	for _, d := range defs {
		if !seen[d.Code] {
			a.Unmeasured = append(a.Unmeasured, d.Code)
		}
	}
	slices.Sort(a.Unmeasured)
	if len(a.Unmeasured) > 0 {
		warn("unmeasured_rules")
	}
	keys := map[[3]string]bool{}
	for i, v := range p.Providers {
		key := [3]string{v.Product, v.Purpose, v.Token}
		idx := slices.IndexFunc(reg, func(d seo.ProviderDefinition) bool { return key == [3]string{d.Product, d.Purpose, d.Token} })
		when, err := time.Parse(time.DateOnly, v.CheckedOn)
		if idx < 0 || keys[key] || err != nil || when.After(asOf) || when.Year() != asOf.Year() || (when.Month()-1)/3 != (asOf.Month()-1)/3 ||
			!slices.Contains([]string{"changed", "unchanged", "uncertain"}, v.State) || !reviewText(v.Note) || !receipt.MatchString(v.Evidence) {
			return nil, fmt.Errorf("provider check %d requires a unique registered product, purpose and token, an in-quarter date, state, note and receipt", i+1)
		}
		keys[key] = true
		a.ProviderChecks = append(a.ProviderChecks, ProviderResult{v, reg[idx].Source, reg[idx].Status})
		if v.State != "unchanged" && !slices.Contains(a.Warnings, "review_provider_changes") {
			warn("review_provider_changes")
		}
	}
	if len(keys) < len(reg) {
		warn("incomplete_provider_review")
	}
	return a, nil
}

// Reject duplicate keys, nulls and large or nested collections before
// allocating the typed records. Absent optional blocks denote missing data.
func validShape(dec *json.Decoder, depth int, field string) bool {
	tok, err := dec.Token()
	if err != nil || depth > 7 || tok == nil {
		return false
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return true
	}
	remaining := 64
	if delim == '[' {
		remaining = 256
		if field == "minutes" {
			remaining = 10000
		}
	}
	seen := map[string]bool{}
	for dec.More() {
		if remaining == 0 {
			return false
		}
		remaining--
		k := ""
		if delim == '{' {
			raw, err := dec.Token()
			name, ok := raw.(string)
			if err != nil || !ok || name != strings.ToLower(name) || seen[name] {
				return false
			}
			k = name
			seen[k] = true
		}
		if !validShape(dec, depth+1, k) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}
