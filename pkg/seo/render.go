package seo

// RenderPlan is opt-in. The executable path never comes from saved input.
type RenderPlan struct {
	Version       int      `json:"version"`
	Prefixes      []string `json:"path_prefixes"`
	DataPrefixes  []string `json:"data_prefixes,omitempty"`
	MaxPages      int      `json:"max_pages"`
	MaxResources  int      `json:"max_resources"`
	MaxBytes      int64    `json:"max_bytes"`
	TimeoutMS     int      `json:"timeout_ms"`
	SettleMS      int      `json:"settle_ms"`
	ReadySelector string   `json:"ready_selector,omitempty"`
	Width         int      `json:"width"`
	Height        int      `json:"height"`
	Locale        string   `json:"locale"`
	Axe           bool     `json:"axe,omitempty"`
}

// RenderSignals is a content-minimized measurement. No DOM, cookies, page
// text, request parameters or response bodies are part of the diff.
type RenderSignals struct {
	Title      string `json:"title_hash"`
	Canonical  string `json:"canonical_hash"`
	Directives string `json:"meta_robots_hash"`
	Text       string `json:"main_text_hash"`
	TextBytes  int    `json:"main_text_bytes"`
	Links      string `json:"links_hash"`
	LinkCount  int    `json:"links"`
	Media      string `json:"media_hash"`
	MediaCount int    `json:"media"`
	Structured string `json:"structured_data_hash"`
	Blocks     int    `json:"json_ld_blocks"`
	NoIndex    bool   `json:"noindex"`
	NoSnippet  bool   `json:"nosnippet"`
}

type RenderObservation struct {
	URL           string         `json:"url"`
	Version       int            `json:"version"`
	Status        string         `json:"status"`
	Reason        string         `json:"reason"`
	Browser       string         `json:"browser,omitempty"`
	Playwright    string         `json:"playwright,omitempty"`
	Before        RenderSignals  `json:"source"`
	After         *RenderSignals `json:"dom,omitempty"`
	Changes       []string       `json:"changes,omitempty"`
	Diagnostics   []string       `json:"diagnostics,omitempty"`
	Requests      int            `json:"requests"`
	ResourceBytes int64          `json:"resource_bytes"`
	Blocked       int            `json:"blocked"`
	Failed        int            `json:"failed"`
	Axe           *AxeScan       `json:"axe,omitempty"`
}
