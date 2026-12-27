// Package seo defines shared domain types for Site Lens.
package seo

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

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
	AttemptSuccess           AttemptStatus = "success"
	AttemptUnusable304       AttemptStatus = "unusable_304"
	AttemptRedirect          AttemptStatus = "redirect"
	AttemptClientError       AttemptStatus = "client_error"
	AttemptServerError       AttemptStatus = "server_error"
	AttemptDNSError          AttemptStatus = "dns_error"
	AttemptTimeout           AttemptStatus = "timeout"
	AttemptConnRefused       AttemptStatus = "conn_refused"
	AttemptSSLError          AttemptStatus = "ssl_error"
	AttemptConnError         AttemptStatus = "connection_error"
	AttemptDecodingError     AttemptStatus = "decoding_error"
	AttemptExtractionFailed  AttemptStatus = "extraction_failed"
	AttemptFileTooLarge      AttemptStatus = "file_too_large"
	AttemptRobotsDenied      AttemptStatus = "robots_denied"
	AttemptFilteredOut       AttemptStatus = "filtered_out"
	AttemptBudgetExceeded    AttemptStatus = "budget_exceeded"
	AttemptOutOfScope        AttemptStatus = "out_of_scope"
	AttemptRobotsUnavailable AttemptStatus = "robots_unavailable"
	AttemptRateLimited       AttemptStatus = "rate_limited" // The host asked to wait. The page was not seen.
	AttemptRedirectLoop      AttemptStatus = "redirect_loop"
	AttemptRedirectLimit     AttemptStatus = "redirect_limit"
	AttemptInvalidRedirect   AttemptStatus = "invalid_redirect"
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
	IssueCategoryAIGEO         IssueCategory = "AI/GEO"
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
	Audit                bool              `json:"audit,omitempty"`
	AuditOut             string            `json:"audit_out,omitempty"`
	SiteProfile          *SiteProfile      `json:"site_profile,omitempty"`
	ValidatorVersion     string            `json:"validator_version,omitempty"`
	CaptureValidators    bool              `json:"capture_validators,omitempty"`
	RevalidateRunID      int64             `json:"revalidate_run_id,omitempty"`
	Growth               GrowthLimits      `json:"growth,omitzero"`
	Render               *RenderPlan       `json:"render,omitempty"`
	EntityProfiles       []EntityProfile   `json:"entity_profiles,omitempty"`
	LocaleProfile        string            `json:"locale_profile,omitempty"`
	LocaleThresholds     []LocaleThreshold `json:"locale_thresholds,omitempty"`
	SourceRevision       string            `json:"source_revision,omitempty"`
	FilterDigest         string            `json:"filter_digest,omitempty"`
	IncludeRules         int               `json:"include_rules,omitempty"`
	ExcludeRules         int               `json:"exclude_rules,omitempty"`
	InventoryDigest      string            `json:"inventory_digest,omitempty"`
	DiscoverSitemaps     bool              `json:"discover_sitemaps,omitempty"`
	MaxRequests          int               `json:"max_requests"`
	MaxRequestsPerOrigin int               `json:"max_requests_per_origin"`
	MaxBytes             int64             `json:"max_bytes"`
	MaxDurationSeconds   int               `json:"max_duration_seconds"`
	NormalizationVersion string            `json:"normalization_version,omitempty"`
	OriginalSeedURL      string            `json:"original_seed_url,omitempty"`
	SeedURL              string            `json:"seed_url,omitempty"`
	MaxDepth             int               `json:"max_depth"`
	MaxURLs              int               `json:"max_urls"`
	Delay                float64           `json:"delay"`
	FollowRedirects      bool              `json:"follow_redirects"`
	CrawlExternal        bool              `json:"crawl_external"`
	UserAgent            string            `json:"user_agent"`
	AcceptLanguage       string            `json:"accept_language"`
	Timeout              int               `json:"timeout"`
	Retries              int               `json:"retries"`
	RespectRobots        bool              `json:"respect_robots"`
	Concurrency          int               `json:"concurrency"`
	SitemapURLs          []string          `json:"sitemap_urls,omitempty"`
}

// PageExtraction is the deterministic metadata and content-signal payload
// produced from a successful HTML fetch.
//
// It intentionally contains typed fields, not pre-serialized JSON strings. The
// adapter serializes the rich fields when it crosses into storage. Keeping the
// shared payload typed makes extraction tests clearer and prevents silent JSON
// shape drift before data reaches SQLite.
type PageExtraction struct {
	Passages           *PassageSet          `json:"passages,omitempty"`
	Indexing           HTMLIndexing         `json:"indexing"`
	Title              string               `json:"title,omitempty"`
	MetaDescription    string               `json:"meta_description,omitempty"`
	H1                 string               `json:"h1,omitempty"`
	H1Count            int                  `json:"h1_count,omitempty"`
	H2                 []string             `json:"h2,omitempty"`
	H3                 []string             `json:"h3,omitempty"`
	CanonicalURL       string               `json:"canonical_url,omitempty"`
	RobotsMeta         string               `json:"robots_meta,omitempty"`
	Lang               string               `json:"lang,omitempty"`
	Charset            string               `json:"charset,omitempty"`
	Viewport           string               `json:"viewport,omitempty"`
	MetaTags           []MetaTag            `json:"meta_tags,omitempty"`
	OGTags             map[string][]string  `json:"og_tags,omitempty"`
	TwitterTags        map[string][]string  `json:"twitter_tags,omitempty"`
	JSONLD             []JSONLDRecord       `json:"json_ld,omitempty"`
	Analytics          []AnalyticsMarker    `json:"analytics,omitempty"`
	Images             []ImageReference     `json:"images,omitempty"`
	Hreflang           []HreflangReference  `json:"hreflang,omitempty"`
	ContentSignals     ContentSignals       `json:"content_signals,omitempty"`
	Accessibility      AccessibilitySignals `json:"accessibility,omitempty"`
	WordCount          int                  `json:"word_count,omitempty"`
	TextHash           string               `json:"text_hash,omitempty"`
	MainText           string               `json:"main_text,omitempty"`
	MainTextTruncated  bool                 `json:"main_text_truncated,omitempty"`
	Links              []ExtractedLink      `json:"links,omitempty"`
	InternalLinksCount int                  `json:"internal_links_count,omitempty"`
	ExternalLinksCount int                  `json:"external_links_count,omitempty"`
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
	RefreshURL          string             `json:"refresh_url,omitempty"`
	EmptyBody           bool               `json:"empty_body,omitempty"`
	ScriptOnly          bool               `json:"script_only,omitempty"`
	ContentWords        *int               `json:"content_words,omitempty"` // words outside menus, site header and footer
	Titles              []string           `json:"titles,omitempty"`        // head titles, only when they differ
	Media               string             `json:"media,omitempty"`         // hash of frames, players and drawings
	Unfilled            *UnfilledText      `json:"unfilled,omitempty"`      // nil when the page was not checked for it
	NormalizedTokenHash string             `json:"normalized_token_hash,omitempty"`
	TopTerms            []ContentFrequency `json:"top_terms,omitempty"`
	TopBigrams          []ContentFrequency `json:"top_bigrams,omitempty"`
}

// UnfilledText holds template placeholders such as {{ name }} that nothing on the
// page fills in, by the place where they appear.
type UnfilledText struct {
	H1        []string `json:"h1,omitempty"`
	Headings  []string `json:"headings,omitempty"`
	ImageAlts []string `json:"image_alts,omitempty"`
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
	Error string `json:"error,omitempty"`
	Lang  string `json:"lang"`
	URL   string `json:"url"`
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
	Feed         bool          `json:"feed,omitempty"`
	URL          string        `json:"url"`
	AnchorText   string        `json:"anchor_text,omitempty"`
	IsInternal   bool          `json:"is_internal"`
	TargetDomain string        `json:"target_domain,omitempty"`
	Placement    LinkPlacement `json:"placement"`
}

// ControlNames counts visible controls without retaining any input values.
type ControlNames struct {
	PlaceholderOnly int `json:"placeholder_only,omitempty"`
	Buttons         int `json:"buttons"`
	// Controls left out because a script or a style may show or name them.
	UnsureButtons    int `json:"unsure_buttons,omitempty"`
	UnsureFields     int `json:"unsure_fields,omitempty"`
	UnnamedButtons   int `json:"unnamed_buttons"`
	Fields           int `json:"fields"`
	UnlabelledFields int `json:"unlabelled_fields"`
	// The page's own style rules hide these when it opens.
	HiddenButtons int `json:"hidden_buttons,omitempty"`
	HiddenFields  int `json:"hidden_fields,omitempty"`
}

// CaptureVersion is raised together with the rules version.
const CaptureVersion = 27

// AccessibilitySignals stores deterministic HTML accessibility facts captured
// during extraction so issue rules can evaluate landmarks, heading hierarchy,
// and unlabelled link controls without reparsing HTML.
//
// Pointer/evaluated flags preserve fail-closed semantics for older SQLite rows
// created before these fields existed.
type AccessibilitySignals struct {
	// Capture is the number of the rules version whose facts were saved. It is 0
	// before version 27. A program that does not know the field refuses the run
	// and does not misread it.
	Capture                  int                 `json:"capture,omitempty"`
	ClientTemplate           *bool               `json:"client_template,omitempty"` // replaced by ContentSignals.Unfilled
	HasNavigation            *bool               `json:"has_navigation,omitempty"`
	SkipLink                 bool                `json:"skip_link,omitempty"`
	LinkLocators             map[string]string   `json:"link_locators,omitempty"`
	Locators                 map[string][]string `json:"locators,omitempty"`
	Elements                 map[string][]string `json:"elements,omitempty"`
	LinkElements             map[string]string   `json:"link_elements,omitempty"`
	EmailLinks               *int                `json:"email_links,omitempty"`
	Controls                 *ControlNames       `json:"controls,omitempty"`
	HasMainLandmark          *bool               `json:"has_main_landmark,omitempty"`
	MainLandmarkCount        int                 `json:"main_landmark_count,omitempty"`
	HeadingOutlineEvaluated  bool                `json:"heading_outline_evaluated,omitempty"`
	LowHeadings              bool                `json:"low_headings,omitempty"` // any named h4 or lower
	HeadingLevelSkips        []string            `json:"heading_level_skips,omitempty"`
	LinkNamesEvaluated       bool                `json:"link_names_evaluated,omitempty"`
	NamedTargets             []string            `json:"named_targets,omitempty"`
	SkippedTargets           []string            `json:"skipped_targets,omitempty"` // links without a name that were not judged
	LinkTargetsObserved      bool                `json:"link_targets_observed,omitempty"`
	UnnamedTargets           []string            `json:"unnamed_targets,omitempty"`
	UnlabelledLinksEvaluated bool                `json:"unlabelled_links_evaluated,omitempty"`
	UnlabelledLinksCount     int                 `json:"unlabelled_links_count,omitempty"`
	HiddenLinksCount         int                 `json:"hidden_links_count,omitempty"` // part of UnlabelledLinksCount
	HiddenTargets            []string            `json:"hidden_targets,omitempty"`     // where these links lead
	UnlabelledLinkExamples   []string            `json:"unlabelled_link_examples,omitempty"`
}

// AICrawlerRole classifies an AI crawler user-agent by its primary function.
type AICrawlerRole string

const (
	CrawlerRoleWeb        AICrawlerRole = "web_search"
	AICrawlerRoleSearch   AICrawlerRole = "search"
	AICrawlerRoleUser     AICrawlerRole = "user_request"
	AICrawlerRoleTraining AICrawlerRole = "training"
)

// AICrawlerPolicy records simulated robots access for the requested target.
// Unknown distinguishes failed policy retrieval from an explicit denial.
type AICrawlerPolicy struct {
	Pages        int           `json:"pages,omitempty"`
	BlockedPages int           `json:"blocked_pages,omitempty"`
	UnknownPages int           `json:"unknown_pages,omitempty"`
	StartBlocked bool          `json:"start_blocked,omitempty"`
	UserAgent    string        `json:"user_agent"`
	Role         AICrawlerRole `json:"role"`
	Allowed      bool          `json:"allowed"`
	Unknown      bool          `json:"unknown,omitempty"`
	Target       string        `json:"target,omitempty"`
	Reason       string        `json:"reason,omitempty"`
	MatchedRule  string        `json:"matched_rule,omitempty"`
	Named        bool          `json:"named,omitempty"` // robots.txt has a group for this agent
}

// SiteAIReadiness captures site-level AI/GEO discovery facts from robots.txt
// and /llms.txt for a target origin.
type SiteAIReadiness struct {
	ID            int64             `json:"id,omitempty"`
	SiteID        int64             `json:"site_id,omitempty"`
	RunID         *int64            `json:"run_id,omitempty"`
	BaseURL       string            `json:"base_url"`
	RobotsURL     string            `json:"robots_url"`
	RobotsStatus  int               `json:"robots_status"`
	RobotsHasHTML bool              `json:"robots_has_html,omitempty"`
	LLMSTxtURL    string            `json:"llms_txt_url"`
	LLMSTxtStatus int               `json:"llms_txt_status"`
	LLMSTxtBytes  int               `json:"llms_txt_bytes"`
	LLMSTxtKind   string            `json:"llms_txt_kind,omitempty"`
	Crawlers      []AICrawlerPolicy `json:"crawlers,omitempty"`
	CheckedAt     string            `json:"checked_at,omitempty"`
}

// DocumentNotes describes body evidence separately from HTTP status and
// permission decisions. Old observations have neither classification.
func (s SiteAIReadiness) DocumentNotes() []string {
	var notes []string
	if s.RobotsHasHTML {
		notes = append(notes, "HTML document markup in /robots.txt. Check for an app fallback after proxy directives. Existing crawler rules were evaluated separately.")
	}
	switch s.LLMSTxtKind {
	case "html":
		notes = append(notes, "The /llms.txt response contains an HTML document. Check the fallback route before treating it as a guide.")
	case "non_text":
		notes = append(notes, "The /llms.txt body is not readable UTF-8 text.")
	case "partial":
		notes = append(notes, "We did not read all of /llms.txt. This check stops after 512 KB.")
	case "empty":
		// An absent optional file has its own finding.
		if s.LLMSTxtStatus >= 300 {
			break
		}
		notes = append(notes, "The /llms.txt response has no usable text.")
	}
	return notes
}

// AnalyticsSource identifies the origin of a stored analytics snapshot.
type AnalyticsSource string

const (
	AnalyticsSourceGSC         AnalyticsSource = "gsc"
	AnalyticsSourceGA4         AnalyticsSource = "ga4"
	AnalyticsSourceAIReferrals AnalyticsSource = "ai_referrals"
	AnalyticsSourceCombined    AnalyticsSource = "combined"
)

// AnalyticsSnapshotMetrics stores normalized, provider-agnostic KPI totals for
// a reporting window so Site Lens can track search, engagement, and AI/LLM
// referral performance longitudinally across the year.
type AnalyticsSnapshotMetrics struct {
	// Measured names the fields that the source supplied, zeros included. Older
	// snapshots lack it, so a zero there may also be a missing number.
	Measured []string `json:"measured,omitempty"`

	// Search Console metrics
	Clicks            int64   `json:"clicks,omitempty"`
	Impressions       int64   `json:"impressions,omitempty"`
	AverageCTR        float64 `json:"average_ctr,omitempty"`
	AveragePosition   float64 `json:"average_position,omitempty"`
	ExternalBacklinks int64   `json:"external_backlinks,omitempty"`
	ReferringDomains  int64   `json:"referring_domains,omitempty"`

	// GA4 / web analytics metrics
	Views               int64   `json:"views,omitempty"`
	Sessions            int64   `json:"sessions,omitempty"`
	ActiveUsers         int64   `json:"active_users,omitempty"`
	KeyEvents           int64   `json:"key_events,omitempty"`
	OrganicSessions     int64   `json:"organic_sessions,omitempty"`
	OrganicKeyEvents    int64   `json:"organic_key_events,omitempty"`
	OrganicConvRate     float64 `json:"organic_conversion_rate,omitempty"`
	AIReferralSessions  int64   `json:"ai_referral_sessions,omitempty"`
	AIReferralKeyEvents int64   `json:"ai_referral_key_events,omitempty"`
	AIReferralConvRate  float64 `json:"ai_referral_conversion_rate,omitempty"`
	AIUniqueLandingURLs int64   `json:"ai_unique_landing_urls,omitempty"`
}

// MarshalJSON writes a measured zero. Without it, a reader cannot tell the
// zero from a number that nobody measured.
func (m AnalyticsSnapshotMetrics) MarshalJSON() ([]byte, error) {
	type plain AnalyticsSnapshotMetrics
	data, err := json.Marshal(plain(m))
	if err != nil {
		return nil, err
	}
	v := reflect.ValueOf(m)
	for i := range v.NumField() {
		key, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		if slices.Contains(m.Measured, key) && v.Field(i).IsZero() {
			data = append(data[:len(data)-1], fmt.Sprintf(",%q:0}", key)...)
		}
	}
	return data, nil
}

// Has reports whether the field with this JSON name holds a measurement.
func (m AnalyticsSnapshotMetrics) Has(name string) bool {
	if slices.Contains(m.Measured, name) {
		return true
	}
	v := reflect.ValueOf(m)
	for i := range v.NumField() {
		if key, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ","); key == name && name != "measured" {
			return !v.Field(i).IsZero()
		}
	}
	return false
}

// AnalyticsPageMetric records page-level search, traffic, backlink, or AI
// citation metrics for one normalized path or URL within a reporting window.
type AnalyticsPageMetric struct {
	URL                string   `json:"url"`
	Clicks             int64    `json:"clicks,omitempty"`
	Impressions        int64    `json:"impressions,omitempty"`
	AveragePosition    float64  `json:"average_position,omitempty"`
	ExternalBacklinks  int64    `json:"external_backlinks,omitempty"`
	ReferringDomains   int64    `json:"referring_domains,omitempty"`
	Views              int64    `json:"views,omitempty"`
	Sessions           int64    `json:"sessions,omitempty"`
	KeyEvents          int64    `json:"key_events,omitempty"`
	AIReferralSessions int64    `json:"ai_referral_sessions,omitempty"`
	AIKeyEvents        int64    `json:"ai_key_events,omitempty"`
	TopAIEngines       []string `json:"top_ai_engines,omitempty"`
}

// AIEngineMetric summarizes referral volume and conversions attributed to one
// AI answer engine (for example, ChatGPT, Perplexity, Claude, Gemini, Copilot).
type AIEngineMetric struct {
	Engine    string  `json:"engine"`
	Sessions  int64   `json:"sessions"`
	Users     int64   `json:"users,omitempty"`
	KeyEvents int64   `json:"key_events,omitempty"`
	ConvRate  float64 `json:"conversion_rate,omitempty"`
}

// AnalyticsSnapshot represents one persisted longitudinal analytics window for
// a site.
type AnalyticsSnapshot struct {
	ID          int64                    `json:"id,omitempty"`
	SiteID      int64                    `json:"site_id,omitempty"`
	Source      AnalyticsSource          `json:"source"`
	PropertyID  string                   `json:"property_id,omitempty"`
	PeriodStart string                   `json:"period_start"` // YYYY-MM-DD
	PeriodEnd   string                   `json:"period_end"`   // YYYY-MM-DD
	CollectedAt string                   `json:"collected_at,omitempty"`
	Metrics     AnalyticsSnapshotMetrics `json:"metrics"`
	TopPages    []AnalyticsPageMetric    `json:"top_pages,omitempty"`
	AIEngines   []AIEngineMetric         `json:"ai_engines,omitempty"`
}
