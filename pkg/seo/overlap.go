package seo

// OverlapAudit summarizes a bounded editorial review. Pair counts are
// observed matches only. Unknown evidence is never treated as unique text.
type OverlapAudit struct {
	Version        int            `json:"version"`
	SourceRevision string         `json:"source_revision,omitempty"`
	Pages          int            `json:"pages"`
	Eligible       int            `json:"eligible"`
	NearEligible   int            `json:"near_eligible"`
	Exact          int            `json:"exact_pairs"`
	Near           int            `json:"near_pairs"`
	Verified       int            `json:"verified_candidates"`
	ShingleSize    int            `json:"shingle_tokens"`
	Minimum        float64        `json:"minimum_jaccard"`
	Incomplete     bool           `json:"incomplete"`
	Limitations    []string       `json:"limitations,omitempty"`
	Skipped        map[string]int `json:"skipped_pages,omitempty"`
	Pairs          []OverlapPair  `json:"pairs"`
}

type OverlapPage struct {
	URL       string `json:"url"`
	Language  string `json:"language"`
	Family    string `json:"family,omitempty"`
	Title     string `json:"title,omitempty"`
	Heading   string `json:"heading,omitempty"`
	Canonical string `json:"canonical,omitempty"`
	NoIndex   bool   `json:"noindex,omitempty"`
	Hash      string `json:"text_sha256"`
	Tokens    int    `json:"tokens"`
	Removed   int    `json:"boilerplate_removed"`
	Retained  int    `json:"distinct_shingles"`
}

type OverlapPair struct {
	Kind           string      `json:"kind"`
	Left           OverlapPage `json:"left"`
	Right          OverlapPage `json:"right"`
	Shared         int         `json:"shared_shingles,omitempty"`
	Union          int         `json:"union_shingles,omitempty"`
	Jaccard        *float64    `json:"jaccard,omitempty"`
	Considerations []string    `json:"considerations,omitempty"`
	Review         string      `json:"review"`
}
