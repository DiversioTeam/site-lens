package analytics

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // CLI users may not have timezone files installed.

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
	"golang.org/x/net/publicsuffix"
)

const (
	MaxExportBytes     = 16 << 20
	MaxObservationRows = 25000
)

// ReadExport bounds both local files and HTTP response bodies. Never import a
// truncated prefix as a complete observation.
func ReadExport(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxExportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxExportBytes {
		return nil, fmt.Errorf("export exceeds %d bytes", MaxExportBytes)
	}
	return data, nil
}

// ParseObservations uses one provider-specific response decoder for saved
// exports and the optional read-only connector. No raw response is persisted.
func ParseObservations(domain string, manifest, export []byte) (seo.ObservationSet, error) {
	s, err := parseManifest(domain, manifest)
	if err != nil {
		return s, err
	}
	return decodeRows(s, export)
}

func parseManifest(domain string, raw []byte) (seo.ObservationSet, error) {
	var s seo.ObservationSet
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil || d.Decode(new(any)) != io.EOF {
		return s, fmt.Errorf("expected one versioned observation manifest with known fields")
	}
	if s.Version != 1 || s.Revision < 1 {
		return s, fmt.Errorf("observations require version 1 and a positive revision")
	}
	if s.URLMappingVersion != "" && s.URLMappingVersion != normalize.Version {
		return s, fmt.Errorf("unsupported URL mapping version")
	}
	s.URLMappingVersion = normalize.Version
	start, err := time.Parse(time.DateOnly, s.PeriodStart)
	end, endErr := time.Parse(time.DateOnly, s.PeriodEnd)
	if err != nil || endErr != nil || end.Before(start) {
		return s, fmt.Errorf("invalid observation period")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "" || s.Timezone == "Local" {
		return s, fmt.Errorf("specify a named reporting timezone")
	}
	if !slices.Contains([]string{"complete", "partial", "suppressed", "unknown"}, s.Completeness) {
		return s, fmt.Errorf("completeness must be complete, partial, suppressed or unknown")
	}
	if err := checkProperty(domain, s.PropertyID); err != nil {
		return s, err
	}
	if s.Source != "inspection" && s.InspectionURL != "" {
		return s, fmt.Errorf("inspection_url requires inspection source")
	}
	if s.Aggregation != "" && (s.Source != "gsc" || !slices.Contains([]string{"byProperty", "byPage"}, s.Aggregation)) {
		return s, fmt.Errorf("aggregation requires Google byProperty or byPage")
	}
	if s.Aggregation == "byProperty" && (s.Grain == "page" || s.Filters["page"] != "" || s.Type == "discover" || s.Type == "googleNews") {
		return s, fmt.Errorf("byProperty is unavailable for page groups, page filters, Discover and Google News")
	}
	switch s.Source {
	case "gsc":
		if s.Timezone != "America/Los_Angeles" {
			return s, fmt.Errorf("GSC uses America/Los_Angeles")
		}
		if !slices.Contains([]string{"web", "webMultimodal", "image", "video", "news", "googleNews", "discover"}, s.Type) || !slices.Contains([]string{"property", "page", "query"}, s.Grain) {
			return s, fmt.Errorf("unsupported Google search type or grain")
		}
		switch s.Scope {
		case "generativeAi":
			if s.PeriodStart < "2026-05-18" || !slices.Contains([]string{"web", "webMultimodal", "discover"}, s.Type) || s.Grain == "query" || s.Filters["query"] != "" {
				return s, fmt.Errorf("generativeAi requires web, webMultimodal or discover since 2026-05-18 and has no query dimension")
			}
		case "overall":
			if (s.Type == "discover" || s.Type == "googleNews") && (s.Grain == "query" || s.Filters["query"] != "") {
				return s, fmt.Errorf("search type has no query dimension")
			}
		default:
			return s, fmt.Errorf("GSC scope must be overall or generativeAi")
		}
	case "inspection":
		if s.Scope != "indexed" || s.Type != "index" || s.Grain != "page" || s.PeriodStart != s.PeriodEnd || len(s.Filters) != 0 || !underProperty(s.InspectionURL, s.PropertyID) {
			return s, fmt.Errorf("inspection requires indexed/index, page grain, one date and an in-property inspection_url")
		}
	case "bing":
		if s.Scope != "ai" || s.Type != "citations" || !slices.Contains([]string{"property", "page", "query"}, s.Grain) {
			return s, fmt.Errorf("Bing supports ai/citations by property, page or grounding query")
		}
	case "web":
		if s.Scope != "visits" || s.Type != "aggregate" || !slices.Contains([]string{"property", "page", "page_source"}, s.Grain) {
			return s, fmt.Errorf("web supports visits/aggregate by property, page or page_source")
		}
	default:
		return s, fmt.Errorf("observation source must be gsc, inspection, bing or web")
	}
	for k, v := range s.Filters {
		if !slices.Contains([]string{"page", "query", "country", "device"}, k) || strings.TrimSpace(v) == "" || normalize.Redact(v) != v {
			return s, fmt.Errorf("expected exact, non-sensitive page, query, country or device filters")
		}
		if k == "page" && !underProperty(v, s.PropertyID) {
			return s, fmt.Errorf("page filter outside property")
		}
		if k == "query" && s.Source == "web" {
			return s, fmt.Errorf("aggregate visits cannot be filtered by a search query")
		}
	}
	return s, nil
}

func httpURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// Bind provider properties to the local site. Never infer or create a new
// property on an unmatched import. A domain property covers its subdomains.
func checkProperty(domain, property string) error {
	if domain != "" {
		if root, ok := strings.CutPrefix(property, "sc-domain:"); ok {
			if _, err := publicsuffix.EffectiveTLDPlusOne(root); err == nil && root == strings.ToLower(root) && !strings.ContainsAny(root, " /:?#@") &&
				(strings.EqualFold(root, domain) || strings.HasSuffix(strings.ToLower(domain), "."+root)) {
				return nil
			}
		} else if u, ok := httpURL(property); ok && strings.EqualFold(domain, u.Host) && strings.HasSuffix(property, "/") && u.RawQuery == "" && !u.ForceQuery && !strings.Contains(property, "#") {
			return nil
		}
	}
	return fmt.Errorf("property_id must be a URL prefix or sc-domain property covering the selected site")
}

func underProperty(raw, property string) bool {
	u, ok := httpURL(raw)
	if !ok {
		return false
	}
	if domain, ok := strings.CutPrefix(property, "sc-domain:"); ok {
		return strings.EqualFold(u.Hostname(), domain) || strings.HasSuffix(strings.ToLower(u.Hostname()), "."+domain)
	}
	return strings.HasPrefix(raw, property)
}

func decodeRows(s seo.ObservationSet, export []byte) (seo.ObservationSet, error) {
	if _, err := time.Parse(time.RFC3339, s.RetrievedAt); err != nil {
		return s, fmt.Errorf("retrieved_at must include an RFC3339 timestamp and offset")
	}
	s.InspectionURL = normalize.RedactURL(s.InspectionURL)
	if export != nil {
		if s.Rows != nil {
			return s, fmt.Errorf("choose inline rows or an export, not both")
		}
		var err error
		switch s.Source {
		case "gsc":
			s.Rows, err = searchRows(&s, export)
		case "inspection":
			s.Rows, err = inspectionRows(s, export)
		case "web", "bing":
			s.Rows, err = csvRows(s, export)
		}
		if err != nil {
			return s, err
		}
	}
	if s.Rows == nil || len(s.Rows) > MaxObservationRows || ((s.Grain == "property" || s.Source == "inspection") && len(s.Rows) > 1) {
		return s, fmt.Errorf("rows must be an array within the requested grain and row limit")
	}
	if s.Source == "inspection" && len(s.Rows) != 1 {
		return s, fmt.Errorf("expected one inspection result")
	}
	for i := range s.Rows {
		if err := checkRow(s, &s.Rows[i]); err != nil {
			return s, fmt.Errorf("row %d: %w", i+1, err)
		}
	}
	slices.SortFunc(s.Rows, func(a, b seo.Observation) int {
		return cmp.Or(strings.Compare(a.Page, b.Page), strings.Compare(a.Query, b.Query), strings.Compare(a.SessionSource, b.SessionSource))
	})
	for i := 1; i < len(s.Rows); i++ {
		if s.Rows[i-1].ObservationKey == s.Rows[i].ObservationKey {
			return s, fmt.Errorf("duplicate observation key")
		}
	}
	return s, nil
}

func checkRow(s seo.ObservationSet, r *seo.Observation) error {
	r.Page = normalize.RedactURL(strings.TrimSpace(r.Page))
	r.Query = normalize.Redact(strings.TrimSpace(r.Query))
	r.SessionSource = normalize.Redact(strings.TrimSpace(r.SessionSource))
	if (r.Page != "") != (s.Grain == "page" || s.Grain == "page_source") || (r.Query != "") != (s.Grain == "query") || (r.SessionSource != "") != (s.Grain == "page_source") {
		return fmt.Errorf("row dimensions do not match grain")
	}
	if r.Page != "" && !underProperty(r.Page, s.PropertyID) {
		return fmt.Errorf("page outside property")
	}
	for _, n := range []*int64{r.Clicks, r.Impressions, r.Citations, r.Sessions, r.ActiveUsers, r.Views} {
		if n != nil && *n < 0 {
			return fmt.Errorf("negative count")
		}
	}
	for _, n := range []*float64{r.CTR, r.Position, r.CitationShare, r.AvgCitedPages, r.KeyEvents} {
		if n != nil && (*n < 0 || math.IsInf(*n, 0) || math.IsNaN(*n)) {
			return fmt.Errorf("invalid measurement")
		}
	}
	if err := searchRange(r.Clicks, r.Impressions, r.CTR, r.Position); err != nil {
		return err
	}
	if r.CitationShare != nil && *r.CitationShare > 1 {
		return fmt.Errorf("rates must be fractions")
	}
	search := r.Clicks != nil || r.Impressions != nil || r.CTR != nil || r.Position != nil
	bing := r.Citations != nil || r.CitationShare != nil || r.AvgCitedPages != nil
	web := r.Sessions != nil || r.ActiveUsers != nil || r.Views != nil || r.KeyEvents != nil
	if search && s.Source != "gsc" || bing && s.Source != "bing" || web && s.Source != "web" || (r.Inspection != nil) != (s.Source == "inspection") {
		return fmt.Errorf("measurements do not belong to the declared source")
	}
	if !search && !bing && !web && r.Inspection == nil && s.Completeness == "complete" {
		return fmt.Errorf("complete row has no measurements")
	}
	if r.Position != nil && (s.Scope == "generativeAi" || s.Type == "discover" || s.Type == "googleNews") {
		return fmt.Errorf("position unavailable for this search scope")
	}
	if r.CitationShare != nil && s.Grain != "query" || r.AvgCitedPages != nil && s.Grain != "property" {
		return fmt.Errorf("citation metric unavailable for this grain")
	}
	if r.Impressions != nil {
		if *r.Impressions == 0 {
			r.CTR = nil
		} else if r.Clicks != nil {
			r.CTR = new(float64(*r.Clicks) / float64(*r.Impressions))
		}
	}
	if q := r.Inspection; q != nil {
		if r.Page != s.InspectionURL || q.Verdict == "" {
			return fmt.Errorf("inspection requires matching page and index verdict")
		}
		if q.LastCrawlTime != "" {
			if _, err := time.Parse(time.RFC3339, q.LastCrawlTime); err != nil {
				return fmt.Errorf("invalid last crawl time")
			}
		}
		for _, c := range []*string{&q.UserCanonical, &q.GoogleCanonical} {
			if *c != "" {
				value, err := normalize.Normalize(*c)
				if _, ok := httpURL(*c); !ok || err != nil {
					return fmt.Errorf("invalid canonical URL")
				}
				*c = value
			}
		}
		q.CoverageState = normalize.Redact(q.CoverageState)
	}
	return nil
}

// searchRange refuses numbers that no search report can hold.
func searchRange(clicks, impressions *int64, ctr, position *float64) error {
	switch {
	case clicks != nil && impressions != nil && *clicks > *impressions:
		return fmt.Errorf("clicks exceed impressions")
	case ctr != nil && (*ctr < 0 || *ctr > 1):
		return fmt.Errorf("rates must be fractions, such as 0.03 for 3%%")
	case position != nil && (*position < 0 || *position > 0 && *position < 1):
		return fmt.Errorf("the first position is 1")
	}
	return nil
}
