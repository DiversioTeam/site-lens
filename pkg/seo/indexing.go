package seo

// CanonicalDeclaration keeps invalid declarations alongside valid destinations.
// Raw and URL contain redacted values only.
type CanonicalDeclaration struct {
	Source string `json:"source"`
	Raw    string `json:"raw"`
	URL    string `json:"url,omitempty"`
	Error  string `json:"error,omitempty"`
}

// PassageExclusion identifies a section in document order without copying its text.
type PassageExclusion struct {
	Element string `json:"element"`
	Ordinal int    `json:"ordinal"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
}

// HTMLIndexing is captured before HTTP or provider evidence is combined.
type HTMLIndexing struct {
	Encoding        string                 `json:"encoding,omitempty"`
	EncodingWarning string                 `json:"encoding_warning,omitempty"`
	EncodingSource  string                 `json:"encoding_source,omitempty"`
	Locale          *LocaleEvidence        `json:"locale,omitempty"`
	Markup          *EntityMarkup          `json:"markup,omitempty"`
	Canonicals      []CanonicalDeclaration `json:"canonicals,omitempty"`
	Exclusions      []PassageExclusion     `json:"exclusions,omitempty"`
}

// DirectiveSource records one redacted declaration and its scope.
type DirectiveSource struct {
	Source   string `json:"source"`
	Position int    `json:"position"`
	Agent    string `json:"agent,omitempty"`
	Value    string `json:"value"`
	Error    string `json:"error,omitempty"`
}

// ProductDecision describes recognized controls rather than actual index inclusion.
type ProductDecision struct {
	Product     string `json:"product"`
	NoArchive   bool   `json:"noarchive,omitempty"`
	NoCache     bool   `json:"nocache,omitempty"`
	AITraining  string `json:"ai_training,omitempty"`
	AIGrounding string `json:"ai_grounding,omitempty"`
	Index       string `json:"index"`
	Preview     string `json:"preview"`
	MaxSnippet  *int   `json:"max_snippet,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

// IndexingDecision preserves the generic decision, product-specific views
// and the evidence used to reproduce them at the original run date.
type IndexingDecision struct {
	URL        string                 `json:"url"`
	AsOf       string                 `json:"as_of"`
	Crawl      string                 `json:"crawl"`
	Index      string                 `json:"index"`
	Preview    string                 `json:"preview"`
	MaxSnippet *int                   `json:"max_snippet,omitempty"`
	ExpiresAt  string                 `json:"expires_at,omitempty"`
	Canonicals []CanonicalDeclaration `json:"canonicals,omitempty"`
	Products   []ProductDecision      `json:"products,omitempty"`
	Directives []DirectiveSource      `json:"directives,omitempty"`
	Exclusions []PassageExclusion     `json:"exclusions,omitempty"`
}
