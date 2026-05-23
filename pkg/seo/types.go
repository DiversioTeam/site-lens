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

// IssueRuleDefinition describes one deterministic or AI-backed rule like a
// control in a GRC system.
//
// DetectedIssue says "this page failed this rule." IssueRuleDefinition says
// "what this rule means, why it matters, and how to fix it." Keeping that
// metadata typed lets CLI/admin/report surfaces explain findings without
// hardcoding remediation text in every view.
type IssueRuleDefinition struct {
	Code           string        `json:"code"`
	Title          string        `json:"title"`
	Severity       IssueSeverity `json:"severity"`
	Category       IssueCategory `json:"category"`
	Summary        string        `json:"summary"`
	WhyItMatters   string        `json:"why_it_matters"`
	HowToFix       []string      `json:"how_to_fix"`
	EvidenceFields []string      `json:"evidence_fields"`
}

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
	H1Count            int                 `json:"h1_count,omitempty"`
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
	ContentSignals     ContentSignals      `json:"content_signals,omitempty"`
	WordCount          int                 `json:"word_count,omitempty"`
	TextHash           string              `json:"text_hash,omitempty"`
	MainText           string              `json:"main_text,omitempty"`
	MainTextTruncated  bool                `json:"main_text_truncated,omitempty"`
	Links              []ExtractedLink     `json:"links,omitempty"`
	InternalLinksCount int                 `json:"internal_links_count,omitempty"`
	ExternalLinksCount int                 `json:"external_links_count,omitempty"`
}

// ContentSignals are the lightweight reusable content summary derived from
// visible page text.
//
// First principle:
//
//	store the expensive, reusable deterministic summary once
//	so later code does not need to reparse HTML or rescan full text every time
//
// Mental model:
//
//	NormalizedTokenHash -> normalized topic-token fingerprint
//	TopTerms            -> quick unigram summary
//	TopBigrams          -> quick two-word phrase summary
//
// This intentionally complements, rather than replaces, PageExtraction.TextHash:
// `TextHash` is an exact cleaned-text hash, while `NormalizedTokenHash` is a
// more normalization-friendly fingerprint for topic-level reuse.
type ContentSignals struct {
	NormalizedTokenHash string             `json:"normalized_token_hash,omitempty"`
	TopTerms            []ContentFrequency `json:"top_terms,omitempty"`
	TopBigrams          []ContentFrequency `json:"top_bigrams,omitempty"`
}

// ContentFrequency is one normalized term or n-gram and its deterministic
// occurrence count.
type ContentFrequency struct {
	Text  string `json:"text"`
	Count int    `json:"count"`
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
//
// First principle: store the smallest set of facts that lets later rules make
// a correct claim without seeing the raw HTML again.
//
// For image-alt analysis, the value alone is not enough:
//
//	Alt="Hero" -> image had alt text
//	Alt=""     -> could be decorative and valid
//	Alt=""     -> or could mean the attribute was omitted entirely
//
// So HasAlt is tri-state on purpose:
//   - true  => the HTML had an alt attribute
//   - false => the HTML image was extracted and known to be missing alt
//   - nil   => unknown / legacy stored payload without this fact
//
// That lets issue rules fail closed for older saved payloads instead of
// overclaiming that every legacy image with Alt="" was definitely missing alt.
type ImageReference struct {
	URL    string `json:"url"`
	Alt    string `json:"alt,omitempty"`
	HasAlt *bool  `json:"has_alt,omitempty"`
	Title  string `json:"title,omitempty"`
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
