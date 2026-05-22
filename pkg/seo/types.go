// Package seo defines shared domain types for Site Lens.
package seo

import "time"

// RunState represents the explicit lifecycle states of a crawl run.
type RunState string

const (
	RunQueued    RunState = "queued"
	RunRunning   RunState = "running"
	RunPaused    RunState = "paused"
	RunStopping  RunState = "stopping"
	RunStopped   RunState = "stopped"
	RunFailed    RunState = "failed"
	RunCompleted RunState = "completed"
)

// AttemptStatus classifies the outcome of a single URL fetch attempt.
// This is the canonical type used throughout the system. The storage
// layer maps these to the error_type column in url_attempts and
// attempt_status in saved_pages.
type AttemptStatus string

const (
	AttemptSuccess      AttemptStatus = "success"
	AttemptRedirect     AttemptStatus = "redirect"
	AttemptClientError  AttemptStatus = "client_error"
	AttemptServerError  AttemptStatus = "server_error"
	AttemptDNSError     AttemptStatus = "dns_error"
	AttemptTimeout      AttemptStatus = "timeout"
	AttemptConnRefused  AttemptStatus = "conn_refused"
	AttemptSSLError     AttemptStatus = "ssl_error"
	AttemptConnError    AttemptStatus = "connection_error"
	AttemptFileTooLarge AttemptStatus = "file_too_large"
	AttemptRobotsDenied AttemptStatus = "robots_denied"
	AttemptFilteredOut  AttemptStatus = "filtered_out"
)

// IsNetworkError returns true if the status represents a network-level
// failure (DNS, timeout, connection, SSL) rather than an HTTP response.
func (s AttemptStatus) IsNetworkError() bool {
	switch s {
	case AttemptDNSError, AttemptTimeout, AttemptConnRefused,
		AttemptSSLError, AttemptConnError, AttemptFileTooLarge:
		return true
	}
	return false
}

// IsHTTPError returns true if the status represents an HTTP-level
// client or server error (4xx, 5xx).
func (s AttemptStatus) IsHTTPError() bool {
	return s == AttemptClientError || s == AttemptServerError
}

// LinkPlacement describes where on a source page a link was found.
type LinkPlacement string

const (
	LinkNav    LinkPlacement = "navigation"
	LinkFooter LinkPlacement = "footer"
	LinkBody   LinkPlacement = "body"
	LinkImage  LinkPlacement = "image"
)

// IssueSeverity defines the severity level of a detected issue.
type IssueSeverity string

const (
	IssueError   IssueSeverity = "error"
	IssueWarning IssueSeverity = "warning"
	IssueInfo    IssueSeverity = "info"
)

// IssueCategory groups detected issues for reports and filtering.
type IssueCategory string

const (
	IssueCategorySEO           IssueCategory = "SEO"
	IssueCategoryTechnical     IssueCategory = "Technical"
	IssueCategoryContent       IssueCategory = "Content"
	IssueCategoryMobile        IssueCategory = "Mobile"
	IssueCategoryAccessibility IssueCategory = "Accessibility"
	IssueCategorySocial        IssueCategory = "Social"
	IssueCategoryPerformance   IssueCategory = "Performance"
)

// DetectedIssue is one deterministic or AI-backed finding associated with a
// crawl run and, when available, a saved page.
type DetectedIssue struct {
	ID          int64         `json:"id,omitempty"`
	RunID       int64         `json:"run_id"`
	PageID      *int64        `json:"page_id,omitempty"`
	URL         string        `json:"url"`
	Severity    IssueSeverity `json:"severity"`
	Category    IssueCategory `json:"category"`
	Code        string        `json:"issue_code"`
	Title       string        `json:"issue_title"`
	Details     string        `json:"details,omitempty"`
	RuleVersion string        `json:"rule_version,omitempty"`
}

// AIJobState represents the lifecycle of an AI analysis job.
type AIJobState string

const (
	AIJobQueued    AIJobState = "queued"
	AIJobRunning   AIJobState = "running"
	AIJobCompleted AIJobState = "completed"
	AIJobFailed    AIJobState = "failed"
	AIJobCancelled AIJobState = "cancelled"
)

// RunMetrics holds the explicit crawl run counters.
type RunMetrics struct {
	Discovered     int
	Scheduled      int
	Attempted      int
	SavedPages     int
	FailedAttempts int
	DepthReached   int
	StartTime      time.Time
	EndTime        *time.Time
	Speed          float64 // pages per minute
}

// RuntimeConfig holds per-run crawl configuration.
type RuntimeConfig struct {
	MaxDepth        int      `json:"max_depth"`
	MaxURLs         int      `json:"max_urls"`
	Delay           float64  `json:"delay"`
	FollowRedirects bool     `json:"follow_redirects"`
	CrawlExternal   bool     `json:"crawl_external"`
	UserAgent       string   `json:"user_agent"`
	AcceptLanguage  string   `json:"accept_language"`
	Timeout         int      `json:"timeout"`
	Retries         int      `json:"retries"`
	RespectRobots   bool     `json:"respect_robots"`
	Concurrency     int      `json:"concurrency"`
	SitemapURLs     []string `json:"sitemap_urls,omitempty"`
}

// PageExtraction is the deterministic metadata and content-signal payload
// produced from a successful HTML fetch.
//
// It intentionally contains typed fields, not pre-serialized JSON strings. The
// adapter serializes the rich fields when it crosses into storage. Keeping the
// shared payload typed makes extraction tests clearer and prevents silent JSON
// shape drift before data reaches SQLite.
type PageExtraction struct {
	Title              string              `json:"title,omitempty"`
	MetaDescription    string              `json:"meta_description,omitempty"`
	H1                 string              `json:"h1,omitempty"`
	H2                 []string            `json:"h2,omitempty"`
	H3                 []string            `json:"h3,omitempty"`
	CanonicalURL       string              `json:"canonical_url,omitempty"`
	RobotsMeta         string              `json:"robots_meta,omitempty"`
	Lang               string              `json:"lang,omitempty"`
	Charset            string              `json:"charset,omitempty"`
	Viewport           string              `json:"viewport,omitempty"`
	MetaTags           []MetaTag           `json:"meta_tags,omitempty"`
	OGTags             map[string][]string `json:"og_tags,omitempty"`
	TwitterTags        map[string][]string `json:"twitter_tags,omitempty"`
	JSONLD             []JSONLDRecord      `json:"json_ld,omitempty"`
	Analytics          []AnalyticsMarker   `json:"analytics,omitempty"`
	Images             []ImageReference    `json:"images,omitempty"`
	Hreflang           []HreflangReference `json:"hreflang,omitempty"`
	WordCount          int                 `json:"word_count,omitempty"`
	TextHash           string              `json:"text_hash,omitempty"`
	MainText           string              `json:"main_text,omitempty"`
	MainTextTruncated  bool                `json:"main_text_truncated,omitempty"`
	Links              []ExtractedLink     `json:"links,omitempty"`
	InternalLinksCount int                 `json:"internal_links_count,omitempty"`
	ExternalLinksCount int                 `json:"external_links_count,omitempty"`
}

// MetaTag is one HTML <meta> element represented as typed data before the
// storage layer serializes it to JSON.
type MetaTag struct {
	Name      string `json:"name,omitempty"`
	Property  string `json:"property,omitempty"`
	HTTPEquiv string `json:"http_equiv,omitempty"`
	Charset   string `json:"charset,omitempty"`
	Content   string `json:"content,omitempty"`
}

// JSONLDRecord is one JSON-LD script payload and whether it parsed as JSON.
type JSONLDRecord struct {
	Raw   string `json:"raw"`
	Valid bool   `json:"valid"`
}

// ImageReference is one resolved HTML image reference.
type ImageReference struct {
	URL   string `json:"url"`
	Alt   string `json:"alt,omitempty"`
	Title string `json:"title,omitempty"`
}

// HreflangReference is one rel=alternate hreflang target.
type HreflangReference struct {
	Lang string `json:"lang"`
	URL  string `json:"url"`
}

// AnalyticsMarker is one deterministic analytics identifier found in HTML.
type AnalyticsMarker struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// ExtractedLink is one HTML link occurrence after href resolution and basic
// classification. Storage may later deduplicate occurrences into source-target
// edges, but extraction intentionally preserves DOM order.
type ExtractedLink struct {
	URL          string        `json:"url"`
	AnchorText   string        `json:"anchor_text,omitempty"`
	IsInternal   bool          `json:"is_internal"`
	TargetDomain string        `json:"target_domain,omitempty"`
	Placement    LinkPlacement `json:"placement"`
}
