package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var intentID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ParseIntentPlan rejects ambiguous approvals and links each URL to the
// measured origin. No file can specify a remote source or credentials.
func ParseIntentPlan(raw []byte, baseURL string) (seo.IntentPlan, error) {
	var p seo.IntentPlan
	errPlan := fmt.Errorf("expected one v1 intent plan up to 256 KiB with 1–128 reviews and unique, known fields")
	if len(raw) > 256<<10 || !utf8.Valid(raw) || !strictReviewJSON(json.NewDecoder(bytes.NewReader(raw)), 0, "") {
		return p, errPlan
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || p.Version != 1 || len(p.Reviews) == 0 || len(p.Reviews) > 128 {
		return p, errPlan
	}
	base, ok := httpURL(baseURL)
	if !ok {
		return p, fmt.Errorf("invalid intent run origin")
	}
	origin, err := normalize.Normalize(base.Scheme + "://" + base.Host)
	if err != nil {
		return p, fmt.Errorf("invalid intent run origin")
	}
	ids := map[string]bool{}
	sets := map[int64]bool{}
	for i := range p.Reviews {
		r := &p.Reviews[i]
		if !intentID.MatchString(r.ID) || ids[r.ID] {
			return p, fmt.Errorf("review %d requires a unique ID", i+1)
		}
		ids[r.ID] = true
		if id := r.ObservationID; id != nil {
			sets[*id] = true
			if *id < 1 || len(sets) > 16 {
				return p, fmt.Errorf("specify up to 16 positive observation IDs")
			}
		}
		if !intentText(r.Query) || !intentText(r.Owner) || !intentText(r.Retest) {
			return p, fmt.Errorf("review %d requires query, owner and retest", i+1)
		}
		if r.ApprovedVariant != (r.VariantReason != "") || r.VariantReason != "" && !intentText(r.VariantReason) {
			return p, fmt.Errorf("review %d requires a reason exactly when the variant is approved", i+1)
		}
		for _, g := range []*seo.IntentGoal{&r.Left, &r.Right} {
			target, ok := intentURL(g.URL, origin)
			if !ok || !intentText(g.Audience) || !intentText(g.Intent) {
				return p, fmt.Errorf("review %d requires in-origin URLs, audience and intent for both pages", i+1)
			}
			g.URL = target
		}
		if r.Left.URL == r.Right.URL {
			return p, fmt.Errorf("review %d requires two distinct URLs", i+1)
		}
	}
	return p, nil
}

func intentText(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && len(s) <= 512 && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}

func intentURL(raw, origin string) (string, bool) {
	if len(raw) > 4096 || raw == "" || strings.ContainsAny(raw, "# \\\t\r\n") || strings.HasPrefix(raw, "//") || normalize.RedactURL(raw) != raw {
		return "", false
	}
	if strings.HasPrefix(raw, "/") {
		raw = strings.TrimSuffix(origin, "/") + raw
	}
	u, ok := httpURL(raw)
	if !ok || strings.Contains("/"+u.Path+"/", "/../") || strings.Contains("/"+u.Path+"/", "/./") {
		return "", false
	}
	key, err := normalize.Normalize(raw)
	return key, err == nil && strings.HasPrefix(key, origin)
}

// Decoder.DisallowUnknownFields alone accepts null and repeated keys.
// Reject both before a later field could replace an owner's decision.
func strictReviewJSON(d *json.Decoder, depth int, field string) bool {
	item, err := d.Token()
	if depth > 6 || err != nil || item == nil {
		return false
	}
	delim, collection := item.(json.Delim)
	if !collection {
		return true
	}
	seen := map[string]bool{}
	// Bound collections before the typed decoder allocates structs. A small
	// malformed recording can otherwise contain millions of empty trials.
	remaining := 5000
	switch {
	case delim == '{':
		remaining = 64
	case field == "citations":
		remaining = 24
	case field == "reviews":
		remaining = 128
	}
	for d.More() {
		if remaining == 0 {
			return false
		}
		remaining--
		var child string
		if delim == '{' {
			v, err := d.Token()
			key, ok := v.(string)
			if err != nil || !ok || key != strings.ToLower(key) || seen[key] {
				return false
			}
			seen[key] = true
			child = key
		}
		if !strictReviewJSON(d, depth+1, child) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

// IntentDemand compares only rows from a single page breakdown filtered by
// one exact query. Independent query totals and page totals cannot be joined.
func IntentDemand(domain, version string, set seo.StoredObservations, requests []seo.IntentRequest) (map[string]seo.IntentDemand, error) {
	s := set.ObservationSet
	if s.Source != "gsc" || s.Scope != "overall" || s.Type != "web" || s.Grain != "page" || s.Aggregation != "byPage" || s.Filters["query"] == "" || s.Filters["page"] != "" {
		return nil, fmt.Errorf("observation %d requires GSC overall web byPage results with page grain, one exact query filter and no page filter", set.ID)
	}
	if version != normalize.Version || s.URLMappingVersion != version {
		return nil, fmt.Errorf("observation %d and run must use the current URL mapping", set.ID)
	}
	// Reuse import validation for stored data before inspecting any row.
	b, err := json.Marshal(s)
	if err != nil || len(b) > MaxExportBytes {
		return nil, fmt.Errorf("invalid or oversized observation %d", set.ID)
	}
	s, err = ParseObservations(domain, b, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid stored observation %d", set.ID)
	}
	pages := make(map[string]seo.IntentMetrics, len(s.Rows))
	for _, r := range s.Rows {
		key, err := normalize.Normalize(r.Page)
		if _, exists := pages[key]; err != nil || exists || strings.Contains(r.Page, "#") {
			return nil, fmt.Errorf("observation %d has ambiguous page identities", set.ID)
		}
		m := seo.IntentMetrics{State: "observed", Impressions: r.Impressions, Clicks: r.Clicks}
		if r.Impressions == nil {
			m.State = "impressions_unavailable"
		}
		pages[key] = m
	}
	measure := func(key string) seo.IntentMetrics {
		if s.Completeness == "suppressed" || s.Completeness == "unknown" {
			return seo.IntentMetrics{State: s.Completeness}
		}
		if m, ok := pages[key]; ok {
			return m
		}
		return seo.IntentMetrics{State: "page_missing"}
	}
	out := make(map[string]seo.IntentDemand, len(requests))
	for _, r := range requests {
		if r.ObservationID == nil || *r.ObservationID != set.ID || s.Filters["query"] != r.Query {
			return nil, fmt.Errorf("review %s must match the observation ID and exact query filter", r.ID)
		}
		if !underProperty(r.Left.URL, s.PropertyID) || !underProperty(r.Right.URL, s.PropertyID) {
			return nil, fmt.Errorf("review %s includes a page outside this property", r.ID)
		}
		d := seo.IntentDemand{Window: &s.ObservationWindow, Revision: s.Revision, RetrievedAt: s.RetrievedAt, Completeness: s.Completeness, Left: measure(r.Left.URL), Right: measure(r.Right.URL)}
		switch {
		case s.Completeness == "suppressed" || s.Completeness == "unknown":
			d.State = s.Completeness
		case d.Left.State == "page_missing" || d.Right.State == "page_missing":
			d.State = "page_missing"
		case d.Left.Impressions == nil || d.Right.Impressions == nil:
			d.State = "impressions_unavailable"
		case *d.Left.Impressions == 0 || *d.Right.Impressions == 0:
			d.State = "zero_on_one_or_both"
		default:
			d.State = "shared_impressions"
		}
		out[r.ID] = d
	}
	return out, nil
}
