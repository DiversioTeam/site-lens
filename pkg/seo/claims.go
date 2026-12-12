package seo

// ClaimPlan records an owner's approved wording, scoped to dated revisions,
// specific URLs and one passage locale. It does not grant crawl permission.
type ClaimPlan struct {
	Version int             `json:"version"`
	History []int64         `json:"history,omitempty"`
	Claims  []ApprovedClaim `json:"claims"`
}

type ApprovedClaim struct {
	ID        string          `json:"id"`
	Owner     string          `json:"owner"`
	Retest    string          `json:"retest"`
	Locale    string          `json:"locale"`
	Subject   string          `json:"subject"`
	URLs      []string        `json:"urls"`
	Revisions []ClaimRevision `json:"revisions"`
}

// From is inclusive. Until is exclusive and defaults to the next revision.
type ClaimRevision struct {
	From      string       `json:"from"`
	Until     string       `json:"until,omitempty"`
	Value     string       `json:"value"`
	Unit      string       `json:"unit,omitempty"`
	Qualifier string       `json:"qualifier,omitempty"`
	Method    string       `json:"method,omitempty"`
	Version   string       `json:"version,omitempty"`
	Source    string       `json:"source,omitempty"`
	Entity    *ClaimEntity `json:"entity,omitempty"`
}

type ClaimEntity struct {
	Type   string            `json:"type"`
	ID     string            `json:"id,omitempty"`
	Fields map[string]string `json:"fields"`
}

type ClaimAudit struct {
	Version       int            `json:"version"`
	RunID         int64          `json:"run_id"`
	PlanHash      string         `json:"plan_sha256"`
	Runs          []ClaimRun     `json:"runs"`
	CurrentCounts map[string]int `json:"current_counts"`
	Claims        []ClaimReview  `json:"claims"`
}

type ClaimRun struct {
	RunID             int64  `json:"run_id"`
	CapturedAt        string `json:"captured_at"`
	SourceRevision    string `json:"source_revision,omitempty"`
	RequestedLanguage string `json:"accept_language,omitempty"`
	Normalization     string `json:"normalization_version"`
	Completion        string `json:"completion_reason,omitempty"`
}

type ClaimReview struct {
	ApprovedClaim
	Observations []ClaimObservation `json:"observations"`
}

type ClaimObservation struct {
	RunID        int64                `json:"run_id"`
	URL          string               `json:"url"`
	HTMLLanguage string               `json:"html_language,omitempty"`
	ExpectedFrom string               `json:"expected_from,omitempty"`
	State        string               `json:"state"`
	Reasons      []string             `json:"reasons,omitempty"`
	Changes      []string             `json:"changes,omitempty"`
	Witness      *ClaimWitness        `json:"witness,omitempty"`
	Older        *ClaimWitness        `json:"older_witness,omitempty"`
	Entity       *ClaimEntityEvidence `json:"entity,omitempty"`
	SourceLink   string               `json:"source_link,omitempty"`
	VariantLinks []string             `json:"variant_links,omitempty"`
	LinkEvidence []GraphAnchor        `json:"link_evidence,omitempty"`
}

type ClaimWitness struct {
	Revision   string   `json:"revision_from"`
	Passage    int      `json:"passage"`
	Hash       string   `json:"sha256"`
	Text       string   `json:"text"`
	Section    string   `json:"section,omitempty"`
	Locale     string   `json:"locale"`
	SourceDate string   `json:"source_date,omitempty"`
	Missing    []string `json:"missing,omitempty"`
}

type ClaimEntityEvidence struct {
	State     string              `json:"state"`
	Source    string              `json:"source,omitempty"`
	ID        string              `json:"id,omitempty"`
	Observed  map[string][]string `json:"observed,omitempty"`
	Missing   []string            `json:"missing,omitempty"`
	Different []string            `json:"different,omitempty"`
	OlderFrom string              `json:"older_revision_from,omitempty"`
}
