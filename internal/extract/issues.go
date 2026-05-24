package extract

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Issue-rule flow:
//
//	stored page facts ──eligibility gate──▶ deterministic rules ──▶ seo.DetectedIssue
//
// The engine accepts IssuePage values instead of storage rows or raw HTML so it
// stays side-effect-free. Callers decide where facts come from and where issues
// are stored; this package only decides whether a rule matches.
const (
	// DefaultIssueRuleVersion is the stable version label stored with issues
	// produced by this deterministic rule set. Bump it when rule semantics or
	// default thresholds change in a way that affects report output.
	DefaultIssueRuleVersion = "extraction-issues-v7"

	// DefaultThinContentWordThreshold is intentionally conservative. It flags
	// pages that have enough extracted text signal to evaluate, but very little
	// body copy for search/report purposes.
	DefaultThinContentWordThreshold = 300

	// DefaultDuplicateContentMinWordCount avoids calling tiny boilerplate-only
	// pages duplicate content just because their normalized token stream matches.
	DefaultDuplicateContentMinWordCount = 50

	// Metadata length thresholds use normalized text length in runes. Missing
	// fields are handled by their own rules and are not double-counted here.
	DefaultTitleTooShortMin           = 12
	DefaultTitleTooLongMax            = 60
	DefaultMetaDescriptionTooShortMin = 20
	DefaultMetaDescriptionTooLongMax  = 160

	maxDuplicateIssueExampleURLs = 3
	contentSignalHashHexLength   = sha256.Size * 2

	IssueCodeMissingTitle               = "missing_title"
	IssueCodeTitleTooShort              = "title_too_short"
	IssueCodeTitleTooLong               = "title_too_long"
	IssueCodeMissingMetaDescription     = "missing_meta_description"
	IssueCodeMetaDescriptionTooShort    = "meta_description_too_short"
	IssueCodeMetaDescriptionTooLong     = "meta_description_too_long"
	IssueCodeMissingH1                  = "missing_h1"
	IssueCodeMultipleH1                 = "multiple_h1"
	IssueCodeMissingImageAlt            = "missing_image_alt"
	IssueCodeNoindexRobotsMeta          = "noindex_robots_meta"
	IssueCodeCanonicalMissing           = "canonical_missing"
	IssueCodeCanonicalInvalid           = "canonical_invalid"
	IssueCodeCanonicalDiffers           = "canonical_points_to_different_url"
	IssueCodeCanonicalHostDiffers       = "canonical_host_differs"
	IssueCodeThinContent                = "thin_content"
	IssueCodeDuplicateTitle             = "duplicate_title"
	IssueCodeDuplicateMetaDescription   = "duplicate_meta_description"
	IssueCodeDuplicateContentNormalized = "duplicate_content_normalized"
)

// issueRuleDefinitions is the deterministic extraction rule catalog.
//
// Think of each entry like a lightweight SEO/GEO control:
//
//	definition  -> what the rule means and how to fix it
//	detector    -> stored-fact predicate that decides pass/fail
//	issue row   -> evidence that one page currently failed
//
// Keep remediation text here, not in CLI/report views. Future admin UI can show
// this catalog beside findings and can let users rerun a single control after
// they fix a page.
var issueRuleDefinitions = []seo.IssueRuleDefinition{
	{
		Code:         IssueCodeMissingTitle,
		Title:        "Missing title tag",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page does not have an extracted title tag.",
		WhyItMatters: "Titles are one of the clearest page-topic signals for search results, browser tabs, and AI summaries.",
		HowToFix: []string{
			"Add a concise, unique <title> element in the document <head>.",
			"Make the title describe the page-specific topic or intent.",
		},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:         IssueCodeTitleTooShort,
		Title:        "Title tag is too short",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page title is present but below the configured length floor.",
		WhyItMatters: "Very short titles often do not give search engines, users, or AI systems enough context to distinguish the page.",
		HowToFix: []string{
			"Rewrite the title so it clearly names the page topic.",
			"Include enough page-specific context to meet the title length threshold without keyword stuffing.",
		},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:         IssueCodeTitleTooLong,
		Title:        "Title tag is too long",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page title is present but above the configured length ceiling.",
		WhyItMatters: "Overly long titles are harder to scan and may be truncated in search results or AI-generated citations.",
		HowToFix: []string{
			"Shorten the title to the main page topic and strongest differentiator.",
			"Move secondary phrases into headings or body copy instead of the title tag.",
		},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:         IssueCodeMissingMetaDescription,
		Title:        "Missing meta description",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page does not have an extracted meta description.",
		WhyItMatters: "Descriptions help search snippets, reports, and AI summaries understand the page's intended promise.",
		HowToFix: []string{
			"Add a <meta name=\"description\" content=\"...\"> tag in the document <head>.",
			"Write a page-specific summary that reflects the visible content.",
		},
		EvidenceFields: []string{"saved_pages.meta_description"},
	},
	{
		Code:         IssueCodeMetaDescriptionTooShort,
		Title:        "Meta description is too short",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The meta description is present but below the configured length floor.",
		WhyItMatters: "Very short descriptions often fail to summarize the page well enough for snippets, reports, or AI prompts.",
		HowToFix: []string{
			"Expand the description to summarize the page-specific value or answer.",
			"Avoid generic descriptions that could apply to many pages.",
		},
		EvidenceFields: []string{"saved_pages.meta_description"},
	},
	{
		Code:         IssueCodeMetaDescriptionTooLong,
		Title:        "Meta description is too long",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The meta description is present but above the configured length ceiling.",
		WhyItMatters: "Overly long descriptions may be truncated and can bury the page's main point.",
		HowToFix: []string{
			"Condense the description to the page's primary topic and benefit.",
			"Move extra details into body copy or structured content.",
		},
		EvidenceFields: []string{"saved_pages.meta_description"},
	},
	{
		Code:         IssueCodeMissingH1,
		Title:        "Missing H1",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page does not have an extracted H1 heading.",
		WhyItMatters: "A clear H1 helps users, crawlers, and AI systems identify the primary page topic.",
		HowToFix: []string{
			"Add one visible, descriptive <h1> element to the page body.",
			"Use the H1 for the page's primary topic, not navigation or branding text.",
		},
		EvidenceFields: []string{"saved_pages.h1", "saved_pages.h1_count"},
	},
	{
		Code:         IssueCodeMultipleH1,
		Title:        "Multiple H1 headings",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page has more than one non-empty H1 heading.",
		WhyItMatters: "Multiple primary headings can make the page topic harder to interpret for users, crawlers, and AI systems.",
		HowToFix: []string{
			"Keep one H1 for the main page topic.",
			"Change secondary primary-looking headings to H2 or lower-level headings.",
		},
		EvidenceFields: []string{"saved_pages.h1", "saved_pages.h1_count"},
	},
	{
		Code:         IssueCodeMissingImageAlt,
		Title:        "Image alt attribute is missing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "One or more stored image references are known to be missing an alt attribute.",
		WhyItMatters: "Meaningful images should provide alt text for screen-reader users, and missing alt attributes reduce accessible image context in reports and audits.",
		HowToFix: []string{
			"Add an alt attribute to meaningful images and write descriptive alt text.",
			"For decorative images, keep an explicit empty alt attribute (alt=\"\") so assistive technology can safely ignore them.",
		},
		EvidenceFields: []string{"saved_pages.images_json"},
	},
	{
		Code:         IssueCodeNoindexRobotsMeta,
		Title:        "Page is marked noindex",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The robots meta directives include noindex or none.",
		WhyItMatters: "A crawlable page marked noindex may be intentionally hidden from search, or it may be accidentally blocking visibility.",
		HowToFix: []string{
			"Confirm whether the page should be indexable.",
			"If it should appear in search, remove noindex/none from the robots meta directives.",
		},
		EvidenceFields: []string{"saved_pages.robots_meta"},
	},
	{
		Code:         IssueCodeCanonicalMissing,
		Title:        "Missing canonical URL",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page does not have a stored canonical URL.",
		WhyItMatters: "Canonical facts are needed to explain preferred URLs and reason about duplicates or variants.",
		HowToFix: []string{
			"Add a <link rel=\"canonical\" href=\"https://...\"> tag.",
			"Use an absolute HTTP(S) URL for the preferred version of the page.",
		},
		EvidenceFields: []string{"saved_pages.canonical_url"},
	},
	{
		Code:         IssueCodeCanonicalInvalid,
		Title:        "Invalid canonical URL",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The stored canonical URL is present but not an absolute HTTP(S) URL.",
		WhyItMatters: "Invalid canonicals cannot reliably identify the preferred URL for search or duplicate analysis.",
		HowToFix: []string{
			"Replace the canonical value with an absolute https:// or http:// URL.",
			"Avoid javascript:, mailto:, relative-only, or malformed canonical URLs.",
		},
		EvidenceFields: []string{"saved_pages.canonical_url"},
	},
	{
		Code:         IssueCodeCanonicalDiffers,
		Title:        "Canonical URL points to a different page URL",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "The stored canonical URL differs from the saved page URL after normalization on the same host.",
		WhyItMatters: "A different canonical may be intentional, but it changes which URL Site Lens should treat as the preferred version when reviewing duplicates and variants.",
		HowToFix: []string{
			"Review whether the canonical should intentionally point away from this page.",
			"If this page is the preferred version, update the canonical to match the page URL.",
		},
		EvidenceFields: []string{"saved_pages.normalized_url", "saved_pages.canonical_url"},
	},
	{
		Code:         IssueCodeCanonicalHostDiffers,
		Title:        "Canonical URL uses a different host",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "The stored canonical URL resolves to a different host than the saved page URL.",
		WhyItMatters: "A host-level canonical difference may be intentional, but it changes which site or subdomain is being declared as the preferred owner of this content.",
		HowToFix: []string{
			"Review whether the canonical should intentionally point to another host or subdomain.",
			"If this host should own the page, update the canonical to use the same preferred host.",
		},
		EvidenceFields: []string{"saved_pages.normalized_url", "saved_pages.canonical_url"},
	},
	{
		Code:         IssueCodeThinContent,
		Title:        "Thin content",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryContent,
		Summary:      "The page has a text signal, but the extracted word count is below the configured threshold.",
		WhyItMatters: "Pages with very little visible text may not answer a search intent or provide enough context for AI answer engines.",
		HowToFix: []string{
			"Add useful visible content that directly answers the page's target intent.",
			"If the page is intentionally short, make sure structured content, headings, and metadata clarify its purpose.",
		},
		EvidenceFields: []string{"saved_pages.word_count", "saved_pages.text_hash"},
	},
	{
		Code:         IssueCodeDuplicateTitle,
		Title:        "Duplicate title",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryContent,
		Summary:      "The same normalized non-empty title appears on multiple eligible pages in the run.",
		WhyItMatters: "Duplicate titles make pages harder to distinguish in search results, reports, and AI summaries.",
		HowToFix: []string{
			"Rewrite each duplicated title to describe the specific page.",
			"Keep shared brand text secondary to page-specific topic text.",
		},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:         IssueCodeDuplicateMetaDescription,
		Title:        "Duplicate meta description",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryContent,
		Summary:      "The same normalized non-empty meta description appears on multiple eligible pages in the run.",
		WhyItMatters: "Duplicate descriptions weaken page-specific summaries and can make report findings harder to interpret.",
		HowToFix: []string{
			"Write a unique description for each duplicated page.",
			"Summarize what is different about that page's content or intent.",
		},
		EvidenceFields: []string{"saved_pages.meta_description"},
	},
	{
		Code:         IssueCodeDuplicateContentNormalized,
		Title:        "Duplicate normalized content",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryContent,
		Summary:      "The same normalized content fingerprint appears on multiple eligible pages with enough extracted text.",
		WhyItMatters: "Pages with the same normalized body content can compete with each other and confuse canonical/reporting decisions.",
		HowToFix: []string{
			"Decide which page is the preferred version and canonicalize duplicates when appropriate.",
			"If each page should be unique, rewrite the body content to serve a distinct intent.",
		},
		EvidenceFields: []string{"saved_pages.word_count", "saved_pages.text_hash", "saved_pages.content_signals_json"},
	},
}

var issueRuleDefinitionByCode = func() map[string]seo.IssueRuleDefinition {
	definitions := make(map[string]seo.IssueRuleDefinition, len(issueRuleDefinitions))
	for _, definition := range issueRuleDefinitions {
		definitions[definition.Code] = definition
	}
	return definitions
}()

// IssueRuleDefinitions returns a stable copy of the extraction rule catalog.
// Callers can use it to show users what each rule means and how to resolve it.
func IssueRuleDefinitions() []seo.IssueRuleDefinition {
	definitions := make([]seo.IssueRuleDefinition, 0, len(issueRuleDefinitions))
	for _, definition := range issueRuleDefinitions {
		definitions = append(definitions, cloneIssueRuleDefinition(definition))
	}
	return definitions
}

// IssueRuleDefinition returns one rule catalog entry by stable issue code.
func IssueRuleDefinition(code string) (seo.IssueRuleDefinition, bool) {
	definition, ok := issueRuleDefinitionByCode[strings.TrimSpace(code)]
	if !ok {
		return seo.IssueRuleDefinition{}, false
	}
	return cloneIssueRuleDefinition(definition), true
}

func cloneIssueRuleDefinition(definition seo.IssueRuleDefinition) seo.IssueRuleDefinition {
	definition.HowToFix = append([]string(nil), definition.HowToFix...)
	definition.EvidenceFields = append([]string(nil), definition.EvidenceFields...)
	return definition
}

// IssuePage is the page-local fact shape consumed by deterministic issue rules.
// It deliberately mirrors stored/extracted facts instead of accepting raw HTML:
// issue analysis should not re-fetch or re-parse pages.
type IssuePage struct {
	ID              int64
	RunID           int64
	URL             string
	StatusCode      int
	ContentType     string
	Title           string
	MetaDescription string
	H1              string
	H1Count         int
	CanonicalURL    string
	RobotsMeta      string
	WordCount       int
	TextHash        string
	ContentSignals  seo.ContentSignals
	// Images carries the stored image facts needed by deterministic image rules.
	//
	// First principle:
	//
	//	rules should use saved facts
	//	not reparsed HTML
	//
	// For image-alt checks, the important distinction is not just Alt text but
	// whether the alt attribute was present at all. seo.ImageReference.HasAlt
	// preserves that extraction-time fact across storage and reruns.
	Images []seo.ImageReference
}

// IssueRuleEngine evaluates versioned deterministic SEO/content rules over a
// run's saved HTML pages.
//
// The knobs are intentionally plain integers/strings so a caller can build a
// tiny test engine without a config object. withDefaults() turns zero values
// back into production defaults before any issue rows are emitted.
type IssueRuleEngine struct {
	RuleVersion                  string
	ThinContentWordThreshold     int
	DuplicateContentMinWordCount int
}

// NewIssueRuleEngine returns the default deterministic issue engine.
func NewIssueRuleEngine() IssueRuleEngine {
	return IssueRuleEngine{
		RuleVersion:                  DefaultIssueRuleVersion,
		ThinContentWordThreshold:     DefaultThinContentWordThreshold,
		DuplicateContentMinWordCount: DefaultDuplicateContentMinWordCount,
	}
}

// IssueAnalysisOptions narrows which issue rows are returned from a rule run.
//
// The engine still evaluates against the full supplied page set. That matters
// for grouped controls such as duplicate_title or duplicate_content_normalized:
// a single page can only be judged as duplicate when its peers are available.
type IssueAnalysisOptions struct {
	RuleCodes []string
	PageURLs  []string
}

// AnalyzePages evaluates eligible pages and returns deterministic issues in
// input page order.
//
// The method has two passes:
//
//  1. Build an eligible page list and duplicate-group indexes.
//  2. Emit page-local issues plus duplicate issues in page order.
//
// Eligibility is explicit: rules apply only to successful saved HTML pages, so
// failed attempts and non-HTML attempts should never be converted into IssuePage
// values for this engine.
func (e IssueRuleEngine) AnalyzePages(pages []IssuePage) []seo.DetectedIssue {
	return e.AnalyzePagesWithOptions(pages, IssueAnalysisOptions{})
}

// AnalyzePagesWithOptions evaluates rules against the full page set, then
// returns only findings that match the requested scope.
//
// This is the rule-engine foundation for GRC-style workflows:
//
//	fix one page/control
//	      │
//	      ▼
//	rerun one rule for one page
//	      │
//	      ▼
//	replace only that scoped evidence row
//
// Grouped rules still see every page, but output can be limited to the control
// and page the user asked to verify.
func (e IssueRuleEngine) AnalyzePagesWithOptions(pages []IssuePage, options IssueAnalysisOptions) []seo.DetectedIssue {
	e = e.withDefaults()

	eligible := make([]IssuePage, 0, len(pages))
	for _, page := range pages {
		if page.eligibleForHTMLRules() {
			eligible = append(eligible, page)
		}
	}

	// Duplicate rules are grouped once, then read back in page order:
	//
	//	eligible pages ─▶ comparable key ─▶ map[key][]IssuePage
	//
	// That keeps the first deterministic duplicate pass O(n). The content key
	// comes from stored ContentSignals, not MainText, so issue analysis can rerun
	// without reparsing HTML or scanning full body text.
	titleGroups := duplicateGroups(eligible, func(page IssuePage) string { return comparableText(page.Title) })
	metaDescriptionGroups := duplicateGroups(eligible, func(page IssuePage) string { return comparableText(page.MetaDescription) })
	contentGroups := duplicateGroups(eligible, func(page IssuePage) string {
		return page.normalizedContentDuplicateKey(e.DuplicateContentMinWordCount)
	})

	issues := make([]seo.DetectedIssue, 0)
	for _, page := range eligible {
		issues = append(issues, e.pageLocalIssues(page)...)

		if key := comparableText(page.Title); key != "" && len(titleGroups[key]) > 1 {
			issues = append(issues, e.issue(page, IssueCodeDuplicateTitle,
				duplicateDetails("title", len(titleGroups[key]), titleGroups[key])))
		}
		if key := comparableText(page.MetaDescription); key != "" && len(metaDescriptionGroups[key]) > 1 {
			issues = append(issues, e.issue(page, IssueCodeDuplicateMetaDescription,
				duplicateDetails("meta description", len(metaDescriptionGroups[key]), metaDescriptionGroups[key])))
		}
		if key := page.normalizedContentDuplicateKey(e.DuplicateContentMinWordCount); key != "" && len(contentGroups[key]) > 1 {
			issues = append(issues, e.issue(page, IssueCodeDuplicateContentNormalized,
				duplicateContentDetails(key, e.DuplicateContentMinWordCount, contentGroups[key])))
		}
	}

	return filterIssuesByOptions(issues, options)
}

func filterIssuesByOptions(issues []seo.DetectedIssue, options IssueAnalysisOptions) []seo.DetectedIssue {
	codeSet := stringSet(options.RuleCodes)
	urlSet := stringSet(options.PageURLs)
	if len(codeSet) == 0 && len(urlSet) == 0 {
		return issues
	}

	filtered := make([]seo.DetectedIssue, 0, len(issues))
	for _, issue := range issues {
		if len(codeSet) > 0 && !codeSet[issue.Code] {
			continue
		}
		if len(urlSet) > 0 && !urlSet[issue.URL] {
			continue
		}
		filtered = append(filtered, issue)
	}
	return filtered
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = true
		}
	}
	return set
}

func (e IssueRuleEngine) withDefaults() IssueRuleEngine {
	e.RuleVersion = strings.TrimSpace(e.RuleVersion)
	if e.RuleVersion == "" {
		e.RuleVersion = DefaultIssueRuleVersion
	}
	if e.ThinContentWordThreshold <= 0 {
		e.ThinContentWordThreshold = DefaultThinContentWordThreshold
	}
	if e.DuplicateContentMinWordCount <= 0 {
		e.DuplicateContentMinWordCount = DefaultDuplicateContentMinWordCount
	}
	return e
}

func (e IssueRuleEngine) pageLocalIssues(page IssuePage) []seo.DetectedIssue {
	issues := make([]seo.DetectedIssue, 0, 11)

	if strings.TrimSpace(page.Title) == "" {
		issues = append(issues, e.issue(page, IssueCodeMissingTitle, "title is empty"))
	} else if titleLength := normalizedTextLength(page.Title); titleLength < DefaultTitleTooShortMin {
		issues = append(issues, e.issue(page, IssueCodeTitleTooShort,
			fmt.Sprintf("title_length=%d min=%d", titleLength, DefaultTitleTooShortMin)))
	} else if titleLength > DefaultTitleTooLongMax {
		issues = append(issues, e.issue(page, IssueCodeTitleTooLong,
			fmt.Sprintf("title_length=%d max=%d", titleLength, DefaultTitleTooLongMax)))
	}
	if strings.TrimSpace(page.MetaDescription) == "" {
		issues = append(issues, e.issue(page, IssueCodeMissingMetaDescription, "meta description is empty"))
	} else if descriptionLength := normalizedTextLength(page.MetaDescription); descriptionLength < DefaultMetaDescriptionTooShortMin {
		issues = append(issues, e.issue(page, IssueCodeMetaDescriptionTooShort,
			fmt.Sprintf("meta_description_length=%d min=%d", descriptionLength, DefaultMetaDescriptionTooShortMin)))
	} else if descriptionLength > DefaultMetaDescriptionTooLongMax {
		issues = append(issues, e.issue(page, IssueCodeMetaDescriptionTooLong,
			fmt.Sprintf("meta_description_length=%d max=%d", descriptionLength, DefaultMetaDescriptionTooLongMax)))
	}
	// H1 rules intentionally use both stored heading facts:
	//
	//	h1 empty      -> missing_h1
	//	h1_count > 1 -> multiple_h1
	//
	// h1_count may be zero for older data or pages with no H1. Do not infer a
	// multiple-H1 issue unless extraction stored a positive count above one.
	if strings.TrimSpace(page.H1) == "" {
		issues = append(issues, e.issue(page, IssueCodeMissingH1, "h1 is empty"))
	} else if page.H1Count > 1 {
		issues = append(issues, e.issue(page, IssueCodeMultipleH1,
			fmt.Sprintf("h1_count=%d", page.H1Count)))
	}
	if missingAltImages := imagesMissingAlt(page.Images); len(missingAltImages) > 0 {
		issues = append(issues, e.issue(page, IssueCodeMissingImageAlt,
			missingImageAltDetails(missingAltImages)))
	}
	if robotsNoindex(page.RobotsMeta) {
		issues = append(issues, e.issue(page, IssueCodeNoindexRobotsMeta,
			fmt.Sprintf("robots_meta=%q", strings.TrimSpace(page.RobotsMeta))))
	}
	if strings.TrimSpace(page.CanonicalURL) == "" {
		issues = append(issues, e.issue(page, IssueCodeCanonicalMissing, "canonical URL is empty"))
	} else if !validHTTPCanonicalURL(page.CanonicalURL) {
		issues = append(issues, e.issue(page, IssueCodeCanonicalInvalid,
			fmt.Sprintf("canonical_url=%q", strings.TrimSpace(page.CanonicalURL))))
	} else {
		hostDiffers := canonicalHostDiffers(page.URL, page.CanonicalURL)
		if canonicalPointsToDifferentURL(page.URL, page.CanonicalURL) && !hostDiffers {
			issues = append(issues, e.issue(page, IssueCodeCanonicalDiffers,
				fmt.Sprintf("page_url=%q canonical_url=%q", strings.TrimSpace(page.URL), strings.TrimSpace(page.CanonicalURL))))
		}
		if hostDiffers {
			issues = append(issues, e.issue(page, IssueCodeCanonicalHostDiffers,
				fmt.Sprintf("page_url=%q canonical_url=%q", strings.TrimSpace(page.URL), strings.TrimSpace(page.CanonicalURL))))
		}
	}
	if page.hasTextSignal() && page.WordCount < e.ThinContentWordThreshold {
		issues = append(issues, e.issue(page, IssueCodeThinContent,
			fmt.Sprintf("word_count=%d threshold=%d", page.WordCount, e.ThinContentWordThreshold)))
	}

	return issues
}

func (e IssueRuleEngine) issue(page IssuePage, code, details string) seo.DetectedIssue {
	definition, ok := IssueRuleDefinition(code)
	if !ok {
		// This should never happen for built-in rules. Keep the fallback valid so
		// storage does not receive an empty title/category if a future rule is added
		// before its catalog entry.
		definition = seo.IssueRuleDefinition{
			Code:     code,
			Title:    code,
			Severity: seo.IssueWarning,
			Category: seo.IssueCategoryTechnical,
		}
	}
	issue := seo.DetectedIssue{
		RunID:       page.RunID,
		URL:         strings.TrimSpace(page.URL),
		Severity:    definition.Severity,
		Category:    definition.Category,
		Code:        definition.Code,
		Title:       definition.Title,
		Details:     details,
		RuleVersion: e.RuleVersion,
	}
	if page.ID > 0 {
		issue.PageID = &page.ID
	}
	return issue
}

// eligibleForHTMLRules is the safety gate that keeps page-content rules from
// firing on failures or assets. A PDF, 404, DNS failure, or robots denial should
// not produce findings like "missing title".
func (page IssuePage) eligibleForHTMLRules() bool {
	if page.RunID <= 0 || strings.TrimSpace(page.URL) == "" {
		return false
	}
	if page.StatusCode < 200 || page.StatusCode >= 300 {
		return false
	}
	return isHTMLIssueContentType(page.ContentType)
}

// hasTextSignal protects thin-content rules from overclaiming. If extraction
// produced no word count and no text hash, we cannot tell whether the page is
// genuinely thin or whether text extraction had nothing useful to work with.
func (page IssuePage) hasTextSignal() bool {
	return page.WordCount > 0 || strings.TrimSpace(page.TextHash) != ""
}

// normalizedContentDuplicateKey returns the grouping key for the
// duplicate_content_normalized rule, or "" when the page should be skipped.
//
// First principle: a duplicate-content rule should not overclaim. A page must
// have enough real extracted text and a valid stored fingerprint before it can
// be grouped with another page.
//
//	no text signal      -> skip
//	too few words       -> skip
//	malformed hash      -> skip
//	valid SHA-256 hash  -> group by that hash
func (page IssuePage) normalizedContentDuplicateKey(minWordCount int) string {
	if !page.hasTextSignal() || page.WordCount < minWordCount {
		return ""
	}
	return comparableContentHash(page.ContentSignals.NormalizedTokenHash)
}

func isHTMLIssueContentType(contentType string) bool {
	contentType = strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.Index(contentType, ";"); idx != -1 {
		contentType = strings.TrimSpace(contentType[:idx])
	}
	return contentType == "text/html" || contentType == "application/xhtml+xml"
}

// robotsNoindex parses the simple comma/space-separated directives Site Lens
// stores today. A richer parsed robots-meta payload can replace this helper when
// issue rules need directive-level details.
func robotsNoindex(raw string) bool {
	for _, directive := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}) {
		directive = strings.TrimSpace(directive)
		if directive == "noindex" || directive == "none" {
			return true
		}
	}
	return false
}

func validHTTPCanonicalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// canonicalPointsToDifferentURL compares the saved page URL and canonical URL
// after shared normalization.
//
// Why normalize both sides:
//   - host case should not matter
//   - www. prefix differences should not matter
//   - query parameter order should not matter
//   - fragments should not matter
//
// This rule is intentionally informational, not accusatory. A different
// canonical may be correct, but it is a meaningful stored fact worth surfacing.
func canonicalPointsToDifferentURL(pageURL, canonicalURL string) bool {
	normalizedPageURL, err := normalize.Normalize(strings.TrimSpace(pageURL))
	if err != nil {
		return false
	}
	normalizedCanonicalURL, err := normalize.Normalize(strings.TrimSpace(canonicalURL))
	if err != nil {
		return false
	}
	return normalizedPageURL != normalizedCanonicalURL
}

// canonicalHostDiffers compares only the normalized hosts.
//
// This narrower companion rule exists because a different canonical can be a
// small path/query choice or a bigger cross-host declaration. Splitting the
// host case out keeps the finding more explainable for reports and future UI.
//
// It also lets the generic canonical_points_to_different_url rule stay focused
// on same-host URL differences instead of emitting redundant evidence for the
// stronger cross-host case.
func canonicalHostDiffers(pageURL, canonicalURL string) bool {
	normalizedPageURL, err := normalize.Normalize(strings.TrimSpace(pageURL))
	if err != nil {
		return false
	}
	normalizedCanonicalURL, err := normalize.Normalize(strings.TrimSpace(canonicalURL))
	if err != nil {
		return false
	}
	pageParsed, err := url.Parse(normalizedPageURL)
	if err != nil || pageParsed == nil || pageParsed.Host == "" {
		return false
	}
	canonicalParsed, err := url.Parse(normalizedCanonicalURL)
	if err != nil || canonicalParsed == nil || canonicalParsed.Host == "" {
		return false
	}
	return !strings.EqualFold(pageParsed.Host, canonicalParsed.Host)
}

func comparableText(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(raw), " "))
}

// comparableContentHash normalizes the stored normalized_token_hash into the
// exact key duplicate-content grouping uses.
//
// The hash should have been produced by the extractor, but stored JSON can come
// from older local DBs or manual edits. Returning "" for malformed values makes
// the rule fail closed: bad fingerprints do not create false duplicate groups.
func comparableContentHash(raw string) string {
	hash := strings.ToLower(strings.TrimSpace(raw))
	if len(hash) != contentSignalHashHexLength {
		return ""
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return ""
		}
	}
	return hash
}

func normalizedTextLength(raw string) int {
	return utf8.RuneCountInString(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// duplicateGroups builds one map from comparable duplicate keys to pages. This
// is the intentional first duplicate heuristic: cheap O(n) grouping before we
// ever add heavier similarity algorithms.
func duplicateGroups(pages []IssuePage, keyFunc func(IssuePage) string) map[string][]IssuePage {
	groups := make(map[string][]IssuePage)
	for _, page := range pages {
		key := keyFunc(page)
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], page)
	}
	return groups
}

func duplicateDetails(field string, count int, pages []IssuePage) string {
	examples := duplicateExampleURLs(pages)
	if len(examples) == 0 {
		return fmt.Sprintf("%s appears on %d eligible HTML pages", field, count)
	}
	return fmt.Sprintf("%s appears on %d eligible HTML pages: %s", field, count, strings.Join(examples, ", "))
}

// duplicateContentDetails keeps the stored finding explainable. The report row
// names the fingerprint, the eligibility threshold, and a few example URLs so a
// reader can reproduce the group from saved_pages without crawling again.
func duplicateContentDetails(hash string, minWordCount int, pages []IssuePage) string {
	examples := duplicateExampleURLs(pages)
	if len(examples) == 0 {
		return fmt.Sprintf("normalized_token_hash=%s appears on %d eligible HTML pages with word_count>=%d", hash, len(pages), minWordCount)
	}
	return fmt.Sprintf("normalized_token_hash=%s appears on %d eligible HTML pages with word_count>=%d: %s", hash, len(pages), minWordCount, strings.Join(examples, ", "))
}

func duplicateExampleURLs(pages []IssuePage) []string {
	examples := make([]string, 0, maxDuplicateIssueExampleURLs)
	for _, page := range pages {
		if len(examples) >= maxDuplicateIssueExampleURLs {
			break
		}
		if u := strings.TrimSpace(page.URL); u != "" {
			examples = append(examples, u)
		}
	}
	return examples
}

// imagesMissingAlt returns only images we can prove omitted the alt attribute.
//
// Why this is intentionally strict:
//
//	HasAlt=true,  Alt=""  -> explicit decorative/empty alt, do not flag here
//	HasAlt=false           -> alt attribute missing, flag
//	HasAlt=nil             -> legacy/unknown stored payload, skip
//
// That "skip unknown" behavior is deliberate. Deterministic rules should fail
// closed when older stored facts cannot support a strong claim.
func imagesMissingAlt(images []seo.ImageReference) []seo.ImageReference {
	missing := make([]seo.ImageReference, 0)
	for _, image := range images {
		if strings.TrimSpace(image.URL) == "" {
			continue
		}
		if image.HasAlt == nil {
			continue
		}
		if !*image.HasAlt {
			missing = append(missing, image)
		}
	}
	return missing
}

func missingImageAltDetails(images []seo.ImageReference) string {
	examples := make([]string, 0, maxDuplicateIssueExampleURLs)
	for _, image := range images {
		if len(examples) >= maxDuplicateIssueExampleURLs {
			break
		}
		examples = append(examples, image.URL)
	}
	if len(examples) == 0 {
		return fmt.Sprintf("images_missing_alt_attribute=%d", len(images))
	}
	return fmt.Sprintf("images_missing_alt_attribute=%d examples=%s", len(images), strings.Join(examples, ", "))
}
