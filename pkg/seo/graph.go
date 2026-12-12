package seo

// GraphAudit describes document navigation observed in one crawl. Distances
// are measured from the effective seed, never from secondary discovery seeds.
type GraphAudit struct {
	Version        int            `json:"version"`
	Seed           string         `json:"seed,omitempty"`
	Root           string         `json:"root,omitempty"`
	Pages          int            `json:"pages"`
	Reachable      int            `json:"reachable"`
	Unreachable    int            `json:"without_observed_path"`
	Edges          int            `json:"distinct_edges"`
	Bottlenecks    int            `json:"bottlenecks"`
	MinimumLinks   int            `json:"minimum_links"`
	Incomplete     bool           `json:"incomplete"`
	Limitations    []string       `json:"limitations,omitempty"`
	AnchorCoverage string         `json:"anchor_coverage"`
	Clusters       []GraphCluster `json:"clusters,omitempty"`
	Rows           []GraphPage    `json:"pages_detail"`
}

// GraphAnchor is one internal HTML anchor. Position is a one-based ordinal
// among the source document's extracted HTTP links. Older edges omit it.
type GraphAnchor struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	Placement string `json:"placement"`
	Position  int    `json:"position,omitempty"`
	Text      string `json:"anchor,omitempty"`
}

type GraphPage struct {
	URL            string        `json:"url"`
	Language       string        `json:"language,omitempty"`
	Family         string        `json:"family,omitempty"`
	Inventory      bool          `json:"inventory,omitempty"`
	Manifest       bool          `json:"manifest,omitempty"`
	NoIndex        bool          `json:"noindex,omitempty"`
	Canonical      string        `json:"canonical,omitempty"`
	CanonicalState string        `json:"canonical_state,omitempty"`
	Aliases        []string      `json:"redirect_sources,omitempty"`
	Distance       *int          `json:"clicks"`
	Predecessor    *GraphAnchor  `json:"via,omitempty"`
	Inbound        int           `json:"unique_referrers"`
	Outbound       int           `json:"unique_destinations"`
	Anchors        int           `json:"inbound_anchor_records"`
	Examples       []GraphAnchor `json:"inbound_examples,omitempty"`
	Unobserved     int           `json:"unobserved_targets"`
	Broken         int           `json:"broken_targets"`
	RequiredBy     int           `json:"required_by"`
	Cluster        int           `json:"cluster,omitempty"`
	State          string        `json:"state"`
}

type GraphCluster struct {
	ID             int      `json:"id"`
	Pages          int      `json:"pages"`
	Representative string   `json:"representative"`
	Reason         string   `json:"reason"`
	EntryURLs      []string `json:"entry_urls,omitempty"`
}

// GraphPath is one shortest observed path to an operator-specified destination.
type GraphPath struct {
	Seed        string      `json:"seed,omitempty"`
	Root        string      `json:"root,omitempty"`
	Requested   string      `json:"requested"`
	Destination string      `json:"destination,omitempty"`
	Status      string      `json:"status"`
	Distance    *int        `json:"clicks"`
	Incomplete  bool        `json:"incomplete"`
	Steps       []GraphStep `json:"steps,omitempty"`
}

type GraphStep struct {
	GraphAnchor
	Destination string `json:"destination"`
}
