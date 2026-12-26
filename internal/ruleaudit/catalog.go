package ruleaudit

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Frozen code identities from the named revision. Keep removed names in
// this history so that a release cannot quietly drop a parser or control.
const baselineRevision = "fda8690ae1bbe9e56454d48d5372034b5df48326"

var baselineCodes = []string{
	"ai_search_crawler_blocked",
	"ai_training_crawler_blocked",
	"answer_readiness_weak",
	"broken_internal_link",
	"canonical_host_differs",
	"canonical_invalid",
	"canonical_missing",
	"canonical_points_to_different_url",
	"charset_missing",
	"duplicate_content_normalized",
	"duplicate_meta_description",
	"duplicate_title",
	"empty_anchor_text",
	"heading_level_skip",
	"html_lang_missing",
	"internal_link_to_noncanonical_url",
	"internal_link_to_redirect",
	"jsonld_invalid",
	"llms_txt_missing",
	"main_landmark_missing",
	"meta_description_too_long",
	"meta_description_too_short",
	"missing_h1",
	"missing_image_alt",
	"missing_meta_description",
	"missing_title",
	"multiple_h1",
	"multiple_main_landmarks",
	"noindex_robots_meta",
	"og_description_missing",
	"og_image_missing",
	"og_title_missing",
	"raw_markup_pollution",
	"stale_year_in_title",
	"structured_data_missing",
	"template_variable_leak",
	"thin_content",
	"title_too_long",
	"title_too_short",
	"twitter_card_missing",
	"unlabelled_link_element",
	"viewport_missing",
}

// Extend this list when a new control first enters the catalog. A direct
// replacement must itself be an active registered code.
var additions = []string{"canonical_conflict", "canonical_cycle", "canonical_target_broken", "canonical_target_chain", "canonical_target_redirect", "canonical_target_return", "invalid_hreflang", "meta_refresh_loop", "meta_refresh_redirect", "multiple_titles", "nosnippet", "page_alias", "placeholder_only_field", "script_only_content", "search_crawler_blocked", "unlabelled_form_field", "unnamed_button", "x_robots_noindex"}

type Retirement struct {
	Code        string `json:"code"`
	RetiredIn   string `json:"retired_in"`
	Replacement string `json:"replacement,omitempty"`
	Reason      string `json:"reason"`
	Migration   string `json:"migration"`
}

// Only a reviewed source change may retire a rule or define an alias.
// Past findings always retain their original code and version.
var retirements = []Retirement{}

type Catalog struct {
	BaselineRevision string       `json:"baseline_revision"`
	BaselineVersion  string       `json:"baseline_version"`
	BaselineCount    int          `json:"baseline_count"`
	Version          string       `json:"version"`
	Digest           string       `json:"sha256"`
	Active           int          `json:"active"`
	Added            []string     `json:"added"`
	Retired          []Retirement `json:"retired"`
}

func issueVersion(raw string) int {
	const prefix = "extraction-issues-v"
	n, err := strconv.Atoi(strings.TrimPrefix(raw, prefix))
	if err != nil || n < 1 || raw != prefix+strconv.Itoa(n) {
		return 0
	}
	return n
}

func ruleCatalog(defs []seo.IssueRuleDefinition, changes []Retirement) (Catalog, error) {
	c := Catalog{
		BaselineRevision: baselineRevision, BaselineVersion: "extraction-issues-v11", BaselineCount: len(baselineCodes),
		Version: extract.DefaultIssueRuleVersion, Active: len(defs), Added: []string{},
		Retired: append([]Retirement{}, changes...),
	}
	current := issueVersion(c.Version)
	if current <= 0 {
		return c, errors.New("invalid extraction rule version")
	}
	baseline, known, active, ended := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, code := range baselineCodes {
		baseline[code] = true
	}
	for _, codes := range [][]string{baselineCodes, additions} {
		for _, code := range codes {
			if code == "" || known[code] {
				return c, errors.New("empty or duplicate rule history entry")
			}
			known[code] = true
		}
	}
	for _, d := range defs {
		if active[d.Code] || !known[d.Code] {
			return c, fmt.Errorf("unregistered or duplicate catalog rule %q", d.Code)
		}
		active[d.Code] = true
		if !baseline[d.Code] {
			c.Added = append(c.Added, d.Code)
		}
	}
	for _, r := range changes {
		v := issueVersion(r.RetiredIn)
		if !known[r.Code] || active[r.Code] || ended[r.Code] || v <= issueVersion(c.BaselineVersion) || v > current ||
			!reviewText(r.Reason) || !reviewText(r.Migration) || r.Replacement != "" && !active[r.Replacement] {
			return c, fmt.Errorf("invalid retirement or inactive replacement for %q", r.Code)
		}
		ended[r.Code] = true
	}
	for _, codes := range [][]string{baselineCodes, additions} {
		for _, code := range codes {
			if !active[code] && !ended[code] {
				return c, fmt.Errorf("missing retirement for %q", code)
			}
		}
	}
	slices.Sort(c.Added)
	slices.SortFunc(c.Retired, func(a, b Retirement) int { return strings.Compare(a.Code, b.Code) })
	b, err := json.Marshal(defs)
	if err != nil {
		return c, err
	}
	c.Digest = fmt.Sprintf("%x", sha256.Sum256(b))
	return c, nil
}
