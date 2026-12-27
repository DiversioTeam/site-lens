package seo

// PassageSet is attached to the saved page which supplies the run and URL.
// A missing set means no passage extraction took place.
type PassageSet struct {
	Truncated bool      `json:"truncated"`
	Items     []Passage `json:"items"`
}

// Passage is a single visible block in document order. Excluded sections
// retain their hash and position without providing an indexable text field.
type Passage struct {
	Order       int      `json:"order"`
	Kind        string   `json:"kind"`
	Section     string   `json:"section,omitempty"`
	Text        string   `json:"text,omitempty"`
	Hash        string   `json:"sha256"`
	Locale      string   `json:"locale,omitempty"`
	SourceDate  string   `json:"source_date,omitempty"`
	Links       []string `json:"links,omitempty"`
	TableHeader string   `json:"table_header,omitempty"`
	Excluded    bool     `json:"excluded,omitempty"`
	Hidden      bool     `json:"hidden,omitempty"` // Styles hide it when the page opens.
	Struck      bool     `json:"struck,omitempty"` // It holds a crossed-out number.
}

// A panel's labels are supplied by a reviewer and never participate in ranking.
type QuestionPanel struct {
	Version   int        `json:"version"`
	Questions []Question `json:"questions"`
}

type Question struct {
	ID           string   `json:"id"`
	Split        string   `json:"split"`
	Locale       string   `json:"locale"`
	Query        string   `json:"query"`
	Paraphrases  []string `json:"paraphrases,omitempty"`
	Primary      string   `json:"primary,omitempty"`
	Acceptable   []string `json:"acceptable,omitempty"`
	Evidence     []string `json:"evidence,omitempty"`
	Unacceptable []string `json:"unacceptable,omitempty"`
	FreshAfter   string   `json:"fresh_after,omitempty"`
	Abstain      bool     `json:"abstain,omitempty"`
}

type SearchRecording struct {
	Version    int              `json:"version"`
	Source     string           `json:"source"`
	RecordedAt string           `json:"recorded_at"`
	Responses  []RecordedSearch `json:"responses"`
}

type RecordedSearch struct {
	ID          string        `json:"id"`
	Query       string        `json:"query"`
	Unavailable bool          `json:"unavailable,omitempty"`
	Results     []RecordedHit `json:"results"`
}

type RecordedHit struct {
	URL      string `json:"url"`
	Snippet  string `json:"snippet"`
	Fallback bool   `json:"fallback,omitempty"`
}
