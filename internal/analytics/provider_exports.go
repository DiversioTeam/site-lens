package analytics

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Search Analytics represents counts as doubles. Preserve absent values
// and accept whole-number decimal exports without rounding fractional data.
type searchCount int64

func (c *searchCount) UnmarshalJSON(raw []byte) error {
	if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		*c = searchCount(n)
		return nil
	}
	n, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || n < 0 || n >= 1<<53 || math.Trunc(n) != n {
		return fmt.Errorf("expected whole search count")
	}
	*c = searchCount(n)
	return nil
}

type searchResponse struct {
	Rows []struct {
		Keys        []string     `json:"keys"`
		Clicks      *searchCount `json:"clicks"`
		Impressions *searchCount `json:"impressions"`
		CTR         *float64     `json:"ctr"`
		Position    *float64     `json:"position"`
	} `json:"rows"`
	Aggregation string          `json:"responseAggregationType"`
	Metadata    json.RawMessage `json:"metadata"`
}

func searchRows(s *seo.ObservationSet, raw []byte) ([]seo.Observation, error) {
	var response searchResponse
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil || decoder.Decode(new(any)) != io.EOF || response.Rows == nil && response.Aggregation == "" {
		return nil, fmt.Errorf("invalid Search Analytics export")
	}
	if response.Aggregation != "" {
		if s.Aggregation != "" && s.Aggregation != response.Aggregation {
			return nil, fmt.Errorf("Google response aggregation differs from manifest")
		}
		switch response.Aggregation {
		case "byPage":
		case "byProperty":
			if s.Grain == "page" || s.Filters["page"] != "" || s.Type == "discover" || s.Type == "googleNews" {
				return nil, fmt.Errorf("Google byProperty aggregation incompatible with this request")
			}
		default:
			return nil, fmt.Errorf("unsupported Google aggregation")
		}
		s.Aggregation = response.Aggregation
	}
	rows := make([]seo.Observation, 0, len(response.Rows))
	for _, r := range response.Rows {
		var row seo.Observation
		if s.Grain == "property" {
			if len(r.Keys) > 0 {
				return nil, fmt.Errorf("expected ungrouped property results")
			}
		} else {
			if len(r.Keys) != 1 {
				return nil, fmt.Errorf("expected one Search Analytics dimension")
			}
			if s.Grain == "page" {
				row.Page = r.Keys[0]
			} else {
				row.Query = r.Keys[0]
			}
		}
		row.Clicks, row.Impressions, row.CTR, row.Position = (*int64)(r.Clicks), (*int64)(r.Impressions), r.CTR, r.Position
		rows = append(rows, row)
	}
	return rows, nil
}

func inspectionRows(s seo.ObservationSet, raw []byte) ([]seo.Observation, error) {
	var response struct {
		Result struct {
			Index *seo.IndexObservation `json:"indexStatusResult"`
		} `json:"inspectionResult"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Result.Index == nil {
		return nil, fmt.Errorf("invalid URL Inspection export")
	}
	return []seo.Observation{{ObservationKey: seo.ObservationKey{Page: s.InspectionURL}, Inspection: response.Result.Index}}, nil
}

// Reject partially recognized spreadsheets. Localized exports should use the
// documented column names or inline rows rather than silently dropping fields.
func csvRows(s seo.ObservationSet, raw []byte) ([]seo.Observation, error) {
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	headers, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("missing CSV header")
	}
	allowed := map[string]string{"page": "page", "url": "page", "page_url": "page"}
	if s.Source == "bing" {
		allowed["grounding_query"] = "query"
		allowed["total_citations"] = "citations"
		for _, name := range []string{"query", "citations", "citation_share", "avg_cited_pages"} {
			allowed[name] = name
		}
	} else {
		allowed["landing_page"] = "page"
		for _, name := range []string{"session_source", "sessions", "views", "active_users", "key_events"} {
			allowed[name] = name
		}
	}
	seen := map[string]bool{}
	for i, header := range headers {
		key := allowed[strings.ReplaceAll(strings.ToLower(strings.TrimSpace(header)), " ", "_")]
		if key == "" || seen[key] {
			return nil, fmt.Errorf("unsupported or repeated CSV column %d", i+1)
		}
		headers[i] = key
		seen[key] = true
	}

	rows := []seo.Observation{}
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rows) >= MaxObservationRows {
			return nil, fmt.Errorf("invalid or excessive CSV rows at record %d", len(rows)+2)
		}
		var row seo.Observation
		for i, name := range headers {
			value := strings.TrimSpace(record[i])
			if value == "" {
				continue
			}
			switch name {
			case "page":
				row.Page = value
			case "query":
				row.Query = value
			case "session_source":
				row.SessionSource = value
			case "citation_share", "avg_cited_pages", "key_events":
				percent := name == "citation_share" && strings.HasSuffix(value, "%")
				if percent {
					value = strings.TrimSuffix(value, "%")
				}
				n, err := strconv.ParseFloat(value, 64)
				if err != nil {
					return nil, fmt.Errorf("invalid %s at CSV record %d", name, len(rows)+2)
				}
				if percent {
					n /= 100
				}
				switch name {
				case "citation_share":
					row.CitationShare = &n
				case "avg_cited_pages":
					row.AvgCitedPages = &n
				case "key_events":
					row.KeyEvents = &n
				}
			default:
				n, err := strconv.ParseInt(value, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("invalid %s at CSV record %d", name, len(rows)+2)
				}
				switch name {
				case "citations":
					row.Citations = &n
				case "sessions":
					row.Sessions = &n
				case "active_users":
					row.ActiveUsers = &n
				case "views":
					row.Views = &n
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
