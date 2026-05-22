package extract

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"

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
	DefaultIssueRuleVersion = "extraction-issues-v1"

	// DefaultThinContentWordThreshold is intentionally conservative. It flags
	// pages that have enough extracted text signal to evaluate, but very little
	// body copy for search/report purposes.
	DefaultThinContentWordThreshold = 300

	maxDuplicateIssueExampleURLs = 3
)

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
	CanonicalURL    string
	RobotsMeta      string
	WordCount       int
	TextHash        string
}

// IssueRuleEngine evaluates versioned deterministic SEO/content rules over a
// run's saved HTML pages.
type IssueRuleEngine struct {
	RuleVersion              string
	ThinContentWordThreshold int
}

// NewIssueRuleEngine returns the default deterministic issue engine.
func NewIssueRuleEngine() IssueRuleEngine {
	return IssueRuleEngine{
		RuleVersion:              DefaultIssueRuleVersion,
		ThinContentWordThreshold: DefaultThinContentWordThreshold,
	}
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
	e = e.withDefaults()

	eligible := make([]IssuePage, 0, len(pages))
	for _, page := range pages {
		if page.eligibleForHTMLRules() {
			eligible = append(eligible, page)
		}
	}

	titleGroups := duplicateGroups(eligible, func(page IssuePage) string { return comparableText(page.Title) })
	metaDescriptionGroups := duplicateGroups(eligible, func(page IssuePage) string { return comparableText(page.MetaDescription) })

	issues := make([]seo.DetectedIssue, 0)
	for _, page := range eligible {
		issues = append(issues, e.pageLocalIssues(page)...)

		if key := comparableText(page.Title); key != "" && len(titleGroups[key]) > 1 {
			issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategoryContent,
				"duplicate_title", "Duplicate title",
				duplicateDetails("title", len(titleGroups[key]), titleGroups[key])))
		}
		if key := comparableText(page.MetaDescription); key != "" && len(metaDescriptionGroups[key]) > 1 {
			issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategoryContent,
				"duplicate_meta_description", "Duplicate meta description",
				duplicateDetails("meta description", len(metaDescriptionGroups[key]), metaDescriptionGroups[key])))
		}
	}

	return issues
}

func (e IssueRuleEngine) withDefaults() IssueRuleEngine {
	if e.RuleVersion == "" {
		e.RuleVersion = DefaultIssueRuleVersion
	}
	if e.ThinContentWordThreshold <= 0 {
		e.ThinContentWordThreshold = DefaultThinContentWordThreshold
	}
	return e
}

func (e IssueRuleEngine) pageLocalIssues(page IssuePage) []seo.DetectedIssue {
	issues := make([]seo.DetectedIssue, 0, 6)

	if strings.TrimSpace(page.Title) == "" {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"missing_title", "Missing title tag", "title is empty"))
	}
	if strings.TrimSpace(page.MetaDescription) == "" {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"missing_meta_description", "Missing meta description", "meta description is empty"))
	}
	if strings.TrimSpace(page.H1) == "" {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"missing_h1", "Missing H1", "h1 is empty"))
	}
	if robotsNoindex(page.RobotsMeta) {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"noindex_robots_meta", "Page is marked noindex",
			fmt.Sprintf("robots_meta=%q", strings.TrimSpace(page.RobotsMeta))))
	}
	if strings.TrimSpace(page.CanonicalURL) == "" {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"canonical_missing", "Missing canonical URL", "canonical URL is empty"))
	} else if !validHTTPCanonicalURL(page.CanonicalURL) {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategorySEO,
			"canonical_invalid", "Invalid canonical URL",
			fmt.Sprintf("canonical_url=%q", strings.TrimSpace(page.CanonicalURL))))
	}
	if page.hasTextSignal() && page.WordCount < e.ThinContentWordThreshold {
		issues = append(issues, e.issue(page, seo.IssueWarning, seo.IssueCategoryContent,
			"thin_content", "Thin content",
			fmt.Sprintf("word_count=%d threshold=%d", page.WordCount, e.ThinContentWordThreshold)))
	}

	return issues
}

func (e IssueRuleEngine) issue(page IssuePage, severity seo.IssueSeverity, category seo.IssueCategory,
	code, title, details string) seo.DetectedIssue {
	issue := seo.DetectedIssue{
		RunID:       page.RunID,
		URL:         strings.TrimSpace(page.URL),
		Severity:    severity,
		Category:    category,
		Code:        code,
		Title:       title,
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

func comparableText(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(raw), " "))
}

// duplicateGroups builds one map from comparable text to pages. This is the
// intentional first duplicate heuristic: cheap O(n) grouping before we ever add
// heavier similarity algorithms.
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
	examples := make([]string, 0, maxDuplicateIssueExampleURLs)
	for _, page := range pages {
		if len(examples) >= maxDuplicateIssueExampleURLs {
			break
		}
		if u := strings.TrimSpace(page.URL); u != "" {
			examples = append(examples, u)
		}
	}
	if len(examples) == 0 {
		return fmt.Sprintf("%s appears on %d eligible HTML pages", field, count)
	}
	return fmt.Sprintf("%s appears on %d eligible HTML pages: %s", field, count, strings.Join(examples, ", "))
}
