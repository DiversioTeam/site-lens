package seo

// LocaleThreshold scopes an editorial word minimum to a template route family.
// A zero minimum disables the short-text heuristic for this family.
type LocaleThreshold struct {
	Template   string `json:"template"`
	PathPrefix string `json:"path_prefix"`
	Language   string `json:"language,omitempty"`
	MinWords   int    `json:"min_words"`
}
type LocaleProfile struct {
	AcceptLanguage string `json:"accept_language"`
}

type LocaleEvidence struct {
	Direction    string `json:"direction,omitempty"`
	Script       string `json:"script"`
	Detected     string `json:"detected"`
	Confidence   string `json:"confidence"`
	Segmentation string `json:"segmentation"`
	Tokens       int    `json:"tokens"`
}

type LocaleAudit struct {
	Profile        string         `json:"profile,omitempty"`
	AcceptLanguage string         `json:"accept_language,omitempty"`
	Counts         map[string]int `json:"counts"`
	Rows           []LocaleRow    `json:"rows"`
}

func (a *LocaleAudit) Recount() {
	a.Counts = map[string]int{}
	for _, r := range a.Rows {
		a.Counts[r.Disposition]++
	}
}

type LocaleRow struct {
	URL             string            `json:"url"`
	UnicodeURL      string            `json:"unicode_url,omitempty"`
	Declared        string            `json:"declared,omitempty"`
	Direction       string            `json:"direction,omitempty"`
	ContentLanguage []string          `json:"content_language,omitempty"`
	Script          string            `json:"script,omitempty"`
	Detected        string            `json:"detected,omitempty"`
	Confidence      string            `json:"confidence,omitempty"`
	Segmentation    string            `json:"segmentation,omitempty"`
	Words           *int              `json:"words"`
	Tokens          int               `json:"tokens,omitempty"`
	Threshold       *LocaleThreshold  `json:"threshold,omitempty"`
	Disposition     string            `json:"disposition"`
	Reasons         []string          `json:"reasons,omitempty"`
	Alternates      []LocaleAlternate `json:"alternates,omitempty"`
}
type LocaleAlternate struct {
	Source       string   `json:"source"`
	Tag          string   `json:"tag"`
	CanonicalTag string   `json:"canonical_tag,omitempty"`
	URL          string   `json:"url,omitempty"`
	Valid        bool     `json:"valid_bcp47"`
	Google       string   `json:"google_support"`
	Reciprocal   string   `json:"reciprocal,omitempty"`
	Reasons      []string `json:"reasons,omitempty"`
}

type LocaleComparison struct {
	DiscoveryNote  string         `json:"discovery_note,omitempty"`
	BaseRunID      int64          `json:"base_run_id"`
	TargetRunID    int64          `json:"target_run_id"`
	BaseLanguage   string         `json:"base_accept_language"`
	TargetLanguage string         `json:"target_accept_language"`
	Rows           []LocaleChange `json:"rows"`
}

type LocaleChange struct {
	URL         string   `json:"url"`
	Before      string   `json:"before,omitempty"`
	After       string   `json:"after,omitempty"`
	BeforeFinal string   `json:"before_final,omitempty"`
	AfterFinal  string   `json:"after_final,omitempty"`
	Changes     []string `json:"changes"`
}
