package seo

// RouteIntent describes the publisher's expectations. URLs in a persisted
// inventory are absolute, normalized identities. Larger priorities run first.
type RouteIntent struct {
	URL             string   `json:"url"`
	Family          string   `json:"family,omitempty"`
	Priority        int      `json:"priority,omitempty"`
	Visibility      string   `json:"visibility"`
	Locale          string   `json:"locale,omitempty"`
	Preferred       string   `json:"preferred,omitempty"`
	Aliases         []string `json:"aliases,omitempty"`
	MigrationTarget string   `json:"migration_target,omitempty"`
}

// Manifest represents one fetched (or deferred) input document. Partial
// manifests cannot provide negative evidence that a route is missing.
type Manifest struct {
	LocationErrors []string `json:"location_errors,omitempty"`
	Format         string   `json:"format,omitempty"`
	URL            string   `json:"url"`
	FinalURL       string   `json:"final_url,omitempty"`
	Parent         string   `json:"parent,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	HTTPStatus     int      `json:"http_status,omitempty"`
	Count          int      `json:"count"`
	Lastmod        string   `json:"lastmod,omitempty"`
	InvalidLastmod bool     `json:"invalid_lastmod,omitempty"`
	PartialReason  string   `json:"partial_reason,omitempty"`
}

// Membership preserves duplicate occurrences even if a URL is scheduled once.
type Membership struct {
	HasImages      bool                `json:"has_images,omitempty"`
	LocationErrors []string            `json:"location_errors,omitempty"`
	URL            string              `json:"url"`
	Manifest       int                 `json:"manifest_index"`
	Position       int                 `json:"position"`
	Lastmod        string              `json:"lastmod,omitempty"`
	InvalidLastmod bool                `json:"invalid_lastmod,omitempty"`
	Alternates     []HreflangReference `json:"alternates,omitempty"`
}

// Discovery preserves inputs for offline replay. A nil snapshot indicates a
// legacy run or one in which no discovery source was requested.
type Discovery struct {
	SampleLimit int           `json:"sample_limit,omitempty"`
	Version     int           `json:"version"`
	Inventory   []RouteIntent `json:"inventory,omitempty"`
	Manifests   []Manifest    `json:"manifests,omitempty"`
	Memberships []Membership  `json:"memberships,omitempty"`
	Partial     bool          `json:"partial"`
	Declared    bool          `json:"discover_sitemaps"`
}
