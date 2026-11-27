// Package report turns stored crawl facts, deterministic issue findings,
// historical runs, and optional longitudinal analytics snapshots into
// reproducible JSON, Markdown, Stakeholder HTML, and Technical HTML outputs.
//
// Boundary rule:
//   - internal/report does NOT import internal/storage. Callers hydrate
//     RunSnapshot values through internal/adapter so report generation and
//     diffing stay fast, deterministic, and testable without SQLite.
package report

import (
	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	GeneratorVersion = "site-lens-report-v1"
	ScoreModel       = "deterministic-v1"
)

// RunSnapshot is the storage-agnostic input representing one crawl run.
type RunSnapshot struct {
	ProjectSlug     string
	ProjectName     string
	SiteID          int64
	BaseURL         string
	BaseDomain      string
	RunID           int64
	State           string
	ConfigJSON      string
	CreatedAt       string
	StartedAt       string
	CompletedAt     string
	Discovered      int
	Scheduled       int
	Attempted       int
	SavedPagesCount int
	FailedAttempts  int
	DepthReached    int
	Pages           []PageFact
	Attempts        []AttemptFact
	Links           []LinkFact
	Issues          []seo.DetectedIssue
	SiteAIReadiness *seo.SiteAIReadiness
}

// PageFact is the minimal saved-page projection needed for reporting and diffs.
type PageFact struct {
	ID                 int64
	URL                string
	CanonicalURL       string
	StatusCode         int
	ContentType        string
	Title              string
	H1                 string
	H1Count            int
	WordCount          int
	RobotsMeta         string
	HasValidJSONLD     bool
	InvalidJSONLDCount int
	InternalLinksCount int
	ExternalLinksCount int
	Depth              int
	ResponseTimeMs     int
}

// AttemptFact is the minimal url_attempts projection for status/error reporting.
type AttemptFact struct {
	URL           string
	StatusCode    *int
	ErrorType     string
	ErrorMessage  string
	RedirectChain []string
}

// LinkFact is the minimal links projection for broken-link referring-page lookup.
type LinkFact struct {
	SourceURL  string
	TargetURL  string
	IsInternal bool
	Placement  string
}

// BuildOptions controls optional comparison, longitudinal history, and
// analytics enrichment when building a ReportData payload.
type BuildOptions struct {
	BaselineRun   *RunSnapshot
	HistoryRuns   []RunSnapshot
	Analytics     []seo.AnalyticsSnapshot
	SchemaVersion string
	RuleVersion   string
	GeneratedAt   string
}

// ReportData is the complete, deterministic, machine-readable report structure.
type ReportData struct {
	Provenance     ReportProvenance               `json:"provenance"`
	Project        ProjectSummary                 `json:"project"`
	Site           SiteSummary                    `json:"site"`
	Run            RunSummary                     `json:"run"`
	Health         HealthScores                   `json:"health"`
	Coverage       CoverageSummary                `json:"coverage"`
	BrokenURLs     []BrokenURLEntry               `json:"broken_urls,omitempty"`
	SeverityCounts map[seo.IssueSeverity]int      `json:"severity_counts"`
	CategoryCounts map[seo.IssueCategory]int      `json:"category_counts"`
	IssueGroups    []IssueGroupSummary            `json:"issue_groups,omitempty"`
	PriorityFixes  []PriorityFix                  `json:"priority_fixes,omitempty"`
	AIGEO          AIGEOSummary                   `json:"ai_geo"`
	Accessibility  AccessibilitySummary           `json:"accessibility"`
	Diff           *RunDiff                       `json:"diff,omitempty"`
	Trend          []TrendPoint                   `json:"trend,omitempty"`
	Analytics      *analytics.LongitudinalSummary `json:"analytics,omitempty"`
}

// ReportProvenance anchors every report to its exact generating code and rules.
type ReportProvenance struct {
	GeneratorVersion string `json:"generator_version"`
	ScoreModel       string `json:"score_model"`
	RuleVersion      string `json:"rule_version"`
	SchemaVersion    string `json:"schema_version"`
	GeneratedAt      string `json:"generated_at"`
}

// ProjectSummary identifies the project in report headers.
type ProjectSummary struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// SiteSummary identifies the target site in report headers.
type SiteSummary struct {
	ID         int64  `json:"id"`
	BaseURL    string `json:"base_url"`
	BaseDomain string `json:"base_domain"`
}

// RunSummary captures explicit crawl counters without inferring state.
type RunSummary struct {
	ID             int64  `json:"id"`
	State          string `json:"state"`
	CreatedAt      string `json:"created_at"`
	StartedAt      string `json:"started_at,omitempty"`
	CompletedAt    string `json:"completed_at,omitempty"`
	Discovered     int    `json:"discovered"`
	Scheduled      int    `json:"scheduled"`
	Attempted      int    `json:"attempted"`
	SavedPages     int    `json:"saved_pages"`
	FailedAttempts int    `json:"failed_attempts"`
	DepthReached   int    `json:"depth_reached"`
}

// HealthScores summarizes deterministic 0-100 category health scores.
type HealthScores struct {
	Overall       int `json:"overall"`
	SEO           int `json:"seo"`
	Technical     int `json:"technical"`
	Accessibility int `json:"accessibility"`
	AIGEO         int `json:"ai_geo"`
}

// CoverageSummary summarizes HTTP status distribution and HTML page metrics.
type CoverageSummary struct {
	SavedHTMLPages    int            `json:"saved_html_pages"`
	StatusBuckets     map[string]int `json:"status_buckets"`
	BrokenURLCount    int            `json:"broken_url_count"`
	RedirectURLCount  int            `json:"redirect_url_count"`
	NoindexPages      int            `json:"noindex_pages"`
	NonCanonicalPages int            `json:"non_canonical_pages"`
	MedianWordCount   int            `json:"median_word_count"`
	AvgResponseTimeMs int            `json:"avg_response_time_ms"`
}

// BrokenURLEntry pairs a broken (4xx/5xx/network error) URL with the internal
// pages linking to it.
type BrokenURLEntry struct {
	URL            string   `json:"url"`
	StatusCode     *int     `json:"status_code,omitempty"`
	ErrorType      string   `json:"error_type,omitempty"`
	ErrorMessage   string   `json:"error_message,omitempty"`
	ReferringCount int      `json:"referring_count"`
	ReferringPages []string `json:"referring_pages,omitempty"`
}

// IssueExample represents one affected URL sample inside an IssueGroupSummary.
type IssueExample struct {
	URL     string `json:"url"`
	Details string `json:"details,omitempty"`
}

// IssueGroupSummary aggregates findings for one deterministic control code.
type IssueGroupSummary struct {
	Code           string            `json:"code"`
	Title          string            `json:"title"`
	Severity       seo.IssueSeverity `json:"severity"`
	Category       seo.IssueCategory `json:"category"`
	Count          int               `json:"count"`
	AffectedPct    float64           `json:"affected_pct"`
	Summary        string            `json:"summary,omitempty"`
	WhyItMatters   string            `json:"why_it_matters,omitempty"`
	HowToFix       []string          `json:"how_to_fix,omitempty"`
	EvidenceFields []string          `json:"evidence_fields,omitempty"`
	Examples       []IssueExample    `json:"examples,omitempty"`
}

// PriorityFix is a ranked remediation recommendation derived strictly from
// confirmed crawl facts and deterministic issue rules.
type PriorityFix struct {
	Priority     string            `json:"priority"` // P0 | P1 | P2
	Code         string            `json:"code"`
	Title        string            `json:"title"`
	Category     seo.IssueCategory `json:"category"`
	Severity     seo.IssueSeverity `json:"severity"`
	Affected     int               `json:"affected"`
	AffectedPct  float64           `json:"affected_pct"`
	WhyItMatters string            `json:"why_it_matters"`
	HowToFix     []string          `json:"how_to_fix"`
	SampleURLs   []string          `json:"sample_urls,omitempty"`
}

// AIGEOSummary distills deterministic AI/GEO readiness facts for the run.
type AIGEOSummary struct {
	PagesWithValidJSONLD    int                  `json:"pages_with_valid_json_ld"`
	StructuredDataCoverage  float64              `json:"structured_data_coverage_pct"`
	MissingStructuredData   int                  `json:"missing_structured_data"`
	InvalidJSONLDPages      int                  `json:"invalid_json_ld_pages"`
	RawMarkupPollutionPages int                  `json:"raw_markup_pollution_pages"`
	WeakAnswerReadiness     int                  `json:"weak_answer_readiness_pages"`
	SiteCheck               *seo.SiteAIReadiness `json:"site_check,omitempty"`
}

// AccessibilitySummary distills deterministic HTML accessibility counts.
type AccessibilitySummary struct {
	MissingH1             int `json:"missing_h1"`
	MultipleH1            int `json:"multiple_h1"`
	MissingHTMLLang       int `json:"missing_html_lang"`
	MissingImageAlt       int `json:"missing_image_alt"`
	EmptyAnchorText       int `json:"empty_anchor_text"`
	UnlabelledLinks       int `json:"unlabelled_links"`
	MissingMainLandmark   int `json:"missing_main_landmark"`
	MultipleMainLandmarks int `json:"multiple_main_landmarks"`
	HeadingLevelSkips     int `json:"heading_level_skips"`
}

// RunDiff describes confirmed changes between a baseline run and a target run.
type RunDiff struct {
	BaseRunID         int64            `json:"base_run_id"`
	BaseCreatedAt     string           `json:"base_created_at"`
	TargetRunID       int64            `json:"target_run_id"`
	TargetCreatedAt   string           `json:"target_created_at"`
	SavedPagesDelta   int              `json:"saved_pages_delta"`
	BrokenURLsDelta   int              `json:"broken_urls_delta"`
	TotalIssuesDelta  int              `json:"total_issues_delta"`
	OverallScoreDelta int              `json:"overall_score_delta"`
	SEOScoreDelta     int              `json:"seo_score_delta"`
	A11yScoreDelta    int              `json:"accessibility_score_delta"`
	AIGEOScoreDelta   int              `json:"ai_geo_score_delta"`
	AddedURLs         []string         `json:"added_urls,omitempty"`
	RemovedURLs       []string         `json:"removed_urls,omitempty"`
	NewlyBrokenURLs   []string         `json:"newly_broken_urls,omitempty"`
	FixedBrokenURLs   []string         `json:"fixed_broken_urls,omitempty"`
	IssueCodeDeltas   []IssueCodeDelta `json:"issue_code_deltas,omitempty"`
}

// IssueCodeDelta captures the change in findings for one issue code between runs.
type IssueCodeDelta struct {
	Code        string            `json:"code"`
	Title       string            `json:"title"`
	Category    seo.IssueCategory `json:"category"`
	BaseCount   int               `json:"base_count"`
	TargetCount int               `json:"target_count"`
	Delta       int               `json:"delta"`
}

// TrendPoint captures one chronological point in a site's longitudinal history.
type TrendPoint struct {
	RunID         int64        `json:"run_id"`
	Date          string       `json:"date"`
	State         string       `json:"state"`
	SavedPages    int          `json:"saved_pages"`
	BrokenURLs    int          `json:"broken_urls"`
	TotalIssues   int          `json:"total_issues"`
	Health        HealthScores `json:"health"`
	JSONLDPercent float64      `json:"json_ld_coverage_pct"`
}
