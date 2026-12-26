package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ObservationProvider reads data only on explicit request. No endpoint or
// token source can be configured by the input manifest.
type ObservationProvider interface {
	Fetch(ctx context.Context, domain string, manifest []byte) (seo.ObservationSet, error)
}

type googleReader struct {
	token     string
	transport http.RoundTripper
	now       func() time.Time
}

func NewGoogleReader(token string) ObservationProvider {
	return &googleReader{token: token, now: time.Now}
}

func (g *googleReader) Fetch(ctx context.Context, domain string, manifest []byte) (seo.ObservationSet, error) {
	s, err := parseManifest(domain, manifest)
	if err != nil {
		return s, err
	}
	if g.token == "" {
		return s, fmt.Errorf("explicit read-only access token required")
	}
	if s.Rows != nil || s.RetrievedAt != "" {
		return s, fmt.Errorf("remove rows and retrieved_at from the fetch manifest")
	}
	// Inspection has no historical date selector. Reject a stale manifest
	// before spending quota on an observation it cannot supply.
	retrieved := g.now()
	var endpoint string
	var request map[string]any
	switch s.Source {
	case "gsc":
		endpoint = "https://www.googleapis.com/webmasters/v3/sites/" + url.PathEscape(s.PropertyID) + "/searchAnalytics/query"
		request = map[string]any{"startDate": s.PeriodStart, "endDate": s.PeriodEnd, "scope": s.Scope, "type": s.Type, "rowLimit": MaxObservationRows, "dataState": "final"}
		if s.Aggregation != "" && s.Grain != "page" && s.Filters["page"] == "" {
			request["aggregationType"] = s.Aggregation
		}
		if s.Grain != "property" {
			request["dimensions"] = []string{s.Grain}
			// The API only promises top rows, even below the requested limit.
			s.Completeness = "partial"
		}
		if len(s.Filters) > 0 {
			keys := make([]string, 0, len(s.Filters))
			for k := range s.Filters {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			filters := make([]map[string]string, 0, len(keys))
			for _, k := range keys {
				filters = append(filters, map[string]string{"dimension": k, "operator": "equals", "expression": s.Filters[k]})
			}
			request["dimensionFilterGroups"] = []map[string]any{{"groupType": "and", "filters": filters}}
		}
	case "inspection":
		location, err := time.LoadLocation(s.Timezone)
		if err != nil || s.PeriodStart != retrieved.In(location).Format(time.DateOnly) {
			return s, fmt.Errorf("inspection fetch requires today's date in the selected timezone")
		}
		if normalize.RedactURL(s.InspectionURL) != s.InspectionURL {
			return s, fmt.Errorf("inspection fetch requires a public URL without credential parameters")
		}
		endpoint = "https://searchconsole.googleapis.com/v1/urlInspection/index:inspect"
		request = map[string]any{"siteUrl": s.PropertyID, "inspectionUrl": s.InspectionURL}
	default:
		return s, fmt.Errorf("fetch supports gsc and inspection only")
	}
	body, err := json.Marshal(request)
	if err != nil {
		return s, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return s, fmt.Errorf("invalid Google read request")
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: g.transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return s, ctx.Err()
		}
		return s, fmt.Errorf("Google read failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return s, fmt.Errorf("Google read returned HTTP %d; no retry attempted", resp.StatusCode)
	}
	raw, err := ReadExport(resp.Body)
	if err != nil {
		return s, fmt.Errorf("incomplete or oversized Google response")
	}
	s.RetrievedAt = retrieved.UTC().Format(time.RFC3339)
	return decodeRows(s, raw)
}
