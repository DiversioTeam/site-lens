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
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	GeneratorVersion = "site-lens-report-v2"
	ScoreModel       = "deterministic-v3"
)

// RunSnapshot is the storage-agnostic input representing one crawl run.
type RunSnapshot struct {
	CapturedValidators   bool
	Rendering            *RenderAudit
	Experience           *ExperienceSummary
	Locale               *seo.LocaleAudit
	Entities             *seo.EntityAudit
	Discovery            *seo.Discovery
	ProviderPolicy       *seo.ProviderPolicySnapshot
	Indexing             []seo.IndexingDecision
	ProjectSlug          string
	ProjectName          string
	SiteID               int64
	BaseURL              string
	BaseDomain           string
	RunID                int64
	State                string
	ConfigJSON           string `json:"-"`
	RuleVersion          string
	LinkRules            string // rules that judged the links, if one rule ran again
	NormalizationVersion string
	CompletionReason     string
	Dispositions         map[string]string
	CreatedAt            string
	StartedAt            string
	CompletedAt          string
	Discovered           int
	Scheduled            int
	Attempted            int
	SavedPagesCount      int
	FailedAttempts       int
	DepthReached         int
	Pages                []PageFact
	Attempts             []AttemptFact
	Links                []LinkFact
	Issues               []seo.DetectedIssue
	SiteAIReadiness      *seo.SiteAIReadiness
	PausedAccess         []seo.AICrawlerPolicy
}

// PageFact is the minimal saved-page projection needed for reporting and diffs.
type PageFact struct {
	RefreshURL          string
	AlternateCount      int
	EmptyBody           bool
	ScriptOnly          bool
	Media               string
	ContentWords        *int
	CanonicalCount      int
	Lang                string
	NoIndex             bool
	NoSnippet           bool
	DirectivesObserved  bool
	ID                  int64
	URL                 string
	CanonicalURL        string
	StatusCode          int
	ContentType         string
	Title               string
	MetaDescription     string
	TextHash            string
	TextUnits           int
	NormalizedTokenHash string
	Images              []seo.ImageReference
	Accessible          seo.AccessibilitySignals
	H1                  string
	H1Count             int
	WordCount           int
	RobotsMeta          string
	JSONLDCount         int
	HasValidJSONLD      bool
	InvalidJSONLDCount  int
	InternalLinksCount  int
	ExternalLinksCount  int
	Depth               int
	ResponseTimeMs      int
}

// AttemptFact is the minimal url_attempts projection for status/error reporting.
type AttemptFact struct {
	ContentType        string `json:"content_type,omitempty"`
	NoIndex            bool   `json:"noindex,omitempty"`
	NoSnippet          bool   `json:"nosnippet,omitempty"`
	DirectivesObserved bool   `json:"directives_observed"`
	URL                string
	StatusCode         *int
	ErrorType          string
	ErrorMessage       string
	RedirectChain      []string
	FinalURL           string            `json:"final_url,omitempty"`
	Redirected         bool              `json:"redirected,omitempty"`
	Hops               []seo.ResponseHop `json:"hops,omitempty"`
}

// LinkFact is the minimal links projection for broken-link referring-page lookup.
type LinkFact struct {
	SourceURL  string
	TargetURL  string
	IsInternal bool
	Placement  string
	AnchorText string
	AsWritten  bool // crawl_external: an old HTTP link is requested as written
}

// ReadURL is the address on this site that the crawl reads for the link, or "".
// An old HTTP link of an HTTPS site is external and read at its HTTPS address.
func (l LinkFact) ReadURL() string {
	if l.IsInternal {
		return l.TargetURL
	}
	if l.AsWritten {
		return ""
	}
	return normalize.SecureKey(l.SourceURL, l.TargetURL)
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
	RunKey         string                         `json:"-"` // Private package manifest only.
	SampleHealth   HealthScores                   `json:"sample_health"`
	Profile        *seo.ProfileAudit              `json:"profile,omitempty"`
	Overlap        *seo.OverlapAudit              `json:"overlap,omitempty"`
	Graph          *seo.GraphAudit                `json:"graph,omitempty"`
	Rendering      *RenderAudit                   `json:"rendering,omitempty"`
	Experience     *ExperienceSummary             `json:"experience,omitempty"`
	Locale         *seo.LocaleAudit               `json:"locale,omitempty"`
	Entities       *seo.EntityAudit               `json:"entities,omitempty"`
	Discovery      *DiscoveryAudit                `json:"discovery,omitempty"`
	ProviderPolicy *seo.ProviderPolicySnapshot    `json:"provider_policy,omitempty"`
	Indexing       []seo.IndexingDecision         `json:"indexing,omitempty"`
	Provenance     ReportProvenance               `json:"provenance"`
	Project        ProjectSummary                 `json:"project"`
	Site           SiteSummary                    `json:"site"`
	Run            RunSummary                     `json:"run"`
	Health         HealthScores                   `json:"health"`
	Coverage       CoverageSummary                `json:"coverage"`
	ClosedURLs     []BrokenURLEntry               `json:"closed_urls,omitempty"` // need a sign-in, or refused the crawl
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
	NormalizationVersion string `json:"normalization_version,omitempty"`
	GeneratorVersion     string `json:"generator_version"`
	ScoreModel           string `json:"score_model"`
	RuleVersion          string `json:"rule_version"`
	SchemaVersion        string `json:"schema_version"`
	GeneratedAt          string `json:"generated_at"`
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

// Exhausted checks older runs that recorded skipped addresses as exhausted.
func (s RunSnapshot) Exhausted() bool {
	return s.State == string(seo.RunCompleted) && seo.SummarizeCrawl(s.Scheduled, s.Attempted, s.SavedPagesCount, s.CompletionReason, s.Dispositions).Reason == "exhausted"
}

// RunSummary captures explicit crawl counters without inferring state.
type RunSummary struct {
	StartURL         string             `json:"start_url,omitempty"`
	Read             int                `json:"read"`
	Notices          []string           `json:"notices,omitempty"`
	Waiting          int                `json:"waiting"`
	OtherForm        string             `json:"other_form,omitempty"` // the same host with or without www
	OtherFormLinks   int                `json:"other_form_links,omitempty"`
	Settings         *EffectiveSettings `json:"settings,omitempty"`
	CompletionReason string             `json:"completion_reason,omitempty"`
	ID               int64              `json:"id"`
	State            string             `json:"state"`
	CreatedAt        string             `json:"created_at"`
	StartedAt        string             `json:"started_at,omitempty"`
	CompletedAt      string             `json:"completed_at,omitempty"`
	Discovered       int                `json:"discovered"`
	Scheduled        int                `json:"scheduled"`
	Attempted        int                `json:"attempted"`
	SavedPages       int                `json:"saved_pages"`
	LeftOut          int                `json:"left_out,omitempty"`
	NotAllowed       int                `json:"not_allowed,omitempty"`
	// Refused counts the attempts that a site asked us to repeat later,
	// and ReadLater the addresses still waiting for that.
	Refused   int `json:"refused_attempts,omitempty"`
	ReadLater int `json:"read_later,omitempty"`
	Failed    int `json:"failed"`
	Elsewhere int `json:"elsewhere,omitempty"` // forwards to another site, which the crawl did not open
	Limited   int `json:"limited,omitempty"`   // cut short by a limit of the crawl itself
	Closed    int `json:"closed,omitempty"`    // need a sign-in, or refused the crawl
	// Addresses of an HTTPS site that its links or its sitemaps still name with http://.
	OldLinks          int `json:"old_http_links,omitempty"`
	OldSitemapEntries int `json:"old_http_sitemap_entries,omitempty"`
	FailedAttempts    int `json:"failed_attempts"`
	DepthReached      int `json:"depth_reached"`
}

// HealthScores summarizes deterministic 0-100 category health scores.
type HealthScores struct {
	Causes            map[string][]string `json:"causes,omitempty"`
	UnavailableReason string              `json:"unavailable_reason,omitempty"`
	Overall           *int                `json:"overall"`
	SEO               *int                `json:"seo"`
	Technical         *int                `json:"technical"`
	Accessibility     *int                `json:"accessibility"`
	AIGEO             *int                `json:"ai_geo"`
}

// CoverageSummary summarizes HTTP status distribution and HTML page metrics.
type CoverageSummary struct {
	DistinctPages             *int `json:"distinct_pages,omitempty"`
	OutsideSeedPath           *int `json:"outside_seed_path,omitempty"`
	StartExcluded             bool `json:"start_excluded,omitempty"`
	noSearch, mostlyClosed    bool
	openPages                 int
	ForwardingPages           int               `json:"forwarding_pages,omitempty"`
	IncompletePreviews        int               `json:"incomplete_preview_pages,omitempty"`
	UnreadOmitted             int               `json:"unread_omitted"`
	ValidatorsCaptured        *int              `json:"validators_captured,omitempty"`
	ConditionalRequests       int               `json:"conditional_requests,omitempty"`
	RevalidatedPages          int               `json:"revalidated_pages,omitempty"`
	ValidationRetries         int               `json:"validation_retries,omitempty"`
	NoSnippetPages            int               `json:"nosnippet_pages"`
	NoindexNonHTML            int               `json:"noindex_non_html"`
	NoSnippetNonHTML          int               `json:"nosnippet_non_html"`
	HTMLWithHeaderEvidence    int               `json:"html_with_header_evidence"`
	NonHTMLWithHeaderEvidence int               `json:"non_html_with_header_evidence"`
	Dispositions              map[string]string `json:"dispositions,omitempty"`
	DispositionCounts         map[string]int    `json:"disposition_counts,omitempty"`
	ObservedURLs              int               `json:"observed_urls"`
	SavedHTMLPages            int               `json:"saved_html_pages"`
	StatusBuckets             map[string]int    `json:"status_buckets"`
	BrokenURLCount            int               `json:"broken_url_count"`
	RedirectURLCount          int               `json:"redirect_url_count"`
	NoindexPages              int               `json:"noindex_pages"`
	NonCanonicalPages         int               `json:"non_canonical_pages"`
	UncountedPages            int               `json:"words_not_counted_pages,omitempty"`
	MedianWordCount           *int              `json:"median_word_count"`
	AvgResponseTimeMs         int               `json:"avg_response_time_ms"`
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
	SamePage bool     `json:"same_page,omitempty"`
	Elements []string `json:"elements,omitempty"`
	URL      string   `json:"url"`
	Details  string   `json:"details,omitempty"`
}

// IssueGroupSummary aggregates findings for one deterministic control code.
type IssueGroupSummary struct {
	hidden, otherHost    bool              // see hiddenAtFirst and canonicalSite
	skipLink, noSkipLink bool              // whether pages with and without such a link are affected
	otherReason          bool              // whether canonical tags have more than one cause
	templateOnly         bool              // whether the template element is the whole cause on every page
	PageLabel            string            `json:"page_label,omitempty"`
	TemplateElement      string            `json:"template_element,omitempty"`
	TemplatePages        int               `json:"template_pages,omitempty"`
	InfoPages            int               `json:"info_pages,omitempty"`
	Scope                string            `json:"scope"`
	EligibleCount        int               `json:"eligible_count"`
	Code                 string            `json:"code"`
	Title                string            `json:"title"`
	Severity             seo.IssueSeverity `json:"severity"`
	Category             seo.IssueCategory `json:"category"`
	Count                int               `json:"count"`
	AffectedPct          float64           `json:"affected_pct"`
	Summary              string            `json:"summary,omitempty"`
	WhyItMatters         string            `json:"why_it_matters,omitempty"`
	HowToFix             []string          `json:"how_to_fix,omitempty"`
	EvidenceFields       []string          `json:"evidence_fields,omitempty"`
	Examples             []IssueExample    `json:"examples,omitempty"`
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
	PausedAccess            []seo.AICrawlerPolicy `json:"paused_access,omitempty"`
	PagesWithValidJSONLD    int                   `json:"pages_with_valid_json_ld"`
	StructuredDataCoverage  float64               `json:"structured_data_coverage_pct"`
	MissingStructuredData   int                   `json:"missing_structured_data"`
	InvalidJSONLDPages      int                   `json:"invalid_json_ld_pages"`
	RawMarkupPollutionPages int                   `json:"raw_markup_pollution_pages"`
	WeakAnswerReadiness     int                   `json:"weak_answer_readiness_pages"`
	SiteCheck               *seo.SiteAIReadiness  `json:"site_check,omitempty"`
}

// AccessibilitySummary distills deterministic HTML accessibility counts.
type AccessibilitySummary struct {
	EmailLinks            *int   `json:"email_links,omitempty"`
	Scope                 string `json:"scope,omitempty"`
	UnnamedButtons        *int   `json:"unnamed_buttons,omitempty"`
	UnlabelledFields      *int   `json:"unlabelled_fields,omitempty"`
	MissingH1             int    `json:"missing_h1"`
	MultipleH1            int    `json:"multiple_h1"`
	MissingHTMLLang       int    `json:"missing_html_lang"`
	MissingImageAlt       int    `json:"missing_image_alt"`
	EmptyAnchorText       int    `json:"empty_anchor_text"`
	UnlabelledLinks       int    `json:"unlabelled_links"`
	MissingMainLandmark   int    `json:"missing_main_landmark"`
	MultipleMainLandmarks int    `json:"multiple_main_landmarks"`
	HeadingLevelSkips     int    `json:"heading_level_skips"`
}

// RunDiff describes confirmed changes between a baseline run and a target run.
type RunDiff struct {
	// Findings, by code and address, that are not repaired there. The
	// list of changes names a page once and can leave such an address out.
	open map[string]bool

	ScoreModel             string            `json:"score_model,omitempty"`
	DiscoveryNote          string            `json:"discovery_note,omitempty"`
	Totals                 *ComparisonTotals `json:"totals,omitempty"`
	GeneratorVersion       string            `json:"generator_version,omitempty"`
	IncompatibleReason     string            `json:"incompatible_reason,omitempty"`
	ScoreUnavailableReason string            `json:"score_unavailable_reason,omitempty"`
	ComparablePages        int               `json:"comparable_pages"`
	URLCounts              URLChangeCounts   `json:"url_counts"`
	UnobservedURLs         []string          `json:"unobserved_urls,omitempty"`
	UnobservedBrokenURLs   []string          `json:"unobserved_broken_urls,omitempty"`
	NowClosedURLs          []string          `json:"now_closed_urls,omitempty"` // opened before, now 401 or 403
	StillBrokenURLs        []string          `json:"still_broken_urls,omitempty"`
	FirstSeenBrokenURLs    []string          `json:"first_seen_broken_urls,omitempty"`
	WithdrawnURLs          []string          `json:"withdrawn_urls,omitempty"`
	MovedURLs              []URLMove         `json:"moved_urls,omitempty"`
	FindingCounts          map[string]int    `json:"finding_counts,omitempty"`
	FindingChanges         []FindingChange   `json:"finding_changes,omitempty"`
	BaseRunID              int64             `json:"base_run_id"`
	BaseCreatedAt          string            `json:"base_created_at"`
	TargetRunID            int64             `json:"target_run_id"`
	TargetCreatedAt        string            `json:"target_created_at"`
	SavedPagesDelta        int               `json:"saved_pages_delta"`
	BrokenURLsDelta        int               `json:"broken_urls_delta"`
	TotalIssuesDelta       int               `json:"total_issues_delta"`
	OverallScoreDelta      *int              `json:"overall_score_delta"`
	SEOScoreDelta          *int              `json:"seo_score_delta"`
	TechnicalScoreDelta    *int              `json:"technical_score_delta"`
	A11yScoreDelta         *int              `json:"accessibility_score_delta"`
	AIGEOScoreDelta        *int              `json:"ai_geo_score_delta"`
	AddedURLs              []string          `json:"added_urls,omitempty"`
	RemovedURLs            []string          `json:"removed_urls,omitempty"`
	NewlyBrokenURLs        []string          `json:"newly_broken_urls,omitempty"`
	FixedBrokenURLs        []string          `json:"fixed_broken_urls,omitempty"`
	IssueCodeDeltas        []IssueCodeDelta  `json:"issue_code_deltas,omitempty"`
}

// ComparisonTotals is absent from older comparisons that only saved changes.
type ComparisonTotals struct {
	BasePages    int `json:"base_pages"`
	TargetPages  int `json:"target_pages"`
	BaseIssues   int `json:"base_issues"`
	TargetIssues int `json:"target_issues"`
}

// URLChangeCounts preserves full counts when example lists are truncated.
type URLChangeCounts struct {
	Added            int `json:"added"`
	Removed          int `json:"removed"`
	Moved            int `json:"moved"`
	Withdrawn        int `json:"withdrawn"`
	Unobserved       int `json:"unobserved"`
	NewlyBroken      int `json:"newly_broken"`
	FirstSeenBroken  int `json:"first_seen_broken"`
	StillBroken      int `json:"still_broken"`
	FixedBroken      int `json:"fixed_broken"`
	UnobservedBroken int `json:"unobserved_broken"`
	NowClosed        int `json:"now_closed,omitempty"`
}

type URLMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// FindingChange identifies a finding independent of run-local database IDs.
type FindingChange struct {
	Scope  string `json:"scope"`
	URL    string `json:"url"`
	Code   string `json:"issue_code"`
	Target string `json:"target,omitempty"`
	Change string `json:"change"`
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
	BreakReason          string       `json:"break_reason,omitempty"`
	RuleVersion          string       `json:"rule_version,omitempty"`
	NormalizationVersion string       `json:"normalization_version,omitempty"`
	RunID                int64        `json:"run_id"`
	Date                 string       `json:"date"`
	State                string       `json:"state"`
	SavedPages           int          `json:"saved_pages"`
	BrokenURLs           int          `json:"broken_urls"`
	TotalIssues          int          `json:"total_issues"`
	Health               HealthScores `json:"health"`
	JSONLDPercent        float64      `json:"json_ld_coverage_pct"`
}
