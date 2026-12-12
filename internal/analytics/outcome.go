package analytics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	outcomeLabel       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)
	outcomePlaceholder = regexp.MustCompile(`(?i)redacted-[a-f0-9]{32}`)
)

// ParseOutcomePlan validates a local experiment description without a clock,
// network or database. The adapter binds paths to the correct site and
// resolves stored observations. Overlap, unequal periods, ambiguous mappings
// and missing observations stay visible to its reviewer.
func ParseOutcomePlan(raw []byte) (seo.OutcomePlan, error) {
	var plan seo.OutcomePlan
	if len(raw) > MaxExportBytes || !utf8.Valid(raw) {
		return plan, errors.New("outcome plan must be UTF-8 and at most 16 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := outcomeKeys(dec, 0, ""); err != nil || dec.Decode(new(any)) != io.EOF {
		return plan, errors.New("expected one outcome plan with unique lowercase keys and nulls only for measurements")
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&plan); err != nil {
		return seo.OutcomePlan{}, errors.New("invalid outcome plan fields or types")
	}
	if err := validateOutcomePlan(&plan); err != nil {
		return seo.OutcomePlan{}, err
	}
	return plan, nil
}

// Go otherwise accepts duplicate or differently cased keys, allowing the
// final spelling to quietly replace an earlier route or numeric label.
func outcomeKeys(dec *json.Decoder, depth int, field string) error {
	if depth > 8 {
		return errors.New("nesting limit")
	}
	token, err := dec.Token()
	if err != nil {
		return err
	}
	if token == nil && field != "count" && field != "denominator" {
		return errors.New("invalid null")
	}
	if field == "before_run_id" {
		n, ok := token.(json.Number)
		if id, err := n.Int64(); !ok || err != nil || id <= 0 {
			return errors.New("invalid before run ID")
		}
	}
	if field == "as_of" && token == "" {
		return errors.New("empty as_of")
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	for dec.More() {
		var name string
		if delim == '{' {
			k, err := dec.Token()
			s, ok := k.(string)
			if err != nil || !ok || s == "" || strings.ToLower(s) != s || seen[s] {
				return errors.New("invalid field name")
			}
			seen[s] = true
			name = s
		}
		if err := outcomeKeys(dec, depth+1, name); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func outcomeDate(raw string) bool {
	d, err := time.Parse(time.DateOnly, raw)
	return err == nil && d.Year() > 0
}

func outcomeID(raw string) bool {
	_, err := netip.ParseAddr(raw)
	return err != nil && outcomeLabel.MatchString(raw)
}

func validateOutcomePlan(p *seo.OutcomePlan) error {
	if p.Version != 1 || p.RunID < 1 || p.BeforeRunID < 0 || p.BeforeRunID == p.RunID || !config.ValidRevision(p.Revision) || p.URLMappingVersion != normalize.Version {
		return fmt.Errorf("outcomes require version 1, distinct positive run IDs, a revision and url_mapping_version %s", normalize.Version)
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil || p.Timezone == "" || p.Timezone == "Local" {
		return errors.New("outcomes require a named timezone")
	}
	for _, w := range []seo.OutcomePeriod{p.Before, p.After} {
		if !outcomeDate(w.Start) || !outcomeDate(w.End) || w.End < w.Start {
			return errors.New("invalid inclusive outcome period")
		}
	}
	if !outcomeDate(p.ReleaseDate) || p.AsOf != "" && (!outcomeDate(p.AsOf) || p.AsOf < p.After.End) {
		return errors.New("invalid release_date or as_of preceding the after period end")
	}
	if len(p.Pairs) < 1 || len(p.Pairs) > 5000 || len(p.Series) > 64 || len(p.Aggregates) > MaxObservationRows {
		return errors.New("expected 1–5000 pairs, up to 64 series and up to 25000 aggregate rows")
	}
	names := map[string]bool{}
	for i := range p.Pairs {
		row := &p.Pairs[i]
		if !outcomeID(row.ID) || names[row.ID] {
			return fmt.Errorf("pair %d: invalid or duplicate id", i+1)
		}
		names[row.ID] = true
		for _, raw := range []*string{&row.Treatment.Before, &row.Treatment.After, &row.Control.Before, &row.Control.After} {
			if err := outcomeURL(raw); err != nil {
				return fmt.Errorf("pair %d: %w", i+1, err)
			}
		}
	}
	names = map[string]bool{}
	ids := map[int64]bool{}
	for i, s := range p.Series {
		if !outcomeID(s.ID) || names[s.ID] || s.BeforeID <= 0 || s.AfterID <= 0 || s.BeforeID == s.AfterID || ids[s.BeforeID] || ids[s.AfterID] {
			return fmt.Errorf("series %d: expected a unique id and distinct positive observation IDs", i+1)
		}
		names[s.ID], ids[s.BeforeID], ids[s.AfterID] = true, true, true
	}
	// The join classifies duplicate cells after site binding and keeps all
	// source rows. A duplicate is never implicitly summed or overwritten.
	for i := range p.Aggregates {
		r := &p.Aggregates[i]
		if err := validateOutcomeAggregate(r); err != nil {
			return fmt.Errorf("aggregate %d: %w", i+1, err)
		}
	}
	return nil
}

func outcomeURL(raw *string) error {
	invalid := errors.New("expected an absolute HTTP(S) URL or root-relative path without credentials, fragments or dot segments")
	v := *raw
	if v == "" || len(v) > 8192 || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "#\\") ||
		strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 || normalize.Redact(v) != v || outcomePlaceholder.MatchString(v) {
		return invalid
	}
	u, err := url.Parse(v)
	if err != nil || u.User != nil {
		return invalid
	}
	if !strings.HasPrefix(v, "/") {
		if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.Contains(u.Hostname(), "%") || strings.HasSuffix(u.Host, ":") {
			return invalid
		}
		if port := u.Port(); port != "" {
			n, e := strconv.ParseUint(port, 10, 16)
			if e != nil || n == 0 {
				return invalid
			}
		}
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return invalid
		}
	}
	for _, field := range strings.FieldsFunc(u.RawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(field, "=")
		test := "?" + name + "=value"
		if normalize.Redact(test) != test {
			return invalid
		}
		if _, err := url.QueryUnescape(field); err != nil {
			return invalid
		}
	}
	key, err := normalize.Normalize(v)
	if err != nil || len(key) > 8192 {
		return invalid
	}
	*raw = key
	return nil
}

func validateOutcomeAggregate(r *seo.OutcomeAggregate) error {
	if err := outcomeURL(&r.Page); err != nil {
		return err
	}
	if (r.Period != "before" && r.Period != "after") || !outcomeID(r.Source) || !outcomeID(r.Scope) {
		return errors.New("invalid period, source or scope")
	}
	if _, err := time.Parse(time.RFC3339, r.RetrievedAt); err != nil {
		return errors.New("retrieved_at must be an RFC3339 timestamp")
	}
	if r.Evidence != "" && (!outcomeID(r.Evidence) || slices.Contains([]string{"unknown", "none", "unverified"}, strings.ToLower(r.Evidence))) {
		return errors.New("expected a local evidence ID")
	}
	// Individual counts remain exactly representable in the report's
	// floating-point measures.
	for _, n := range []*int64{r.Count, r.Denominator} {
		if n != nil && (*n < 0 || *n > 1<<53) {
			return errors.New("measurement outside the supported count range")
		}
	}
	if r.Count != nil && r.Denominator != nil && *r.Count > *r.Denominator {
		return errors.New("count exceeds denominator")
	}
	switch r.Completeness {
	case "complete":
		if r.Count == nil || r.Denominator == nil || r.Evidence == "" {
			return errors.New("complete measurements require count, denominator and evidence")
		}
	case "partial":
		if r.Count == nil && r.Denominator == nil || r.Evidence == "" {
			return errors.New("partial measurements require evidence and at least one count")
		}
	case "suppressed":
		if r.Count != nil {
			return errors.New("a suppressed count must be unavailable")
		}
	case "unknown":
		if r.Count != nil || r.Denominator != nil {
			return errors.New("unknown measurements cannot contain counts")
		}
	default:
		return errors.New("invalid completeness")
	}
	if r.Kind != "delivery" && r.Verification != "" || r.Kind != "branding" && r.Brand != "" {
		return errors.New("classification does not match aggregate kind")
	}
	switch r.Kind {
	case "delivery":
		switch r.Verification {
		case "verified":
			if r.Evidence == "" || !slices.Contains([]string{"verified_bot_feed", "forward_confirmed_dns", "published_ip_ranges"}, r.Method) {
				return errors.New("verified delivery requires evidence and a supported verification method")
			}
		case "user_agent_only", "unknown":
			if r.Method != "" && r.Method != r.Verification {
				return errors.New("inconsistent delivery verification method")
			}
			r.Method = r.Verification
		default:
			return errors.New("delivery requires an explicit verification state")
		}
	case "branding":
		switch r.Brand {
		case "branded", "nonbranded":
			if r.Evidence == "" || !slices.Contains([]string{"brand_dictionary", "provider_filter", "manual_review"}, r.Method) {
				return errors.New("branded slices require evidence and a supported classifier")
			}
		case "unknown":
			if r.Method != "" && r.Method != "unknown" {
				return errors.New("unclassified branding cannot specify a classifier")
			}
			r.Method = "unknown"
		default:
			return errors.New("branding requires an explicit classification")
		}
	case "qualified":
		if r.Method != "" && r.Method != "first_party" && r.Method != "crm" {
			return errors.New("unsupported qualification method")
		}
	case "mentions":
		if r.Method != "" && r.Method != "manual_review" && r.Method != "recorded_answers" {
			return errors.New("unsupported mention method")
		}
	default:
		return errors.New("expected delivery, mentions, qualified or branding")
	}
	return nil
}
