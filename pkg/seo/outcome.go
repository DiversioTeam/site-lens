package seo

// OutcomePlan binds a release and matched URL cohorts to explicitly selected
// local evidence. No observations is a supported, unmeasured review.
type OutcomePlan struct {
	Version           int                `json:"version"`
	RunID             int64              `json:"run_id"`
	BeforeRunID       int64              `json:"before_run_id,omitempty"`
	Revision          string             `json:"revision"`
	ReleaseDate       string             `json:"release_date"`
	URLMappingVersion string             `json:"url_mapping_version"`
	Timezone          string             `json:"timezone"`
	AsOf              string             `json:"as_of,omitempty"`
	Before            OutcomePeriod      `json:"before"`
	After             OutcomePeriod      `json:"after"`
	Pairs             []OutcomePair      `json:"pairs"`
	Series            []OutcomeSeries    `json:"series,omitempty"`
	Aggregates        []OutcomeAggregate `json:"aggregates,omitempty"`
}

// OutcomePeriod uses inclusive calendar dates in the plan's reporting zone.
type OutcomePeriod struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type OutcomePair struct {
	ID        string       `json:"id"`
	Treatment OutcomeRoute `json:"treatment"`
	Control   OutcomeRoute `json:"control"`
}

// OutcomeRoute records both URLs even if no move took place.
type OutcomeRoute struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// OutcomeSeries selects exact stored observation IDs, including revision.
type OutcomeSeries struct {
	ID       string `json:"id"`
	BeforeID int64  `json:"before_id"`
	AfterID  int64  `json:"after_id"`
}

// OutcomeAggregate retains an observed subset and its eligible population.
// Null measurements mean unavailable. Only explicit zeroes represent zero.
type OutcomeAggregate struct {
	Period       string `json:"period"`
	Page         string `json:"page"`
	Kind         string `json:"kind"`
	Source       string `json:"source"`
	Scope        string `json:"scope"`
	RetrievedAt  string `json:"retrieved_at"`
	Completeness string `json:"completeness"`
	Verification string `json:"verification,omitempty"`
	Brand        string `json:"brand,omitempty"`
	Method       string `json:"method,omitempty"`
	Evidence     string `json:"evidence,omitempty"`
	Count        *int64 `json:"count"`
	Denominator  *int64 `json:"denominator"`
}
