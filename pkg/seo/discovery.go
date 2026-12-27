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
	WrittenURL     string   `json:"written_url,omitempty"` // an old HTTP address in robots.txt or a sitemap index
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
	// ReadURL is set when the crawl read the entry at another address:
	// an old HTTP entry of an HTTPS site is read at its HTTPS address.
	ReadURL string `json:"read_url,omitempty"`
}

// Page is the address of the document the entry leads to.
func (m Membership) Page() string {
	if m.ReadURL != "" {
		return m.ReadURL
	}
	return m.URL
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
