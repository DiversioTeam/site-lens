package seo

// AxeScan retains aggregate control evidence rather than markup, form values,
// screenshots, page text or provider scripts.
type AxeScan struct {
	URL         string       `json:"url"`
	State       string       `json:"state"`
	Version     string       `json:"version"`
	PassedRules int          `json:"passed_rules"`
	Findings    []AxeFinding `json:"findings"`
}

type AxeFinding struct {
	Rule      string   `json:"rule"`
	Component string   `json:"component"`
	Impact    string   `json:"impact"`
	Result    string   `json:"result"`
	Criteria  []string `json:"criteria"`
	Nodes     int      `json:"nodes"`
}

// ExperienceEvidence is one source artifact. Individual streams can be
// imported separately and always retain their own provenance.
type ExperienceEvidence struct {
	Version     int                `json:"version"`
	CollectedAt string             `json:"collected_at"`
	Field       []FieldObservation `json:"field,omitempty"`
	Lab         []LabObservation   `json:"lab,omitempty"`
	Axe         []AxeScan          `json:"axe,omitempty"`
	Manual      []ManualCheck      `json:"manual,omitempty"`
}

type FieldObservation struct {
	FallbackFor  string   `json:"fallback_for,omitempty"`
	URL          string   `json:"url"`
	Scope        string   `json:"scope"`
	Source       string   `json:"source"`
	FormFactor   string   `json:"form_factor"`
	Start        string   `json:"period_start"`
	End          string   `json:"period_end"`
	Availability string   `json:"availability"`
	SampleCount  *int64   `json:"sample_count,omitempty"`
	LCP          *float64 `json:"lcp_p75_ms"`
	INP          *float64 `json:"inp_p75_ms"`
	CLS          *float64 `json:"cls_p75"`
}

type LabMetrics struct {
	LCP *float64 `json:"lcp_ms"`
	TBT *float64 `json:"tbt_ms"`
	CLS *float64 `json:"cls"`
}

type LabObservation struct {
	URL         string        `json:"url"`
	Template    string        `json:"template"`
	FormFactor  string        `json:"form_factor"`
	Engine      string        `json:"lighthouse_version"`
	Browser     string        `json:"browser_version"`
	Budgets     LabMetrics    `json:"budgets"`
	Runs        []LabMetrics  `json:"runs"`
	Diagnostics []string      `json:"diagnostics"`
	Resources   []LabResource `json:"resources,omitempty"`
}

type LabResource struct {
	URL      string `json:"url"`
	Kind     string `json:"kind"`
	MaxBytes int64  `json:"max_bytes"`
}

type ManualCheck struct {
	URL    string `json:"url"`
	State  string `json:"state"`
	Check  string `json:"check"`
	Result string `json:"result"`
}
