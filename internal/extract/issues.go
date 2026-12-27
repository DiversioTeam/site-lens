package extract

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"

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
	DefaultIssueRuleVersion = "extraction-issues-v27"

	// DefaultThinContentWordThreshold is intentionally conservative. It flags
	// pages that have enough extracted text signal to evaluate, but very little
	// body copy for search/report purposes.
	DefaultThinContentWordThreshold = 300

	// DefaultDuplicateContentMinWordCount avoids calling tiny boilerplate-only
	// pages duplicate content just because their normalized token stream matches.
	DefaultDuplicateContentMinWordCount = 50

	// Metadata length thresholds use normalized display width. Missing
	// fields are handled by their own rules and are not double-counted here.
	DefaultTitleTooShortMin           = 12
	DefaultTitleTooLongMax            = 70
	DefaultMetaDescriptionTooShortMin = 20
	DefaultMetaDescriptionTooLongMax  = 180

	maxDuplicateIssueExampleURLs = 3
	contentSignalHashHexLength   = sha256.Size * 2

	IssueCodeMissingTitle               = "missing_title"
	IssueCodeTitleTooShort              = "title_too_short"
	IssueCodeTitleTooLong               = "title_too_long"
	IssueCodeTemplateVariableLeak       = "template_variable_leak"
	IssueCodeStaleYearInTitle           = "stale_year_in_title"
	IssueCodeMissingMetaDescription     = "missing_meta_description"
	IssueCodeMetaDescriptionTooShort    = "meta_description_too_short"
	IssueCodeMetaDescriptionTooLong     = "meta_description_too_long"
	IssueCodeMissingH1                  = "missing_h1"
	IssueCodeMultipleH1                 = "multiple_h1"
	IssueCodeHTMLLangMissing            = "html_lang_missing"
	IssueCodeViewportMissing            = "viewport_missing"
	IssueCodeCharsetMissing             = "charset_missing"
	IssueCodeOGTitleMissing             = "og_title_missing"
	IssueCodeOGDescriptionMissing       = "og_description_missing"
	IssueCodeOGImageMissing             = "og_image_missing"
	IssueCodeTwitterCardMissing         = "twitter_card_missing"
	IssueCodeBrokenInternalLink         = "broken_internal_link"
	IssueCodeInternalLinkToRedirect     = "internal_link_to_redirect"
	IssueCodeEmptyAnchorText            = "empty_anchor_text"
	IssueCodeInternalLinkToNoncanonical = "internal_link_to_noncanonical_url"
	IssueCodeMissingImageAlt            = "missing_image_alt"
	IssueCodeNoindexRobotsMeta          = "noindex_robots_meta"
	IssueCodeXRobotsNoindex             = "x_robots_noindex"
	IssueCodeNoSnippet                  = "nosnippet"
	IssueCodeCanonicalCycle             = "canonical_cycle"
	IssueCodeCanonicalTargetBroken      = "canonical_target_broken"
	IssueCodeInvalidHreflang            = "invalid_hreflang"
	IssueCodeCanonicalMissing           = "canonical_missing"
	IssueCodeCanonicalInvalid           = "canonical_invalid"
	IssueCodeCanonicalConflict          = "canonical_conflict"
	IssueCodeCanonicalDiffers           = "canonical_points_to_different_url"
	IssueCodeCanonicalHostDiffers       = "canonical_host_differs"
	IssueCodeThinContent                = "thin_content"
	IssueCodeScriptOnly                 = "script_only_content"
	IssueCodeMultipleTitles             = "multiple_titles"
	IssueCodeDuplicateTitle             = "duplicate_title"
	IssueCodeDuplicateMetaDescription   = "duplicate_meta_description"
	IssueCodeDuplicateContentNormalized = "duplicate_content_normalized"
	IssueCodeStructuredDataMissing      = "structured_data_missing"
	IssueCodeJSONLDInvalid              = "jsonld_invalid"
	IssueCodeRawMarkupPollution         = "raw_markup_pollution"
	IssueCodeAnswerReadinessWeak        = "answer_readiness_weak"
	IssueCodeMainLandmarkMissing        = "main_landmark_missing"
	IssueCodeMultipleMainLandmarks      = "multiple_main_landmarks"
	IssueCodeHeadingLevelSkip           = "heading_level_skip"
	IssueCodeUnnamedButton              = "unnamed_button"
	IssueCodeUnlabelledFormField        = "unlabelled_form_field"
	IssueCodeUnlabelledLink             = "unlabelled_link_element"
	IssueCodeSearchCrawlerBlocked       = "search_crawler_blocked"
	IssueCodeAISearchCrawlerBlocked     = "ai_search_crawler_blocked"
	IssueCodeAITrainingCrawlerBlocked   = "ai_training_crawler_blocked"
	IssueCodeLLMSTxtMissing             = "llms_txt_missing"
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
		Code:  IssueCodeTitleTooShort,
		Title: "The title is short", Severity: seo.IssueInfo, Category: seo.IssueCategorySEO,
		Summary:        "The title is short.",
		WhyItMatters:   "The title may leave out useful details.",
		HowToFix:       []string{"Check that readers can tell what the page offers. Put the main point first."},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:  IssueCodeTitleTooLong,
		Title: "The title is long", Severity: seo.IssueInfo, Category: seo.IssueCategorySEO,
		Summary:        "The title is long.",
		WhyItMatters:   "The title may be cut in search results.",
		HowToFix:       []string{"Check that readers can tell what the page offers. Put the main point first."},
		EvidenceFields: []string{"saved_pages.title"},
	},
	{
		Code:  IssueCodeTemplateVariableLeak,
		Title: "Unfinished template text", Severity: seo.IssueError, Category: seo.IssueCategorySEO,
		Summary: "The page still shows a template instruction or default text.", WhyItMatters: "Readers may think the page is unfinished.", HowToFix: []string{"Replace the sample text or fill in the missing part of the template."},
		EvidenceFields: []string{"saved_pages.title", "saved_pages.meta_description", "saved_pages.h1", "saved_pages.h2", "saved_pages.h3", "saved_pages.accessibility_json", "saved_pages.og_tags_json", "saved_pages.twitter_tags_json"},
	},
	{
		Code:         IssueCodeStaleYearInTitle,
		Title:        "Stale guide year in title tag",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "The title tag ends with an outdated guide or freshness year suffix relative to the crawl year (for example, '(2024 Guide)' or 'in 2024').",
		WhyItMatters: "Outdated year labels in search headlines look stale next to competing results and depress organic click-through rates.",
		HowToFix: []string{
			"Remove the year suffix from evergreen titles so they do not decay each calendar year.",
			"Keep a year in the title only when the page covers a specific dated event, law, or annually updated report.",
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
		Code:  IssueCodeMetaDescriptionTooShort,
		Title: "The description is short", Severity: seo.IssueInfo, Category: seo.IssueCategorySEO,
		Summary:        "The description is short.",
		WhyItMatters:   "The description may leave out useful details.",
		HowToFix:       []string{"Check that readers can tell what the page offers. Put the main point first."},
		EvidenceFields: []string{"saved_pages.meta_description"},
	},
	{
		Code:  IssueCodeMetaDescriptionTooLong,
		Title: "The description is long", Severity: seo.IssueInfo, Category: seo.IssueCategorySEO,
		Summary:        "The description is long.",
		WhyItMatters:   "The description may be cut in search results.",
		HowToFix:       []string{"Check that readers can tell what the page offers. Put the main point first."},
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
		Code:         IssueCodeHTMLLangMissing,
		Title:        "HTML lang attribute is missing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "The page does not have a stored HTML language value.",
		WhyItMatters: "The HTML lang attribute helps browsers, assistive technology, and search systems interpret the page language correctly.",
		HowToFix: []string{
			"Add a lang attribute to the root <html> element.",
			"Use the page's primary language code, such as en or en-CA.",
		},
		EvidenceFields: []string{"saved_pages.lang"},
	},
	{
		Code:         IssueCodeViewportMissing,
		Title:        "Viewport meta tag is missing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryMobile,
		Summary:      "The page does not have a stored viewport meta tag.",
		WhyItMatters: "Missing viewport configuration can hurt mobile rendering and usability on smaller screens.",
		HowToFix: []string{
			"Add a viewport meta tag in the document head.",
			"Use a responsive value such as width=device-width, initial-scale=1.",
		},
		EvidenceFields: []string{"saved_pages.viewport"},
	},
	{
		Code:         IssueCodeCharsetMissing,
		Title:        "Character encoding is missing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryTechnical,
		Summary:      "The page does not have a stored character encoding value.",
		WhyItMatters: "Missing charset information can create decoding ambiguity for browsers, crawlers, and downstream text processing.",
		HowToFix: []string{
			"Declare a character encoding in the document head.",
			"Prefer UTF-8 unless the page has a specific encoding requirement.",
		},
		EvidenceFields: []string{"saved_pages.charset"},
	},
	{
		Code:         IssueCodeOGTitleMissing,
		Title:        "Open Graph title is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySocial,
		Summary:      "The page does not have a stored Open Graph title value.",
		WhyItMatters: "Open Graph titles improve how links are presented on social and messaging platforms.",
		HowToFix: []string{
			"Add an og:title meta tag in the document head.",
			"Make the value concise and aligned with the page topic.",
		},
		EvidenceFields: []string{"saved_pages.og_tags_json"},
	},
	{
		Code:         IssueCodeOGDescriptionMissing,
		Title:        "Open Graph description is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySocial,
		Summary:      "The page does not have a stored Open Graph description value.",
		WhyItMatters: "Open Graph descriptions improve link previews on social and messaging platforms.",
		HowToFix: []string{
			"Add an og:description meta tag in the document head.",
			"Summarize the page in one clear social-preview sentence.",
		},
		EvidenceFields: []string{"saved_pages.og_tags_json"},
	},
	{
		Code:         IssueCodeOGImageMissing,
		Title:        "Open Graph image is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySocial,
		Summary:      "The page does not have a stored Open Graph image value.",
		WhyItMatters: "Open Graph images strongly influence social-card visibility and clickability.",
		HowToFix: []string{
			"Add an og:image meta tag in the document head.",
			"Use an absolute image URL that matches the page's preferred social preview.",
		},
		EvidenceFields: []string{"saved_pages.og_tags_json"},
	},
	{
		Code:         IssueCodeTwitterCardMissing,
		Title:        "Twitter card is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySocial,
		Summary:      "The page does not have a stored Twitter card value.",
		WhyItMatters: "Twitter card metadata improves link rendering on platforms that read Twitter-style social tags.",
		HowToFix: []string{
			"Add a twitter:card meta tag in the document head.",
			"Use a value that matches the page's intended social-card presentation, such as summary or summary_large_image.",
		},
		EvidenceFields: []string{"saved_pages.twitter_tags_json"},
	},
	{
		Code:         IssueCodeBrokenInternalLink,
		Title:        "Broken internal link",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "One or more stored internal links point to a target URL with a known broken fetch outcome in this run.",
		WhyItMatters: "Broken internal links waste crawl paths, weaken user navigation, and can block search engines from reaching intended content.",
		HowToFix: []string{
			"Update the link target to a working internal URL or restore the missing page.",
			"If the target was removed intentionally, remove or replace the stale internal link.",
		},
		EvidenceFields: []string{"links.target_url", "url_attempts.status_code", "url_attempts.error_type"},
	},
	{
		Code:         IssueCodeInternalLinkToRedirect,
		Title:        "Internal link points to a redirecting URL",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "One or more stored internal links point to a URL that returned a redirect in this run.",
		WhyItMatters: "Linking directly to the preferred destination avoids unnecessary hops for users, crawlers, and future link-graph analysis.",
		HowToFix: []string{
			"Update internal links to point directly to the final preferred destination URL.",
			"If the redirect is temporary or accidental, review the redirect rule and target URL choice.",
		},
		EvidenceFields: []string{"links.target_url", "url_attempts.status_code", "url_attempts.redirect_chain_json"},
	},
	{
		Code:         IssueCodeEmptyAnchorText,
		Title:        "Internal link has empty anchor text",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "This older capture has no name checks. Crawl again to check links with no text.",
		WhyItMatters: "Empty anchor text weakens navigation clarity for users, assistive technology, and search engines trying to interpret link context.",
		HowToFix: []string{
			"Add visible descriptive anchor text to the internal link.",
			"If the link is image-only or icon-only, make sure accessibility text is exposed through the markup and store richer evidence before enforcing it here.",
		},
		EvidenceFields: []string{"links.target_url", "links.anchor_text", "links.placement"},
	},
	{
		Code:         IssueCodeInternalLinkToNoncanonical,
		Title:        "Internal link points to a non-canonical URL",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "One or more stored internal links point to a page URL whose own stored canonical points somewhere else.",
		WhyItMatters: "Internal links should usually reinforce the preferred canonical URL instead of repeatedly sending crawlers to a non-preferred variant first.",
		HowToFix: []string{
			"Update internal links to use the target page's preferred canonical URL when that canonical is intentional and valid.",
			"If the current target URL should be canonical, fix the page's canonical declaration instead.",
		},
		EvidenceFields: []string{"links.target_url", "saved_pages.normalized_url", "saved_pages.canonical_url"},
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
		EvidenceFields: []string{"saved_pages.robots_meta", "saved_pages.meta_tags_json", "attempt_history.hops_json"},
	},
	{
		Code:         IssueCodeXRobotsNoindex,
		Title:        "HTTP response prevents indexing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The final successful response contains a generic X-Robots-Tag noindex or none directive.",
		WhyItMatters: "An indexing restriction delivered by the server can be overlooked when checking HTML alone.",
		HowToFix: []string{
			"Confirm the intended indexing policy for this URL.",
			"If indexing is intended, remove the restriction at its source and recheck the final response headers.",
		},
		EvidenceFields: []string{"attempt_history.hops_json"},
	},
	{
		Code:         IssueCodeNoSnippet,
		Title:        "Search snippets are restricted",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "A generic robots meta tag or final X-Robots-Tag includes nosnippet or max-snippet:0.",
		WhyItMatters: "A page can restrict text previews separately from indexing. This choice can affect its eligibility for search previews.",
		HowToFix: []string{
			"Review the preview policy with the publisher and keep intentional restrictions in place.",
			"If previews are intended, check every robots meta tag and X-Robots-Tag on the final response.",
		},
		EvidenceFields: []string{"saved_pages.robots_meta", "saved_pages.meta_tags_json", "attempt_history.hops_json"},
	},
	{
		Code:           IssueCodeCanonicalCycle,
		Title:          "Canonical loop",
		Summary:        "The preferred addresses point back to one another.",
		WhyItMatters:   "A loop leaves no single preferred page.",
		Severity:       seo.IssueWarning,
		Category:       seo.IssueCategorySEO,
		HowToFix:       []string{"Choose one working page. Point every page in the loop to it."},
		EvidenceFields: []string{"saved_pages.indexing_json", "attempt_history.hops_json"},
	},
	{
		Code: "canonical_target_chain", Title: "The preferred address names another page", Summary: "The preferred address names another page.", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		WhyItMatters: "Search engines may choose the wrong page.", HowToFix: []string{"Correct the canonical tag. Choose the final address of the page."}, EvidenceFields: []string{"saved_pages.indexing_json", "attempt_history.hops_json"},
	},
	{
		Code: "canonical_target_redirect", Title: "The preferred address redirects elsewhere", Summary: "The preferred address redirects elsewhere.", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		WhyItMatters: "Search engines may choose the wrong page.", HowToFix: []string{"Correct the canonical tag. Choose the final address of the page."}, EvidenceFields: []string{"saved_pages.indexing_json", "attempt_history.hops_json"},
	},
	{
		Code: "canonical_target_return", Title: "The preferred address redirects back to this page", Summary: "The preferred address redirects back to this page.", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		WhyItMatters: "Search engines may choose the wrong page.", HowToFix: []string{"Correct the canonical tag. Choose the final address of the page."}, EvidenceFields: []string{"saved_pages.indexing_json", "attempt_history.hops_json"},
	},
	{
		Code:           IssueCodeCanonicalTargetBroken,
		Title:          "Broken canonical destination",
		Summary:        "The preferred address returned an error or failed to redirect.",
		WhyItMatters:   "The preferred page may be unreachable.",
		Severity:       seo.IssueWarning,
		Category:       seo.IssueCategorySEO,
		HowToFix:       []string{"Correct the canonical tag. Choose a working page."},
		EvidenceFields: []string{"saved_pages.indexing_json", "url_attempts.status_code", "url_attempts.error_type"},
	},
	{
		Code:           IssueCodeInvalidHreflang,
		Title:          "Invalid language tag",
		Summary:        "An alternate link has an invalid hreflang value.",
		WhyItMatters:   "Readers may reach the wrong language version.",
		Severity:       seo.IssueWarning,
		Category:       seo.IssueCategorySEO,
		HowToFix:       []string{"Use a valid language tag such as fr-CA or x-default."},
		EvidenceFields: []string{"saved_pages.hreflang_json", "attempt_history.hops_json"},
	},
	{
		Code:         IssueCodeCanonicalMissing,
		Title:        "Missing canonical URL",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategorySEO,
		Summary:      "The page does not have a stored canonical URL.",
		WhyItMatters: "This matters only when the same page opens at more than one address.",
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
		Summary:      "A canonical declaration has an invalid target, syntax or location.",
		WhyItMatters: "Invalid canonicals cannot reliably identify the preferred URL for search or duplicate analysis.",
		HowToFix: []string{
			"Replace the canonical value with an absolute https:// or http:// URL.",
			"Check all HTML head links and final HTTP Link fields, including earlier invalid declarations.",
		},
		EvidenceFields: []string{"saved_pages.canonical_url", "saved_pages.indexing_json", "attempt_history.hops_json"},
	},
	{
		Code:         IssueCodeCanonicalConflict,
		Title:        "Conflicting canonical destinations",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategorySEO,
		Summary:      "The document declares multiple distinct preferred URLs.",
		WhyItMatters: "Conflicting declarations obscure the publisher's preferred destination.",
		HowToFix: []string{
			"Compare HTML head links and the final HTTP Link fields.",
			"Keep one consistent preferred destination across the page and response headers.",
		},
		EvidenceFields: []string{"saved_pages.indexing_json", "attempt_history.hops_json"},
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
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategoryContent,
		Summary:      "The source HTML has fewer words than the review threshold. Check what appears before scripts run.",
		WhyItMatters: "The page has little text.",
		HowToFix: []string{
			"Check that it answers what visitors come for.",
		},
		EvidenceFields: []string{"saved_pages.word_count", "saved_pages.text_hash"},
	},
	{
		Code: "meta_refresh_redirect", Title: "The page forwards with an old method", Severity: seo.IssueWarning, Category: seo.IssueCategoryTechnical,
		Summary: "The page forwards with an old method.", WhyItMatters: "Visitors wait and search engines may keep the wrong address.", HowToFix: []string{"Redirect on the server with status 301 or 308."}, EvidenceFields: []string{"saved_pages.content_signals_json"},
	}, {
		Code: "meta_refresh_loop", Title: "The page forwards in a circle", Severity: seo.IssueError, Category: seo.IssueCategoryTechnical,
		Summary: "The pages forward to each other and never open.", WhyItMatters: "Visitors never reach a page.", HowToFix: []string{"Point the address at a page that opens."}, EvidenceFields: []string{"saved_pages.content_signals_json"},
	}, {
		Code: "page_alias", Title: "The same page has several addresses", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		Summary: "The same page opens at more than one address.", WhyItMatters: "Search engines may choose the wrong address.", HowToFix: []string{"Redirect the extra address or set a preferred address."}, EvidenceFields: []string{"saved_pages.text_hash", "saved_pages.canonical_url"},
	}, {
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
	{
		Code:         IssueCodeStructuredDataMissing,
		Title:        "Structured data is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "No typed JSON-LD or Schema.org type was found in the saved evidence.",
		WhyItMatters: "Typed entities can clarify the subject of a page. The appropriate markup depends on its purpose.",
		HowToFix: []string{
			"Add valid JSON-LD (<script type=\"application/ld+json\">) matching the page template (e.g., Organization, Article, Product, FAQPage, BreadcrumbList).",
			"Keep structured data synchronized with visible page facts.",
		},
		EvidenceFields: []string{"saved_pages.json_ld_json", "saved_pages.schema_org_json", "saved_pages.indexing_json"},
	},
	{
		Code:         IssueCodeJSONLDInvalid,
		Title:        "Invalid JSON-LD structured data",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "One or more <script type=\"application/ld+json\"> blocks contain invalid JSON or a single value instead of an object or array.",
		WhyItMatters: "Malformed JSON-LD is ignored by search and AI crawlers, silently breaking entity and rich-result extraction.",
		HowToFix: []string{
			"Use a JSON object or an array of objects. Check quotes and commas.",
			"Re-crawl the page and verify all JSON-LD blocks parse cleanly.",
		},
		EvidenceFields: []string{"saved_pages.json_ld_json"},
	},
	{
		Code:         IssueCodeRawMarkupPollution,
		Title:        "Unrendered shortcode or encoded markup in visible text",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "Extracted visible page text contains raw CMS/page-builder shortcodes or base64-encoded HTML payloads.",
		WhyItMatters: "Unrendered builder tokens (such as [vc_row] or encoded HTML blobs) pollute topical signals, waste token budgets, and degrade search and AI answer-engine relevance.",
		HowToFix: []string{
			"Audit page-builder widgets, popups, and templates that emit literal shortcodes or encoded HTML into the DOM.",
			"Remove inactive builder shortcodes or render clean semantic HTML instead.",
		},
		EvidenceFields: []string{"saved_pages.main_text", "saved_pages.content_signals_json"},
	},
	{
		Code:         IssueCodeAnswerReadinessWeak,
		Title:        "Weak answer-engine structure",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "An indexable content page with substantial text has neither H2/H3 subheadings nor valid structured data.",
		WhyItMatters: "A missing outline can make a long page harder to navigate. This is a review hint and cannot predict citations.",
		HowToFix: []string{
			"Break long body copy into clear H2/H3 sections that directly answer reader questions.",
			"Add valid JSON-LD structured data describing the page entity and content type.",
		},
		EvidenceFields: []string{"saved_pages.word_count", "saved_pages.h2", "saved_pages.h3", "saved_pages.json_ld_json", "saved_pages.robots_meta"},
	},
	{
		Code:         IssueCodeMainLandmarkMissing,
		Title:        "Main landmark is missing",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "The HTML document does not expose a <main> element or role=\"main\" landmark.",
		WhyItMatters: "Screen-reader users rely on landmarks to skip repeated navigation and jump directly to primary page content; crawlers also use main landmarks to isolate primary copy.",
		HowToFix: []string{
			"Wrap the page's primary content area in a single <main> element.",
			"Keep sitewide header, navigation, and footer chrome outside <main>.",
		},
		EvidenceFields: []string{"saved_pages.accessibility_json"},
	},
	{
		Code:         IssueCodeMultipleMainLandmarks,
		Title:        "Multiple main landmarks",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "The HTML document exposes more than one <main> or role=\"main\" landmark.",
		WhyItMatters: "Multiple visible main landmarks create ambiguity for assistive technologies trying to locate the primary content region.",
		HowToFix: []string{
			"Keep only one visible <main> landmark per page.",
			"Use <section>, <article>, or <aside> for secondary content regions.",
		},
		EvidenceFields: []string{"saved_pages.accessibility_json"},
	},
	{
		Code:         IssueCodeHeadingLevelSkip,
		Title:        "Heading hierarchy skips a level",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "The document heading outline jumps across heading levels (for example, H1 directly to H3).",
		WhyItMatters: "Skipped heading levels confuse screen-reader outline navigation and weaken semantic section structure for crawlers and AI parsers.",
		HowToFix: []string{
			"Order headings sequentially (H1 -> H2 -> H3) without skipping intermediate levels.",
			"Use CSS classes for visual sizing instead of choosing heading tags by font size.",
		},
		EvidenceFields: []string{"saved_pages.accessibility_json"},
	},
	{
		Code: IssueCodeMultipleTitles, Title: "The page has more than one title", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		Summary: "The head holds several different titles.", WhyItMatters: "Browsers show the first title and ignore the others.", HowToFix: []string{"Keep the best title and remove the others."}, EvidenceFields: []string{"saved_pages.title", "saved_pages.content_signals_json"},
	}, {
		Code: IssueCodeScriptOnly, Title: "The page shows no content without scripts", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		Summary: "The page as delivered holds scripts but no content. Site Lens reads pages without running scripts.", WhyItMatters: "Some search engines and assistants do not run scripts, so they may see an empty page.",
		HowToFix: []string{"Render the main text on the server or at build time.", "Check the delivered page with scripts turned off."}, EvidenceFields: []string{"saved_pages.content_signals_json"},
	}, {
		Code: IssueCodeUnnamedButton, Title: "Button has no accessible name", Severity: seo.IssueWarning, Category: seo.IssueCategoryAccessibility,
		Summary: "A button has no name in the saved HTML.", WhyItMatters: "A screen reader may announce a button without saying what it does.",
		HowToFix: []string{"Write the action inside the button. Give an icon button an aria-label. For an input element, fill in its value.", "Check the name with a screen reader."}, EvidenceFields: []string{"saved_pages.accessibility_json"},
	}, {
		Code: "placeholder_only_field", Title: "A field has only a hint", Severity: seo.IssueInfo, Category: seo.IssueCategoryAccessibility,
		Summary: "A placeholder is the only name for a field.", WhyItMatters: "The hint disappears when somebody types.", HowToFix: []string{"Add a visible label that stays beside the field."}, EvidenceFields: []string{"saved_pages.accessibility_json"},
	}, {
		Code: IssueCodeUnlabelledFormField, Title: "Form field has no label", Severity: seo.IssueWarning, Category: seo.IssueCategoryAccessibility,
		Summary: "A form field has no label or other accessible name in the saved HTML.", WhyItMatters: "People may have to guess what to enter.",
		HowToFix: []string{"Add a visible label. Match its for attribute to the field ID.", "Check the name with a screen reader."}, EvidenceFields: []string{"saved_pages.accessibility_json"},
	}, {
		Code:         IssueCodeUnlabelledLink,
		Title:        "Link element has no accessible name",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAccessibility,
		Summary:      "One or more <a href> elements have no visible text, image alt text, aria-label, aria-labelledby pointing to text, title, or nested SVG title.",
		WhyItMatters: "Unlabelled icon or placeholder links announce only 'link' or a raw URL to screen-reader users and provide no semantic context.",
		HowToFix: []string{
			"Add visible link text or an aria-label describing the link destination.",
			"If an anchor wraps an image or SVG icon, provide meaningful alt text or an aria-label on the anchor.",
		},
		EvidenceFields: []string{"saved_pages.accessibility_json"},
	},
	{
		Code: IssueCodeSearchCrawlerBlocked, Title: "Search crawler blocked by robots.txt", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO,
		Summary:        "The site blocks a search crawler on pages we read.",
		WhyItMatters:   "People may miss these pages in search results.",
		HowToFix:       []string{"Check the rules in robots.txt. Allow the pages you want people to find."},
		EvidenceFields: []string{"site_ai_checks.crawlers_json"},
	}, {
		Code:         IssueCodeAISearchCrawlerBlocked,
		Title:        "AI search crawler blocked by robots.txt",
		Severity:     seo.IssueWarning,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "The observed robots policy disallows one or more automated AI search crawlers on the tested path.",
		WhyItMatters: "Unexpected restrictions can limit search discovery. A simulated policy match alone cannot establish whether an agent fetched or cited the page.",
		HowToFix: []string{
			"Review /robots.txt directives for AI search user agents.",
			"Compare the matched path with the intended policy for each agent. Keep deliberate exclusions in place.",
		},
		EvidenceFields: []string{"site_ai_checks.robots_url", "site_ai_checks.crawlers_json"},
	},
	{
		Code:         IssueCodeAITrainingCrawlerBlocked,
		Title:        "AI training crawler blocked by robots.txt",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "The site's robots.txt disallows one or more AI model-training crawlers.",
		WhyItMatters: "Publishers can choose to limit training or other content uses independently of their search goals. This observation does not reduce health.",
		HowToFix: []string{
			"Confirm with marketing and legal stakeholders whether blocking AI training crawlers is intentional.",
			"Review search, grounding, user requests and training independently for each provider.",
		},
		EvidenceFields: []string{"site_ai_checks.robots_url", "site_ai_checks.crawlers_json"},
	},
	{
		Code:         IssueCodeLLMSTxtMissing,
		Title:        "/llms.txt file is missing",
		Severity:     seo.IssueInfo,
		Category:     seo.IssueCategoryAIGEO,
		Summary:      "The site does not serve a non-empty /llms.txt guide at the origin root.",
		WhyItMatters: "Sites that advertise this optional guide should keep it available to clients that use it.",
		HowToFix: []string{
			"If the site supports this format, publish a Markdown guide linking to priority canonical pages.",
			"Keep /llms.txt aligned with canonical URLs and updated when key pages move.",
		},
		EvidenceFields: []string{"site_ai_checks.llms_txt_url", "site_ai_checks.llms_txt_status"},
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
	Markup            *seo.EntityMarkup
	CanonicalStatus   *int
	CanonicalError    string
	CanonicalMoved    bool
	CanonicalRedirect int
	CanonicalFinal    string
	Alternates        []seo.HreflangReference
	Locale            *seo.LocaleEvidence
	ReviewThreshold   *seo.LocaleThreshold
	ID                int64
	RunID             int64
	URL               string
	StatusCode        int
	ContentType       string
	Title             string
	MetaDescription   string
	H1                string
	H1Count           int
	H2                []string
	H3                []string
	CanonicalURL      string
	Canonicals        []seo.CanonicalDeclaration
	ExpiredSource     string
	RobotsMeta        string
	MetaTags          []seo.MetaTag
	RobotsHeader      RobotsDirectives
	WordCount         int
	TextHash          string
	MainText          string
	Lang              string
	Charset           string
	Viewport          string
	// OGTags and TwitterTags are already-normalized typed payloads decoded at
	// the storage boundary. Rules should read these maps as stored facts, not as
	// raw JSON strings, so reruns stay deterministic and easy to test.
	//
	// These maps intentionally keep all values because social metadata can repeat:
	//
	//	og:image         -> many values possible
	//	twitter:card    -> usually one value, but still stored as typed payload data
	//
	// Presence rules should therefore ask "does this key have at least one
	// meaningful value?" instead of assuming a single scalar field.
	OGTags         map[string][]string
	TwitterTags    map[string][]string
	JSONLD         []seo.JSONLDRecord
	SchemaOrgCount int
	ContentSignals seo.ContentSignals
	Accessibility  seo.AccessibilitySignals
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
	// OutboundLinks carries stored internal/external link edges plus adapter-
	// hydrated target facts needed by deterministic Wave-2A link-health rules.
	//
	// The rule engine still does not query storage directly; callers are expected
	// to join links/pages/attempts first and pass the resulting target state in
	// here as plain facts.
	OutboundLinks []IssueLink
}

type IssueLink struct {
	RedirectStatus     int
	ReadURL            string // where the crawl read the target, if not as written
	TargetURL          string
	AnchorText         string
	Placement          string
	IsInternal         bool
	TargetStatusCode   *int
	TargetErrorType    string
	TargetFailed       bool // no page, by the definition that every list shares
	TargetCanonicalURL string
	CanonicalVerified  bool
}

// IssueRuleEngine evaluates versioned deterministic SEO/content rules over a
// run's saved HTML pages.
//
// The knobs are intentionally plain integers/strings so a caller can build a
// tiny test engine without a config object. withDefaults() turns zero values
// back into production defaults before any issue rows are emitted.
type IssueRuleEngine struct {
	// Score the same content regardless of publication choices. Never publish this pass as findings.
	RuleVersion                  string
	ThinContentWordThreshold     int
	DuplicateContentMinWordCount int
	// ReferenceYear is the crawl run year used by deterministic freshness checks
	// such as stale_year_in_title. When zero, year-based freshness rules stay off
	// so tests remain independent of wall-clock time.
	ReferenceYear int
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
	StartURL  string
	RuleCodes []string
	PageURLs  []string
}

// AnalyzeRun evaluates only facts bound to this run, including site findings
// even for an empty HTML sample. A URL selector always denotes a saved page.
// Site and page subjects can share the same URL but never the same rule code.
func (e IssueRuleEngine) AnalyzeRun(runID int64, pages []IssuePage, site *seo.SiteAIReadiness, options IssueAnalysisOptions) ([]seo.DetectedIssue, error) {
	if runID <= 0 {
		return nil, fmt.Errorf("run id is required")
	}
	for _, page := range pages {
		if page.RunID != runID {
			return nil, fmt.Errorf("page %d is outside run %d", page.ID, runID)
		}
	}
	if site != nil && (site.RunID == nil || *site.RunID != runID) {
		return nil, fmt.Errorf("site check is not bound to run %d", runID)
	}
	for _, code := range options.RuleCodes {
		switch strings.TrimSpace(code) {
		case IssueCodeSearchCrawlerBlocked, IssueCodeAISearchCrawlerBlocked, IssueCodeAITrainingCrawlerBlocked, IssueCodeLLMSTxtMissing:
			if len(options.PageURLs) > 0 {
				return nil, fmt.Errorf("site rule %q cannot be scoped to a page URL", code)
			}
			if site == nil {
				return nil, fmt.Errorf("site rule %q requires a site check for run %d", code, runID)
			}
		}
	}
	issues := e.AnalyzePagesWithOptions(pages, options)
	if site != nil && len(options.PageURLs) == 0 {
		siteIssues := e.EvaluateSiteAIReadiness(runID, *site)
		issues = append(issues, filterIssuesByOptions(siteIssues, options)...)
	}
	return issues, nil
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

	issues := make([]seo.DetectedIssue, 0)
	eligible := make([]IssuePage, 0, len(pages))
	forward := map[string]string{}
	for _, page := range pages {
		if page.eligibleForHTMLRules() && page.ContentSignals.RefreshURL != "" {
			forward[page.URL], _ = normalize.Normalize(page.ContentSignals.RefreshURL)
		}
	}
	for _, page := range pages {
		if page.eligibleForHTMLRules() {
			if dest := page.ContentSignals.RefreshURL; dest != "" {
				code := "meta_refresh_redirect"
				if forward[normalize.Destination(page.URL, forward)] != "" {
					code = "meta_refresh_loop"
				}
				issues = append(issues, e.issue(page, code, normalize.RedactURL(dest)))
				continue
			}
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
	var searchable []IssuePage
	excluded := make(map[string]bool)
	identities := make([]PageIdentity, len(eligible))
	for i, page := range eligible {
		identities[i] = page.Identity()
	}
	keys := PageKeys(identities)
	open, distinct := map[string]bool{}, map[string]bool{}
	for _, page := range eligible {
		distinct[keys[page.URL]] = true
		if !page.ExcludedFromSearch() {
			open[keys[page.URL]] = true
		} else {
			excluded[page.URL] = true
			continue
		}
		searchable = append(searchable, page)
	}
	logical, aliases, extra := pageAliases(searchable, keys)
	edges := map[string]string{}
	for _, p := range eligible {
		target := p.CanonicalURL
		if len(p.Canonicals) > 0 {
			target, _ = UniqueCanonical(p.Canonicals)
		}
		if validHTTPCanonicalURL(target) {
			edges[p.URL], _ = normalize.Normalize(target)
		}
	}
	cycles := CanonicalCycles(edges)
	// A filtered list that names the full list may share its title.
	deferred := map[string]bool{}
	for _, p := range logical {
		if target := edges[p.URL]; target != "" && directoryAddress(target) != directoryAddress(p.URL) && !cycles[p.URL] && !p.canonicalFails() {
			deferred[p.URL] = true
		}
	}
	separate := slices.DeleteFunc(slices.Clone(logical), func(p IssuePage) bool { return deferred[p.URL] || p.ContentSignals.ScriptOnly })
	titleGroups := duplicateGroups(separate, func(page IssuePage) string { return titleKey(page.Title) })
	metaDescriptionGroups := duplicateGroups(separate, func(page IssuePage) string { return comparableText(page.MetaDescription) })
	contentGroups := duplicateGroups(separate, func(page IssuePage) string {
		return page.normalizedContentDuplicateKey(e.DuplicateContentMinWordCount)
	})
	for _, p := range eligible {
		if p.ContentSignals.ScriptOnly {
			deferred[p.URL] = true
		}
	}
	skips := map[string][]string{}
	skipKeys := map[string]string{}
	for _, p := range eligible {
		if p.Accessibility.HeadingOutlineEvaluated && len(p.Accessibility.HeadingLevelSkips) > 0 {
			key := keys[p.URL]
			skipKeys[p.URL] = key
			for _, k := range p.Accessibility.Locators[IssueCodeHeadingLevelSkip] {
				if !slices.Contains(skips[key], k) {
					skips[key] = append(skips[key], k)
				}
			}
			if len(skips[key]) == 0 {
				skips[key] = nil
			}
		}
	}
	common, _ := RepeatedElement(skips)
	for _, page := range eligible {
		if excluded[page.URL] {
			local := slices.DeleteFunc(e.pageLocalIssues(page), func(i seo.DetectedIssue) bool { return SearchOnly(i.Code) })
			issues = append(issues, local...)
			continue
		}
		if cycles[page.URL] {
			issues = append(issues, e.issue(page, IssueCodeCanonicalCycle, "canonical_url="+edges[page.URL]))
		}
		if target := edges[page.URL]; target != "" && target != page.URL {
			status := page.canonicalStatus()
			switch {
			case page.canonicalFails():
				issues = append(issues, e.issue(page, IssueCodeCanonicalTargetBroken, fmt.Sprintf("canonical_url=%s status=%d error=%s", target, status, page.CanonicalError)))
			case page.CanonicalMoved || page.CanonicalRedirect != 0 || status >= 300 && status < 400 && status != 304 || page.CanonicalFinal != "" && page.CanonicalFinal != target:
				code := "canonical_target_redirect"
				if page.CanonicalFinal == page.URL {
					code = "canonical_target_return"
				}
				issues = append(issues, e.issue(page, code, target+" → "+page.CanonicalFinal))
			case !cycles[page.URL] && edges[target] != "" && edges[target] != target:
				page.CanonicalMoved = true // One finding for this tag is enough.
				issues = append(issues, e.issue(page, "canonical_target_chain", target+" → "+edges[target]))
			}
		}
		for _, a := range page.Alternates {
			if _, valid, _ := LanguageTag(a.Lang); !valid {
				issues = append(issues, e.issue(page, IssueCodeInvalidHreflang, fmt.Sprintf("hreflang=%q", a.Lang)))
				break
			}
		}
		local := e.pageLocalIssues(page)
		if peers := aliases[page.URL]; len(peers) > 1 {
			joined := joinedAddresses(peers)
			local = slices.DeleteFunc(local, func(i seo.DetectedIssue) bool {
				switch i.Code {
				case IssueCodeCanonicalMissing:
					// page_alias asks for the same tag. Extra addresses repeat it.
					return !joined || extra[page.URL]
				case IssueCodeCanonicalDiffers:
					target, _ := normalize.Normalize(page.CanonicalURL)
					return slices.ContainsFunc(peers, func(p IssuePage) bool { return p.URL == target })
				}
				return false
			})
			if !joined && !extra[page.URL] {
				var addresses []string
				for _, peer := range peers[:min(10, len(peers))] {
					addresses = append(addresses, peer.URL)
				}
				alias := e.issue(page, "page_alias", strings.Join(addresses, ", "))
				alias.Title = fmt.Sprintf("The same page has %d addresses", len(peers))
				issues = append(issues, alias)
			}
		}
		issues = append(issues, local...)
		if extra[page.URL] || deferred[page.URL] {
			continue
		}
		if key := titleKey(page.Title); key != "" && len(titleGroups[key]) > 1 {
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

	// A page with an open copy is not hidden from search.
	if closed := len(distinct) - len(open); closed*2 <= len(distinct) {
		for j, i := range issues {
			if (i.Code == IssueCodeNoindexRobotsMeta || i.Code == IssueCodeXRobotsNoindex) && i.URL != options.StartURL {
				issues[j].Severity = seo.IssueInfo
			}
		}
	}
	if common != "" {
		for j, issue := range issues {
			if keys := skips[skipKeys[issue.URL]]; issue.Code == IssueCodeHeadingLevelSkip && len(keys) == 1 && keys[0] == common {
				issues[j].Severity = seo.IssueInfo
			}
		}
	}
	return filterIssuesByOptions(issues, options)
}

// SearchOnly keeps evaluation and report denominators in sync. A missing
// document title also affects navigation. Explicit restrictions remain facts.
func SearchOnly(code string) bool {
	switch code {
	case IssueCodeTitleTooLong, IssueCodeTitleTooShort, IssueCodeStaleYearInTitle,
		IssueCodeMissingMetaDescription, IssueCodeMetaDescriptionTooShort, IssueCodeMetaDescriptionTooLong,
		"page_alias", IssueCodeDuplicateTitle, IssueCodeDuplicateMetaDescription, IssueCodeDuplicateContentNormalized,
		"canonical_target_chain", "canonical_target_redirect", "canonical_target_return", IssueCodeCanonicalCycle, IssueCodeCanonicalTargetBroken, IssueCodeCanonicalMissing, IssueCodeCanonicalInvalid,
		IssueCodeCanonicalConflict, IssueCodeCanonicalDiffers, IssueCodeCanonicalHostDiffers,
		IssueCodeInternalLinkToNoncanonical, IssueCodeInvalidHreflang, IssueCodeThinContent, IssueCodeAnswerReadinessWeak,
		IssueCodeStructuredDataMissing, IssueCodeJSONLDInvalid, IssueCodeOGTitleMissing, IssueCodeOGDescriptionMissing,
		IssueCodeOGImageMissing, IssueCodeTwitterCardMissing:
		return true
	}
	return false
}

// NeedsContent names the findings that scripts can settle after the page has
// loaded. They say nothing about a page that arrives without content.
func NeedsContent(code string) bool {
	switch code {
	case IssueCodeTemplateVariableLeak, IssueCodeMissingTitle, IssueCodeMultipleTitles, IssueCodeTitleTooLong, IssueCodeTitleTooShort, IssueCodeStaleYearInTitle, IssueCodeDuplicateTitle,
		IssueCodeMissingMetaDescription, IssueCodeMetaDescriptionTooShort, IssueCodeMetaDescriptionTooLong, IssueCodeDuplicateMetaDescription,
		IssueCodeMissingH1, IssueCodeMainLandmarkMissing, IssueCodeThinContent, IssueCodeAnswerReadinessWeak, IssueCodeStructuredDataMissing, IssueCodeCanonicalMissing:
		return true
	}
	return false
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

// EmptyTitle also covers invisible characters. They show nothing in a tab or a
// search result.
func EmptyTitle(title string) bool {
	return strings.TrimFunc(title, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }) == ""
}

// titleKey is empty for a title that shows nothing. Two of them share no title.
func titleKey(title string) string {
	if EmptyTitle(title) {
		return ""
	}
	return comparableText(title)
}

// TitleProblem checks one title alone.
func TitleProblem(title string) (code, details string) {
	if EmptyTitle(title) {
		return IssueCodeMissingTitle, "title is empty"
	}
	length, chars := textLengths(title)
	switch {
	case length < DefaultTitleTooShortMin && (length < 8 || length < 2*chars): // Four wide characters can hold a full name.
		return IssueCodeTitleTooShort, fmt.Sprintf("%s min=%d", lengthDetail("title", length, chars), DefaultTitleTooShortMin)
	case length > DefaultTitleTooLongMax:
		return IssueCodeTitleTooLong, fmt.Sprintf("%s max=%d", lengthDetail("title", length, chars), DefaultTitleTooLongMax)
	}
	return "", ""
}

func (e IssueRuleEngine) pageLocalIssues(page IssuePage) []seo.DetectedIssue {
	issues := make([]seo.DetectedIssue, 0, 22)
	if page.ContentSignals.ScriptOnly {
		page.ContentSignals.ScriptOnly = false
		issues = slices.DeleteFunc(e.pageLocalIssues(page), func(i seo.DetectedIssue) bool { return NeedsContent(i.Code) })
		return append(issues, e.issue(page, IssueCodeScriptOnly, "The page as delivered has no content"))
	}

	if titles := page.ContentSignals.Titles; len(titles) > 1 {
		// The right title may already be there, behind an old one.
		issues = append(issues, e.issue(page, IssueCodeMultipleTitles, fmt.Sprintf("titles=%d first=%q", len(titles), titles[0])))
	} else if code, details := TitleProblem(page.Title); code != "" {
		issues = append(issues, e.issue(page, code, details))
	}
	if fields, tokens := detectTemplateVariableLeaks(page); len(tokens) > 0 {
		i := e.issue(page, IssueCodeTemplateVariableLeak,
			fmt.Sprintf("fields=%s tokens=%s", strings.Join(fields, ","), strings.Join(tokens, ",")))
		if !slices.ContainsFunc(fields, func(f string) bool {
			return f == "title" || f == "meta_description" || f == "og:title" || f == "og:description"
		}) {
			i.Severity = seo.IssueWarning
		}
		issues = append(issues, i)
	}
	if staleYear, matchedSuffix, ok := detectStaleGuideYearInTitle(page.Title, e.ReferenceYear); ok {
		issues = append(issues, e.issue(page, IssueCodeStaleYearInTitle,
			fmt.Sprintf("year=%d reference_year=%d suffix=%q", staleYear, e.ReferenceYear, matchedSuffix)))
	}
	if strings.TrimSpace(page.MetaDescription) == "" {
		issues = append(issues, e.issue(page, IssueCodeMissingMetaDescription, "meta description is empty"))
	} else if descriptionLength, chars := textLengths(page.MetaDescription); descriptionLength < DefaultMetaDescriptionTooShortMin {
		issues = append(issues, e.issue(page, IssueCodeMetaDescriptionTooShort,
			fmt.Sprintf("%s min=%d", lengthDetail("meta_description", descriptionLength, chars), DefaultMetaDescriptionTooShortMin)))
	} else if descriptionLength > DefaultMetaDescriptionTooLongMax {
		issues = append(issues, e.issue(page, IssueCodeMetaDescriptionTooLong,
			fmt.Sprintf("%s max=%d", lengthDetail("meta_description", descriptionLength, chars), DefaultMetaDescriptionTooLongMax)))
	}
	// H1 rules intentionally use both stored heading facts:
	//
	//	h1 empty      -> missing_h1
	//	h1_count > 1 -> multiple_h1
	//
	// h1_count may be zero for older data or pages with no H1. Do not infer a
	// multiple-H1 issue unless extraction stored a positive count above one.
	if strings.TrimSpace(page.H1) == "" {
		issues = append(issues, e.issue(page, IssueCodeMissingH1, "no h1 shows any text"))
	} else if page.H1Count > 1 {
		issues = append(issues, e.issue(page, IssueCodeMultipleH1,
			fmt.Sprintf("h1_count=%d", page.H1Count)))
	}
	// Wave-1 metadata/social rules are intentionally straightforward:
	//
	//	scalar page fact missing     -> emit scalar-control finding
	//	typed social key has no value -> emit social-control finding
	//
	// They do not try to infer whether a missing field is acceptable for a
	// particular template yet. The first goal is to expose clean, rerunnable page-
	// level controls from stored facts only.
	if strings.TrimSpace(page.Lang) == "" {
		issues = append(issues, e.issue(page, IssueCodeHTMLLangMissing, "lang is empty"))
	}
	if strings.TrimSpace(page.Viewport) == "" {
		issues = append(issues, e.issue(page, IssueCodeViewportMissing, "viewport is empty"))
	}
	if strings.TrimSpace(page.Charset) == "" {
		issues = append(issues, e.issue(page, IssueCodeCharsetMissing, "charset is empty"))
	}
	if !hasComparableMetaValue(page.OGTags, "og:title") {
		issues = append(issues, e.issue(page, IssueCodeOGTitleMissing, "og:title is empty"))
	}
	if !hasComparableMetaValue(page.OGTags, "og:description") {
		issues = append(issues, e.issue(page, IssueCodeOGDescriptionMissing, "og:description is empty"))
	}
	if !hasComparableMetaValue(page.OGTags, "og:image") {
		issues = append(issues, e.issue(page, IssueCodeOGImageMissing, "og:image is empty"))
	} else if raw := brokenShareImage(page.OGTags); raw != "" {
		issues = append(issues, e.issue(page, IssueCodeOGImageMissing, fmt.Sprintf("og:image is not one address: %q", raw)))
	}
	if !hasComparableMetaValue(page.TwitterTags, "twitter:card") {
		issues = append(issues, e.issue(page, IssueCodeTwitterCardMissing, "twitter:card is empty"))
	}
	if brokenLinks := brokenInternalLinks(page.OutboundLinks); len(brokenLinks) > 0 {
		issues = append(issues, e.issue(page, IssueCodeBrokenInternalLink, brokenInternalLinkDetails(brokenLinks)))
	}
	if redirectLinks := internalLinksToRedirect(page.OutboundLinks); len(redirectLinks) > 0 {
		issues = append(issues, e.issue(page, IssueCodeInternalLinkToRedirect, internalLinkToRedirectDetails(redirectLinks)))
	}
	// Older snapshots only have link text. Never count a link in both checks.
	if !page.Accessibility.UnlabelledLinksEvaluated {
		if emptyAnchorLinks := internalLinksWithEmptyAnchorText(page.OutboundLinks); len(emptyAnchorLinks) > 0 {
			issues = append(issues, e.issue(page, IssueCodeEmptyAnchorText, emptyAnchorTextDetails(emptyAnchorLinks)))
		}
	}
	if noncanonicalLinks := internalLinksToNoncanonicalTargets(page.OutboundLinks); len(noncanonicalLinks) > 0 {
		issues = append(issues, e.issue(page, IssueCodeInternalLinkToNoncanonical, internalLinkToNoncanonicalDetails(noncanonicalLinks)))
	}
	if missingAltImages := imagesMissingAlt(page.Images); len(missingAltImages) > 0 {
		issues = append(issues, e.issue(page, IssueCodeMissingImageAlt,
			missingImageAltDetails(missingAltImages)))
	}
	meta := RobotsMetaDirectives(page.RobotsMeta, page.MetaTags)
	header := page.RobotsHeader
	if meta.NoIndex == "" && header.NoIndex == "" {
		switch page.ExpiredSource {
		case "meta", "legacy":
			meta.NoIndex = "unavailable_after"
		case "x-robots-tag":
			header.NoIndex = "unavailable_after"
		}
	}
	noIndex := meta.NoIndex != "" || header.NoIndex != ""
	noSnippet := meta.NoSnippet != "" || header.NoSnippet != ""
	if noIndex {
		code := IssueCodeNoindexRobotsMeta
		if meta.NoIndex == "" {
			code = IssueCodeXRobotsNoindex
		}
		issues = append(issues, e.issue(page, code, robotsEvidence(meta.NoIndex, header.NoIndex)))
	}
	if noSnippet {
		issues = append(issues, e.issue(page, IssueCodeNoSnippet, robotsEvidence(meta.NoSnippet, header.NoSnippet)))
	}
	// Emit one canonical finding per page. Keep all declarations in the
	// indexing evidence, even when one bad declaration shadows a valid URL.
	invalid := ""
	conflict := false
	if len(page.Canonicals) > 0 {
		page.CanonicalURL, conflict = UniqueCanonical(page.Canonicals)
		for _, c := range page.Canonicals {
			if c.Error != "" {
				invalid = fmt.Sprintf("source=%s reason=%s target=%q", c.Source, c.Error, c.Raw)
				break
			}
		}
	}
	if conflict {
		issues = append(issues, e.issue(page, IssueCodeCanonicalConflict, fmt.Sprintf("declarations=%d conflicting_targets=true", len(page.Canonicals))))
	} else if invalid != "" {
		issues = append(issues, e.issue(page, IssueCodeCanonicalInvalid, invalid))
	} else if strings.TrimSpace(page.CanonicalURL) == "" {
		issues = append(issues, e.issue(page, IssueCodeCanonicalMissing, "canonical URL is empty"))
	} else if !validHTTPCanonicalURL(page.CanonicalURL) {
		issues = append(issues, e.issue(page, IssueCodeCanonicalInvalid,
			fmt.Sprintf("canonical_url=%q", strings.TrimSpace(page.CanonicalURL))))
	} else if canonicalHostDiffers(page.URL, page.CanonicalURL) && page.CanonicalStatus == nil && page.CanonicalError == "" && !page.CanonicalMoved && page.CanonicalRedirect == 0 {
		// Crawls stay on their host. The two addresses are evidence enough.
		issues = append(issues, e.issue(page, IssueCodeCanonicalHostDiffers,
			fmt.Sprintf("page_url=%q canonical_url=%q", strings.TrimSpace(page.URL), strings.TrimSpace(page.CanonicalURL))))
	} else if page.CanonicalStatus != nil && *page.CanonicalStatus == 200 && !page.CanonicalMoved && page.CanonicalRedirect == 0 && (page.CanonicalFinal == "" || !canonicalPointsToDifferentURL(page.CanonicalFinal, page.CanonicalURL)) {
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
	threshold := e.ThinContentWordThreshold
	if page.ReviewThreshold != nil {
		threshold = page.ReviewThreshold.MinWords
	}
	wordsKnown := !NeedsSegmentation(page.Lang)
	if page.Locale != nil {
		wordsKnown = page.Locale.Segmentation == "whitespace"
	} else if page.MainText != "" && wordsKnown {
		wordsKnown = DetectLocale(page.MainText, page.Lang).Segmentation == "whitespace"
	}
	if threshold > 0 && (page.ContentSignals.EmptyBody && !noIndex || wordsKnown && page.hasTextSignal() && page.WordCount < threshold) {
		issue := e.issue(page, IssueCodeThinContent, wordDetails(page.WordCount, threshold, wordsKnown))
		if page.ContentSignals.EmptyBody {
			issue.Severity = seo.IssueWarning
		}
		issues = append(issues, issue)
	}

	// Deterministic AI/GEO readiness controls.
	typed, invalidCount := JSONLDStats(page.JSONLD, false)
	typed = typed || page.SchemaOrgCount > 0 || page.Markup != nil && page.Markup.SchemaOrg
	if invalidCount > 0 {
		issues = append(issues, e.issue(page, IssueCodeJSONLDInvalid,
			fmt.Sprintf("invalid_jsonld_blocks=%d total=%d", invalidCount, len(page.JSONLD))))
	} else if !typed {
		issues = append(issues, e.issue(page, IssueCodeStructuredDataMissing, fmt.Sprintf("json_ld=%d typed_nodes=0 schema_org=0", len(page.JSONLD))))
	}
	if markers := detectRawMarkupPollution(page.MainText, page.ContentSignals); len(markers) > 0 {
		issues = append(issues, e.issue(page, IssueCodeRawMarkupPollution,
			fmt.Sprintf("markers=%s", strings.Join(markers, ", "))))
	}
	if wordsKnown && page.hasTextSignal() && !noIndex && !noSnippet && page.contentWords() >= e.ThinContentWordThreshold &&
		len(page.H2) == 0 && len(page.H3) == 0 && page.H1Count < 2 && !typed &&
		!page.Accessibility.LowHeadings {
		issues = append(issues, e.issue(page, IssueCodeAnswerReadinessWeak,
			fmt.Sprintf("word_count=%d h2=0 h3=0 valid_structured_data=false", page.contentWords())))
	}

	// Deterministic HTML accessibility controls (fail-closed for legacy rows).
	if page.Accessibility.HasMainLandmark != nil {
		if !*page.Accessibility.HasMainLandmark {
			details := "main_landmark_count=0"
			if page.Accessibility.SkipLink {
				details += " skip_link=true"
			}
			i := e.issue(page, IssueCodeMainLandmarkMissing, details)
			if nav := page.Accessibility.HasNavigation; nav != nil && (!*nav || page.Accessibility.SkipLink) {
				i.Severity = seo.IssueInfo
			}
			issues = append(issues, i)
		} else if page.Accessibility.MainLandmarkCount > 1 {
			issues = append(issues, e.issue(page, IssueCodeMultipleMainLandmarks,
				fmt.Sprintf("main_landmark_count=%d", page.Accessibility.MainLandmarkCount)))
		}
	}
	if page.Accessibility.HeadingOutlineEvaluated && len(page.Accessibility.HeadingLevelSkips) > 0 {
		issues = append(issues, e.issue(page, IssueCodeHeadingLevelSkip,
			fmt.Sprintf("skips=%s", strings.Join(page.Accessibility.HeadingLevelSkips, ", "))))
	}
	if c := page.Accessibility.Controls; c != nil {
		if c.UnnamedButtons > 0 {
			issues = append(issues, hiddenAtFirst(e.issue(page, IssueCodeUnnamedButton, fmt.Sprintf("unnamed_buttons=%d", c.UnnamedButtons)), c.HiddenButtons, c.UnnamedButtons))
		}
		if c.PlaceholderOnly > 0 {
			issues = append(issues, e.issue(page, "placeholder_only_field", fmt.Sprintf("placeholder_only=%d", c.PlaceholderOnly)))
		}
		if c.UnlabelledFields > 0 {
			issues = append(issues, hiddenAtFirst(e.issue(page, IssueCodeUnlabelledFormField, fmt.Sprintf("unlabelled_fields=%d", c.UnlabelledFields)), c.HiddenFields, c.UnlabelledFields))
		}
	}
	if page.Accessibility.UnlabelledLinksEvaluated && page.Accessibility.UnlabelledLinksCount > 0 {
		details := fmt.Sprintf("unlabelled_links=%d", page.Accessibility.UnlabelledLinksCount)
		if len(page.Accessibility.UnlabelledLinkExamples) > 0 {
			details += " examples=" + strings.Join(page.Accessibility.UnlabelledLinkExamples, ", ")
		}
		issue := e.issue(page, IssueCodeUnlabelledLink, details)
		a := page.Accessibility
		if a.LinkTargetsObserved && len(a.UnnamedTargets)+a.HiddenLinksCount == a.UnlabelledLinksCount {
			named := make(map[string]bool, len(a.NamedTargets))
			for _, u := range a.NamedTargets {
				named[u] = true
			}
			if !slices.ContainsFunc(a.UnnamedTargets, func(u string) bool { return ScriptTarget(u) || !named[u] }) {
				issue.Severity = seo.IssueInfo
			}
		}
		if n := a.HiddenLinksCount; n > 0 {
			issue.Details += fmt.Sprintf(" %s%d", HiddenByStyle, n)
		}
		issues = append(issues, issue)
	}

	return issues
}

// EvaluateSiteAIReadiness converts site-level robots.txt AI crawler checks and
// /llms.txt discovery results into deterministic, versioned DetectedIssue rows.
func (e IssueRuleEngine) EvaluateSiteAIReadiness(runID int64, check seo.SiteAIReadiness) []seo.DetectedIssue {
	e = e.withDefaults()
	baseURL := strings.TrimSpace(check.BaseURL)
	if runID <= 0 || baseURL == "" {
		return nil
	}

	sitePage := IssuePage{
		RunID: runID,
		URL:   baseURL,
	}

	var web, blockedSearch []string
	critical, chosen := false, true
	// Only older path checks lack both page counts and web search policies.
	hasWeb := slices.ContainsFunc(check.Crawlers, func(p seo.AICrawlerPolicy) bool {
		return p.Role == seo.CrawlerRoleWeb
	})
	var blockedTraining []string
	for _, policy := range check.Crawlers {
		if !policy.Blocked() {
			continue
		}
		agent := policy.UserAgent
		if policy.Pages > 0 {
			agent += " " + policy.AccessSummary()
		} else if policy.Target != "" {
			agent += " (" + policy.Target + ")"
		}
		switch policy.Role {
		case seo.CrawlerRoleWeb:
			web = append(web, agent)
			critical = critical || policy.StartBlocked || policy.BlockedPages*2 > policy.Pages
		case seo.AICrawlerRoleSearch:
			blockedSearch = append(blockedSearch, agent)
			chosen = chosen && policy.Named
		case seo.AICrawlerRoleTraining:
			if !hasWeb && policy.Pages == 0 {
				blockedTraining = append(blockedTraining, agent)
			}
		}
	}

	issues := make([]seo.DetectedIssue, 0, 3)
	if len(web) > 0 {
		issue := e.issue(sitePage, IssueCodeSearchCrawlerBlocked, strings.Join(web, ", "))
		if critical {
			issue.Severity = seo.IssueError
		}
		issues = append(issues, issue)
	}
	if len(blockedSearch) > 0 {
		issue := e.issue(sitePage, IssueCodeAISearchCrawlerBlocked,
			fmt.Sprintf("robots_url=%s blocked=%s", strings.TrimSpace(check.RobotsURL), strings.Join(blockedSearch, ", ")))
		if chosen {
			issue.Severity = seo.IssueInfo // Somebody wrote a rule for each of them.
		}
		issues = append(issues, issue)
	}
	if len(blockedTraining) > 0 {
		issues = append(issues, e.issue(sitePage, IssueCodeAITrainingCrawlerBlocked,
			fmt.Sprintf("robots_url=%s blocked=%s", strings.TrimSpace(check.RobotsURL), strings.Join(blockedTraining, ", "))))
	}
	// A failed, denied or rate-limited request doesn't establish absence.
	status := check.LLMSTxtStatus
	if status == 404 || status == 410 || check.LLMSTxtKind == "html" || check.LLMSTxtKind == "empty" || (status >= 200 && status < 300 && check.LLMSTxtBytes <= 0 && check.LLMSTxtKind == "") {
		issues = append(issues, e.issue(sitePage, IssueCodeLLMSTxtMissing,
			fmt.Sprintf("llms_txt_url=%s status=%d bytes=%d", strings.TrimSpace(check.LLMSTxtURL), check.LLMSTxtStatus, check.LLMSTxtBytes)))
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

// contentWords falls back to all words on pages saved by an older version.
func (page IssuePage) contentWords() int {
	if n := page.ContentSignals.ContentWords; n != nil {
		return *n
	}
	return page.WordCount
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
// Ignore host case and fragments while preserving subdomains and query order.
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

// CanonicalOnOwnHost is false for an address that is no address too.
func CanonicalOnOwnHost(pageURL, canonicalURL string) bool {
	_, err := normalize.Normalize(strings.TrimSpace(canonicalURL))
	return err == nil && validHTTPCanonicalURL(canonicalURL) && !canonicalHostDiffers(pageURL, canonicalURL)
}

func comparableText(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(raw), " "))
}

// hasComparableMetaValue answers the exact question the Wave-1 social rules
// care about:
//
//	does this stored meta key have at least one meaningful value?
//
// Why this helper exists:
//   - social payloads are stored as map[string][]string, not one scalar field
//   - callers should not repeat trim/lower/empty logic in every rule
//   - rules should stay focused on semantics, not payload plumbing
//
// brokenShareImage returns the first value when none of them is one address.
// Leftover separators, such as "||", join two addresses or end one.
func brokenShareImage(values map[string][]string) string {
	first := ""
	for _, raw := range collectMetaValuesIgnoreCase(values, "og:image") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		web := err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != ""
		if err == nil && (u.Scheme == "" || web) && !strings.Contains(raw, "||") {
			return ""
		}
		if first == "" {
			first = normalize.RedactURL(raw)
		}
	}
	return first
}

func hasComparableMetaValue(values map[string][]string, key string) bool {
	wantedKey := strings.ToLower(strings.TrimSpace(key))
	for candidateKey, candidateValues := range values {
		if strings.ToLower(strings.TrimSpace(candidateKey)) != wantedKey {
			continue
		}
		for _, value := range candidateValues {
			if comparableText(value) != "" {
				return true
			}
		}
	}
	return false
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

func lengthDetail(field string, cells, chars int) string {
	if cells != chars {
		return fmt.Sprintf("length %d (%d characters, wide ones count double)", cells, chars)
	}
	return fmt.Sprintf("%s_length=%d", field, cells)
}

func textLengths(raw string) (int, int) {
	chars := 0
	cells := 0
	// Compose Korean syllables and count a joined emoji sequence once.
	emoji, joined := false, false
	for _, r := range norm.NFC.String(strings.Join(strings.Fields(raw), " ")) {
		if r == 0x200d {
			joined = emoji
			continue
		}
		if emoji && r >= 0x1f3fb && r <= 0x1f3ff {
			continue
		}
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
			continue
		}
		emoji = r >= 0x1f000 && r <= 0x1faff || r >= 0x2600 && r <= 0x27bf
		skip := joined && emoji
		joined = false
		if skip {
			continue
		}
		chars++
		cells++
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			cells++
		}
	}
	return cells, chars
}

func (p IssuePage) canonicalStatus() int {
	if p.CanonicalStatus == nil {
		return 0
	}
	return *p.CanonicalStatus
}

func (p IssuePage) canonicalFails() bool {
	failure, status := seo.AttemptStatus(p.CanonicalError), p.canonicalStatus()
	return failure.IsRedirectFailure() || failure.IsNetworkError() || status >= 400 && !seo.RetryLater(status, p.CanonicalError) && !seo.AsksForAccess(status)
}

// Scripts give each such link a purpose of its own.
// HiddenByStyle precedes a count in the details of a finding.
const HiddenByStyle = "hidden_by_style="

// hiddenAtFirst turns a finding into a note when the page's own style rules
// hide every cause. A script may still show it, so the note stays.
func hiddenAtFirst(issue seo.DetectedIssue, hidden, all int) seo.DetectedIssue {
	if hidden > 0 {
		issue.Details += fmt.Sprintf(" %s%d", HiddenByStyle, hidden)
	}
	if hidden > 0 && hidden == all {
		issue.Severity = seo.IssueInfo
	}
	return issue
}

// ScriptTarget reports a link that runs a script and names no destination.
func ScriptTarget(u string) bool {
	return u == "" || strings.HasSuffix(u, "#") || strings.HasPrefix(strings.ToLower(u), "javascript:")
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

func brokenInternalLinks(links []IssueLink) []IssueLink {
	broken := make([]IssueLink, 0)
	for _, link := range links {
		if !link.IsInternal {
			continue
		}
		if seo.AttemptStatus(link.TargetErrorType).IsRedirectFailure() || link.TargetFailed {
			broken = append(broken, link)
			continue
		}
		if link.TargetStatusCode != nil {
			status := *link.TargetStatusCode
			if status >= 400 && !seo.RetryLater(status, link.TargetErrorType) && !seo.AsksForAccess(status) {
				broken = append(broken, link)
			}
			continue
		}
		switch seo.AttemptStatus(link.TargetErrorType) {
		case "", seo.AttemptRobotsDenied, seo.AttemptRobotsUnavailable, seo.AttemptOutOfScope, seo.AttemptBudgetExceeded, seo.AttemptFilteredOut, seo.AttemptRateLimited:
			continue
		default:
			broken = append(broken, link)
		}
	}
	return broken
}

func internalLinksToRedirect(links []IssueLink) []IssueLink {
	redirects := make([]IssueLink, 0)
	for _, link := range links {
		if seo.AttemptStatus(link.TargetErrorType).IsRedirectFailure() || link.TargetFailed || link.TargetStatusCode != nil && *link.TargetStatusCode >= 400 || link.TargetStatusCode == nil && link.TargetErrorType != "" {
			continue
		}
		if link.RedirectStatus != 0 {
			link.TargetStatusCode = &link.RedirectStatus
		}
		if !link.IsInternal || link.TargetStatusCode == nil {
			continue
		}
		if status := *link.TargetStatusCode; status >= 300 && status < 400 && status != 304 {
			redirects = append(redirects, link)
		}
	}
	return redirects
}

func internalLinksWithEmptyAnchorText(links []IssueLink) []IssueLink {
	empty := make([]IssueLink, 0)
	for _, link := range links {
		if !link.IsInternal {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(link.Placement), "image") {
			continue
		}
		if comparableText(link.AnchorText) == "" {
			empty = append(empty, link)
		}
	}
	return empty
}

func internalLinksToNoncanonicalTargets(links []IssueLink) []IssueLink {
	noncanonical := make([]IssueLink, 0)
	for _, link := range links {
		if !link.IsInternal {
			continue
		}
		canonicalURL := strings.TrimSpace(link.TargetCanonicalURL)
		if !link.CanonicalVerified || canonicalURL == "" || !validHTTPCanonicalURL(canonicalURL) {
			continue
		}
		if canonicalPointsToDifferentURL(link.TargetURL, canonicalURL) {
			noncanonical = append(noncanonical, link)
		}
	}
	return noncanonical
}

// answered names a link target with its answer. The answer to an old HTTP link
// came from the HTTPS address, so both are named.
func (l IssueLink) answered(answer string) string {
	written := strings.TrimSpace(l.TargetURL)
	if read := strings.TrimSpace(l.ReadURL); read != "" && read != written {
		return fmt.Sprintf("%s (%s; linked as %s)", read, answer, written)
	}
	if answer == "" {
		return written
	}
	return fmt.Sprintf("%s (%s)", written, answer)
}

func brokenInternalLinkDetails(links []IssueLink) string {
	return issueLinkDetails("broken_internal_links", links, func(link IssueLink) string {
		if seo.AttemptStatus(link.TargetErrorType).IsRedirectFailure() || link.TargetFailed {
			return link.answered(link.TargetErrorType)
		}
		if link.TargetStatusCode != nil {
			return link.answered(strconv.Itoa(*link.TargetStatusCode))
		}
		return link.answered(strings.TrimSpace(link.TargetErrorType))
	})
}

func internalLinkToRedirectDetails(links []IssueLink) string {
	return issueLinkDetails("internal_links_to_redirect", links, func(link IssueLink) string {
		if link.TargetStatusCode == nil {
			return strings.TrimSpace(link.TargetURL)
		}
		return link.answered(strconv.Itoa(*link.TargetStatusCode))
	})
}

func emptyAnchorTextDetails(links []IssueLink) string {
	return issueLinkDetails("internal_links_with_empty_anchor_text", links, func(link IssueLink) string {
		placement := strings.TrimSpace(link.Placement)
		if placement == "" {
			return strings.TrimSpace(link.TargetURL)
		}
		return fmt.Sprintf("%s (%s)", strings.TrimSpace(link.TargetURL), placement)
	})
}

func internalLinkToNoncanonicalDetails(links []IssueLink) string {
	return issueLinkDetails("internal_links_to_noncanonical_url", links, func(link IssueLink) string {
		canonicalURL := strings.TrimSpace(link.TargetCanonicalURL)
		if canonicalURL == "" {
			return strings.TrimSpace(link.TargetURL)
		}
		return fmt.Sprintf("%s -> %s", strings.TrimSpace(link.TargetURL), canonicalURL)
	})
}

func issueLinkDetails(label string, links []IssueLink, example func(IssueLink) string) string {
	examples := make([]string, 0, maxDuplicateIssueExampleURLs)
	for _, link := range links {
		if len(examples) >= maxDuplicateIssueExampleURLs {
			break
		}
		entry := strings.TrimSpace(example(link))
		if entry != "" {
			examples = append(examples, entry)
		}
	}
	if len(examples) == 0 {
		return fmt.Sprintf("%s=%d", label, len(links))
	}
	return fmt.Sprintf("%s=%d examples=%s", label, len(links), strings.Join(examples, ", "))
}

var (
	rawShortcodePattern   = regexp.MustCompile(`(?i)\[(?:/)?(?:vc_[a-z0-9_]+|et_pb_[a-z0-9_]+|fusion_[a-z0-9_]+|elementor-[a-z0-9_-]+)\b`)
	encodedHTMLTokenRegex = regexp.MustCompile(`\b(?:JTND[A-Za-z0-9+/=]{6,}|(?:PGRpdi|PHNjcmlwd|PGZvcm0|PHN0eWxl)[A-Za-z0-9+/=]{4,})`)
)

// detectRawMarkupPollution scans extracted visible text and top content terms
// for common CMS/page-builder shortcode leaks and base64-encoded HTML payloads
// that should never appear in human- or AI-readable copy.
func detectRawMarkupPollution(mainText string, signals seo.ContentSignals) []string {
	seen := make(map[string]bool)
	markers := make([]string, 0, maxDuplicateIssueExampleURLs)
	addMarker := func(marker string) {
		marker = strings.TrimSpace(marker)
		if marker == "" || seen[marker] || len(markers) >= maxDuplicateIssueExampleURLs {
			return
		}
		seen[marker] = true
		markers = append(markers, marker)
	}

	if mainText != "" {
		for _, match := range rawShortcodePattern.FindAllString(mainText, maxDuplicateIssueExampleURLs) {
			addMarker(strings.ToLower(match))
		}
		for _, match := range encodedHTMLTokenRegex.FindAllString(mainText, maxDuplicateIssueExampleURLs) {
			if len(match) > 16 {
				match = match[:16] + "..."
			}
			addMarker(match)
		}
	}

	for _, term := range signals.TopTerms {
		lower := strings.ToLower(strings.TrimSpace(term.Text))
		if strings.HasPrefix(lower, "vc_") ||
			strings.HasPrefix(lower, "et_pb_") ||
			strings.HasPrefix(lower, "fusion_builder") ||
			strings.HasPrefix(lower, "jtnd") {
			addMarker(lower)
		}
	}

	return markers
}

func wordDetails(words, threshold int, known bool) string {
	if !known {
		return "Empty page body. Words not counted."
	}
	return fmt.Sprintf("word_count=%d threshold=%d", words, threshold)
}

// ExcludedFromSearch reports whether the captured page opts out of search.
func (p IssuePage) ExcludedFromSearch() bool {
	return p.ExpiredSource != "" || p.RobotsHeader.NoIndex != "" || RobotsMetaDirectives(p.RobotsMeta, p.MetaTags).NoIndex != ""
}

const ruleVersionPrefix = "extraction-issues-v"

// RuleVersion names version n of the rules, and RuleNumber reads the number
// back. It returns 0 for any other text.
func RuleVersion(n int) string { return ruleVersionPrefix + strconv.Itoa(n) }

func RuleNumber(version string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(version, ruleVersionPrefix))
	return n
}

var ruleVersions = regexp.MustCompile(regexp.QuoteMeta(ruleVersionPrefix) + `([0-9]+)`)

// OldestRules also reads the text for a run whose rules ran in parts. A check of
// one rule must not change what the others say. It returns 0 for other text.
func OldestRules(version string) int {
	oldest := 0
	for _, m := range ruleVersions.FindAllStringSubmatch(version, -1) {
		if n, _ := strconv.Atoi(m[1]); oldest == 0 || n < oldest {
			oldest = n
		}
	}
	return oldest
}
