package seo

// ObservationSeries identifies a provider's measurement contract. A property
// total and a page breakdown are distinct series even when their periods match.
type ObservationSeries struct {
	Version           int               `json:"version"`
	Source            string            `json:"source"`
	PropertyID        string            `json:"property_id"`
	Scope             string            `json:"scope"`
	Type              string            `json:"type"`
	Grain             string            `json:"grain"`
	Aggregation       string            `json:"aggregation,omitempty"`
	URLMappingVersion string            `json:"url_mapping_version"`
	Timezone          string            `json:"timezone"`
	Filters           map[string]string `json:"filters,omitempty"`
	InspectionURL     string            `json:"inspection_url,omitempty"`
}

// ObservationWindow is the unit of replacement. New revisions replace all
// rows in one period. Overlapping but distinct periods remain independent.
type ObservationWindow struct {
	ObservationSeries
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
}

type ObservationSet struct {
	ObservationWindow
	Revision     int64         `json:"revision"`
	RetrievedAt  string        `json:"retrieved_at"`
	Completeness string        `json:"completeness"`
	Rows         []Observation `json:"rows"`
}

type StoredObservations struct {
	ID     int64 `json:"id"`
	SiteID int64 `json:"site_id"`
	ObservationSet
}

// A row's identity follows the series grain. An omitted numeric pointer is
// unavailable. A measured zero survives encoding as a number.
type ObservationKey struct {
	Page          string `json:"page,omitempty"`
	Query         string `json:"query,omitempty"`
	SessionSource string `json:"session_source,omitempty"`
}

type Observation struct {
	ObservationKey
	ObservationMetrics
	Inspection *IndexObservation `json:"inspection,omitempty"`
}

type ObservationMetrics struct {
	Clicks        *int64   `json:"clicks,omitempty"`
	Impressions   *int64   `json:"impressions,omitempty"`
	CTR           *float64 `json:"ctr,omitempty"`
	Position      *float64 `json:"position,omitempty"`
	Citations     *int64   `json:"citations,omitempty"`
	CitationShare *float64 `json:"citation_share,omitempty"`
	AvgCitedPages *float64 `json:"avg_cited_pages,omitempty"`
	Sessions      *int64   `json:"sessions,omitempty"`
	ActiveUsers   *int64   `json:"active_users,omitempty"`
	Views         *int64   `json:"views,omitempty"`
	KeyEvents     *float64 `json:"key_events,omitempty"`
}

// IndexObservation is the indexed version from URL Inspection. Never infer a
// current live verdict from these fields. Keep canonical choices separate.
type IndexObservation struct {
	Verdict         string `json:"verdict,omitempty"`
	CoverageState   string `json:"coverageState,omitempty"`
	RobotsTxtState  string `json:"robotsTxtState,omitempty"`
	IndexingState   string `json:"indexingState,omitempty"`
	PageFetchState  string `json:"pageFetchState,omitempty"`
	LastCrawlTime   string `json:"lastCrawlTime,omitempty"`
	GoogleCanonical string `json:"googleCanonical,omitempty"`
	UserCanonical   string `json:"userCanonical,omitempty"`
}
