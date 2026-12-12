package seo

// IntentPlan is supplied for one offline review. Goals and approvals are
// owner input. A query is a label until linked to a measured observation.
type IntentPlan struct {
	Version int             `json:"version"`
	Reviews []IntentRequest `json:"reviews"`
}

type IntentRequest struct {
	ID              string     `json:"id"`
	Query           string     `json:"query"`
	ObservationID   *int64     `json:"observation_id,omitempty"`
	Owner           string     `json:"owner"`
	Retest          string     `json:"retest"`
	Left            IntentGoal `json:"left"`
	Right           IntentGoal `json:"right"`
	ApprovedVariant bool       `json:"approved_variant,omitempty"`
	VariantReason   string     `json:"variant_reason,omitempty"`
}

type IntentGoal struct {
	URL      string `json:"url"`
	Audience string `json:"audience"`
	Intent   string `json:"intent"`
}

// IntentAudit is a decision aid. Suggested actions are never scored or
// applied, and no graph edges or provider data are modified.
type IntentAudit struct {
	Version            int            `json:"version"`
	RunID              int64          `json:"run_id"`
	CreatedAt          string         `json:"crawl_created_at"`
	SourceRevision     string         `json:"source_revision,omitempty"`
	ContractHash       string         `json:"contract_sha256"`
	Incomplete         bool           `json:"incomplete"`
	GraphLimitations   []string       `json:"graph_limitations,omitempty"`
	OverlapLimitations []string       `json:"overlap_limitations,omitempty"`
	Counts             map[string]int `json:"counts"`
	Reviews            []IntentReview `json:"reviews"`
}

type IntentReview struct {
	Request         IntentRequest    `json:"request"`
	Status          string           `json:"status"`
	Recommendation  string           `json:"recommendation"`
	Basis           []string         `json:"basis"`
	Counterexamples []string         `json:"counterexamples,omitempty"`
	Demand          IntentDemand     `json:"demand"`
	Left            IntentNavigation `json:"left_navigation"`
	Right           IntentNavigation `json:"right_navigation"`
	SharedReferrers *int             `json:"shared_referrers"`
	Content         string           `json:"content"`
	Match           *OverlapPair     `json:"match,omitempty"`
}

type IntentNavigation struct {
	State      string `json:"state"`
	Distance   *int   `json:"click_distance"`
	Referrers  *int   `json:"referrers"`
	RequiredBy *int   `json:"required_by"`
	Index      string `json:"index"`
	Canonical  string `json:"canonical_state,omitempty"`
	Language   string `json:"language,omitempty"`
	Family     string `json:"family,omitempty"`
}

type IntentDemand struct {
	State        string             `json:"state"`
	Window       *ObservationWindow `json:"window,omitempty"`
	Revision     int64              `json:"revision,omitempty"`
	RetrievedAt  string             `json:"retrieved_at,omitempty"`
	Completeness string             `json:"completeness,omitempty"`
	Left         IntentMetrics      `json:"left"`
	Right        IntentMetrics      `json:"right"`
}

type IntentMetrics struct {
	State       string `json:"state"`
	Impressions *int64 `json:"impressions"`
	Clicks      *int64 `json:"clicks"`
}
