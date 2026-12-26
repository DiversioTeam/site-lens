package extract

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	// Matches CMS/SEO template placeholders that should never render in public HTML:
	// - Yoast / WordPress: %%title%%, %%sitename%%, %%sep%%, %%page%%, %%excerpt%%
	// - Mustache / Handlebars / Liquid: {{title}}, {{ page.title }}, {{ page.title | escape }}
	// - AIOSEO / RankMath named tokens: %title%, %sitename%, %post_title%, %site_title%
	templateVariablePattern = regexp.MustCompile(
		`(?i)(?:%%[a-z0-9_]+%%|\{\{-?\s*[a-z_][a-z0-9_.-]*(?:\s*\|\s*[^{}|]{1,80}){0,5}\s*-?\}\}|%(?:title|sitename|site_title|post_title|page|sep|excerpt|tagline|currentyear)%)`,
	)

	// Unambiguous template-engine / SEO-plugin names that clearly indicate
	// technical documentation when paired with a single token in prose.
	// Deliberately omits everyday English nouns like "liquid" or "twig".
	unambiguousTemplateEnginePattern = regexp.MustCompile(
		`(?i)\b(?:mustache|handlebars|jinja|yoast|aioseo|rank\s*math)\b`,
	)

	// Explicit documentation/teaching cues around template syntax.
	templateDocCuePattern = regexp.MustCompile(
		`(?i)\b(?:templates? (?:tags?|engines?|languages?|strings?|literals?|files?)|in (?:an? |the |your )?(?:\w+ )?templates?|variables|(?:templates?|liquid|theme|title|the|a|this) variable|variable names?|placeholders?|syntax|shortcodes?)\b`,
	)

	// Strict syntax-teaching cue required on a prefix segment before the token segment,
	// so product categories like "Liquid Soap" or "Resume Templates" cannot exempt leaks.
	templatePrefixSyntaxCuePattern = regexp.MustCompile(
		`(?i)\b(?:syntax|variables|(?:templates?|liquid|theme|title) variable|variable names?|placeholders?|shortcodes?)\b`,
	)

	// Explicit stale guide suffix forms like "(2024 Guide)", "- 2024 Guide", ": 2024 Guide".
	explicitGuideYearSuffixPattern = regexp.MustCompile(
		`(?i)(?:\(\s*(20\d{2})\s+guide\s*\)|[-–:|]\s*(20\d{2})\s+guide)$`,
	)

	// Trailing "in 2024" / "for 2025" freshness suffix (never matching year ranges like 2024-2026).
	evergreenInForYearSuffixPattern = regexp.MustCompile(
		`(?i)\b(?:in|for)\s+(20\d{2})$`,
	)

	// Evergreen guide/freshness words required before flagging ambiguous "in/for YYYY" suffixes,
	// so historical titles like "Olympic Games in 2024" or "Tax Revenue in 2024" are not flagged.
	evergreenGuideSignalPattern = regexp.MustCompile(
		`(?i)\b(?:guide|playbook|checklist|handbook|tutorial|tips|strategies|strategy|best\s+practices|examples)\b`,
	)

	// Trailing spaced brand-name delimiter (" | Brand", " - Brand", " – Brand", " : Brand").
	// Deliberately requires spaces around the delimiter so hyphenated brands ("Example-Co")
	// and year ranges ("2024-2026") are not split mid-token.
	spacedBrandDelimiterPattern = regexp.MustCompile(`\s+[|–:-]\s+`)

	// Actual year-plus-guide phrase (e.g. "2024 Guide") prevented from being stripped
	// as a trailing brand suffix while allowing brand names like "Tom's Guide".
	yearGuidePhrasePattern = regexp.MustCompile(`(?i)\b20\d{2}\s+guide\b`)

	// Trailing year range such as "2024-2026" or "2024 – 2026" (never split as a brand suffix).
	trailingYearRangePattern = regexp.MustCompile(`(?i)\b20\d{2}\s*[-–]\s*(20\d{2})$`)

	// Pure 4-digit year token, prevented from being stripped as a trailing brand name.
	pureYearPattern = regexp.MustCompile(`^20\d{2}$`)
)

const maxTemplateLeakExamples = 5

func collectMetaValuesIgnoreCase(tags map[string][]string, targetKey string) []string {
	if len(tags) == 0 {
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(targetKey))
	if want == "" {
		return nil
	}
	matchingKeys := make([]string, 0, 2)
	for k := range tags {
		if strings.ToLower(strings.TrimSpace(k)) == want {
			matchingKeys = append(matchingKeys, k)
		}
	}
	if len(matchingKeys) == 0 {
		return nil
	}
	sort.Strings(matchingKeys)
	out := make([]string, 0, len(matchingKeys))
	for _, k := range matchingKeys {
		out = append(out, tags[k]...)
	}
	return out
}

func isPlaceholderOnlyText(raw string) bool {
	cleaned := strings.TrimSpace(templateVariablePattern.ReplaceAllString(raw, ""))
	cleaned = strings.Trim(cleaned, " |-–:")
	return cleaned == ""
}

func isLikelyIntentionalTemplateDocExample(raw string, matches []string) bool {
	// Multi-token strings (e.g. "%%title%% %%page%% | %%sitename%%" or "Topic %%sep%% %%sitename%%")
	// are almost always broken CMS template rendering, even if the page mentions templates.
	if len(matches) != 1 {
		return false
	}
	// A filter such as {{ name | escape }} holds no brand delimiter.
	trimmed := strings.TrimSpace(templateVariablePattern.ReplaceAllString(raw, "{{token}}"))

	// Split on spaced title/brand delimiters independently of stale-year brand rules
	// and inspect the specific segment that holds the template token.
	segments := spacedBrandDelimiterPattern.Split(trimmed, -1)
	tokenSegment := ""
	tokenIdx := -1
	for i, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if templateVariablePattern.MatchString(seg) {
			// A placeholder-only segment (such as "%%title%%" in
			// "%%title%% | Evergreen Templates Guide" or "{{template}}" in
			// "Kitchen Cabinets | {{template}}") is always a leak.
			if isPlaceholderOnlyText(seg) {
				return false
			}
			tokenSegment = seg
			tokenIdx = i
			break
		}
	}
	if tokenSegment == "" {
		return false
	}

	// Remove the matched template token itself before looking for explanatory
	// documentation context so neither a trailing brand suffix nor the token
	// name itself (like "{{template}}") can self-exempt.
	withoutToken := strings.TrimSpace(templateVariablePattern.ReplaceAllString(tokenSegment, " "))
	withoutToken = strings.Trim(withoutToken, " |-–:")
	if len(withoutToken) < 12 {
		return false
	}
	if unambiguousTemplateEnginePattern.MatchString(withoutToken) || templateDocCuePattern.MatchString(withoutToken) {
		return true
	}
	// Allow an explicit syntax-teaching prefix segment before the token segment
	// (e.g. "Mustache syntax - Rendering {{title}} in a heading") only when that
	// prefix carries an explicit syntax/variable/placeholder/shortcode cue,
	// so product categories like "Liquid Soap" or "Resume Templates" never exempt leaks.
	for i := 0; i < tokenIdx; i++ {
		if templatePrefixSyntaxCuePattern.MatchString(segments[i]) {
			return true
		}
	}
	return false
}

// TemplateFields checks the title and the description alone.
func TemplateFields(title, description string) []string {
	fields, _ := detectTemplateVariableLeaks(IssuePage{Title: title, MetaDescription: description})
	return fields
}

func detectTemplateVariableLeaks(page IssuePage) ([]string, []string) {
	type candidate struct {
		field  string
		values []string
	}
	candidates := []candidate{
		{field: "title", values: []string{page.Title}},
		{field: "meta_description", values: []string{page.MetaDescription}},
		{field: "og:title", values: collectMetaValuesIgnoreCase(page.OGTags, "og:title")},
		{field: "og:description", values: collectMetaValuesIgnoreCase(page.OGTags, "og:description")},
		{field: "twitter:title", values: collectMetaValuesIgnoreCase(page.TwitterTags, "twitter:title")},
		{field: "twitter:description", values: collectMetaValuesIgnoreCase(page.TwitterTags, "twitter:description")},
	}

	var extra []string
	for k := range page.OGTags {
		key := strings.ToLower(strings.TrimSpace(k))
		if strings.HasPrefix(key, "og:") && key != "og:title" && key != "og:description" {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, k := range slices.Compact(extra) {
		candidates = append(candidates, candidate{k, collectMetaValuesIgnoreCase(page.OGTags, k)})
	}
	var fields []string
	var tokens []string
	seenToken := make(map[string]struct{})
	report := func(field string, matches []string) {
		if len(matches) == 0 {
			return
		}
		fields = append(fields, field)
		for _, m := range matches {
			key := strings.ToLower(strings.TrimSpace(m))
			if _, exists := seenToken[key]; exists {
				continue
			}
			seenToken[key] = struct{}{}
			if len(tokens) < maxTemplateLeakExamples {
				tokens = append(tokens, strings.TrimSpace(m))
			}
		}
	}
	unfilled := page.unfilled()
	for _, c := range candidates {
		var matches []string
		for _, raw := range c.values {
			matches = append(matches, placeholders(raw, true)...)
		}
		report(c.field, matches)
		if c.field == "meta_description" {
			report("h1", unfilled.H1)
			report("heading", unfilled.Headings)
		}
	}
	report("image_alt", unfilled.ImageAlts)

	return fields, tokens
}

// placeholders finds the template text in one value, unless the value teaches how
// to write templates.
func placeholders(raw string, defaults bool) []string {
	if defaults && isDefaultText(raw) {
		return []string{cleanText(raw)}
	}
	matches := templateVariablePattern.FindAllString(raw, -1)
	if isLikelyIntentionalTemplateDocExample(raw, matches) {
		return nil
	}
	return matches
}

// unfilled returns the placeholders in headings and image descriptions. Pages
// saved by earlier versions hold the texts themselves.
func (page IssuePage) unfilled() seo.UnfilledText {
	if u := page.ContentSignals.Unfilled; u != nil {
		return *u
	}
	var u seo.UnfilledText
	client := page.Accessibility.ClientTemplate != nil && *page.Accessibility.ClientTemplate
	u.H1 = headingPlaceholders(page.H1, true, client)
	for _, h := range slices.Concat(page.H2, page.H3) {
		u.Headings = append(u.Headings, headingPlaceholders(h, false, client)...)
	}
	for _, img := range page.Images {
		if !client && AltPlaceholder(img.Alt) {
			u.ImageAlts = append(u.ImageAlts, img.Alt)
		}
	}
	return u
}

// headingPlaceholders leaves out what a script fills in. No framework in the
// browser fills in %title%.
func headingPlaceholders(text string, h1, filled bool) []string {
	found := placeholders(text, h1)
	if filled {
		found = slices.DeleteFunc(found, func(m string) bool { return strings.HasPrefix(m, "{{") })
	}
	return found
}

// AltPlaceholder reports a description that is all template. Others can teach
// syntax.
func AltPlaceholder(alt string) bool {
	return templateVariablePattern.MatchString(alt) && isPlaceholderOnlyText(alt)
}

// filledByScripts finds the parts of a page where a framework replaces
// {{ name }} in the browser. Everything outside them stays as it is.
func filledByScripts(root *html.Node) func(*html.Node) bool {
	parts := map[*html.Node]bool{}
	var directives []*html.Node
	var app *html.Node
	scripts, react, alpine, templates := false, false, false, false
	for n := range root.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		scripts = scripts || executable(n)
		templates = templates || scriptTemplate(n)
		react = react || hasAttr(n, "data-reactroot")
		alpine = alpine || hasAttr(n, "x-data")
		if app == nil && strings.EqualFold(attr(n, "id"), "app") {
			app = n
		}
		if clientBinding(n) {
			directives = append(directives, n)
		}
	}
	if !scripts { // Nothing on this page can fill anything in.
		return func(*html.Node) bool { return false }
	}
	if templates { // Any part can come from one of them.
		parts[root] = true
	}
	if app != nil && !react { // The usual place for Vue.
		parts[app] = true
	}
	for _, n := range directives {
		// Alpine shares two short forms with Vue, but never fills in braces.
		if alpine && !clientBindingName(n, "v-", "ng-", "data-ng-", "data-bind") {
			continue
		}
		// The framework starts somewhere above, at most below the body.
		for n.Data != "html" && n.Data != "body" && n.Parent != nil && n.Parent.Data != "body" {
			n = n.Parent
		}
		parts[n] = true
	}
	return func(n *html.Node) bool {
		for ; len(parts) > 0 && n != nil; n = n.Parent {
			if parts[n] {
				return true
			}
		}
		return false
	}
}

// clientBinding finds attributes of frameworks that fill in {{ name }} inside the
// page. React and pages built on a server never do.
func clientBinding(n *html.Node) bool {
	return clientBindingName(n, "v-", ":", "@", "ng-", "data-ng-", "data-bind")
}

func clientBindingName(n *html.Node, prefixes ...string) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool {
			return strings.HasPrefix(a.Key, p) && (p == "data-bind") == (a.Key == p)
		})
	})
}

// splitTrailingBrandSuffixParts splits a single trailing spaced-delimiter brand
// suffix (such as " | Example-Co" or " - Acme") while keeping internal hyphens,
// guide phrases, and trailing years ("2024 – 2026") intact.
func splitTrailingBrandSuffixParts(title string) (string, string, bool) {
	indices := spacedBrandDelimiterPattern.FindAllStringIndex(title, -1)
	if len(indices) == 0 {
		return title, "", false
	}
	last := indices[len(indices)-1]
	prefix := strings.TrimSpace(title[:last[0]])
	suffix := strings.TrimSpace(title[last[1]:])
	// Do not strip if the suffix is empty, too long to be a brand name, is an
	// actual year-and-guide phrase ("- 2024 Guide"), or is a trailing 4-digit year ("– 2026").
	if prefix == "" || suffix == "" || len(suffix) > 40 ||
		yearGuidePhrasePattern.MatchString(suffix) ||
		pureYearPattern.MatchString(suffix) {
		return title, "", false
	}
	return prefix, suffix, true
}

// matchStaleYearSuffix inspects candidate for a trailing guide/freshness year.
// recognizedYear is true whenever candidate ends in a recognized year or year-range
// suffix (whether current or stale), so a current-year suffix like "Updated for 2026"
// is not mistakenly stripped as a brand suffix on fallback.
func matchStaleYearSuffix(candidate string, referenceYear int) (year int, matched string, stale bool, recognizedYear bool) {
	// Never flag a trailing year range whose end year is still current (e.g. "2024 - 2026").
	if sub := trailingYearRangePattern.FindStringSubmatch(candidate); len(sub) > 1 {
		if endYear, err := strconv.Atoi(sub[1]); err == nil && endYear >= referenceYear {
			return 0, "", false, true
		}
	}

	var yearStr string
	if sub := explicitGuideYearSuffixPattern.FindStringSubmatch(candidate); len(sub) > 0 {
		matched = strings.TrimSpace(sub[0])
		if sub[1] != "" {
			yearStr = sub[1]
		} else {
			yearStr = sub[2]
		}
	} else if evergreenGuideSignalPattern.MatchString(candidate) {
		if sub := evergreenInForYearSuffixPattern.FindStringSubmatch(candidate); len(sub) > 0 {
			matched = strings.TrimSpace(sub[0])
			yearStr = sub[1]
		}
	}

	if yearStr == "" {
		return 0, "", false, false
	}
	parsed, err := strconv.Atoi(yearStr)
	if err != nil || parsed < 2000 {
		return 0, "", false, false
	}
	if parsed >= referenceYear {
		return parsed, matched, false, true
	}
	return parsed, matched, true, true
}

func detectStaleGuideYearInTitle(title string, referenceYear int) (int, string, bool) {
	if referenceYear <= 2000 {
		return 0, "", false
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return 0, "", false
	}

	// Evaluate the full title first so unbranded titles with spaced dashes
	// (such as "Recruiting – Playbook in 2024") behave identically to branded ones,
	// and a current-year suffix ("Updated for 2026") is never stripped as a brand.
	if year, matched, stale, recognized := matchStaleYearSuffix(trimmed, referenceYear); recognized {
		return year, matched, stale
	}

	if prefix, _, stripped := splitTrailingBrandSuffixParts(trimmed); stripped {
		year, matched, stale, _ := matchStaleYearSuffix(prefix, referenceYear)
		return year, matched, stale
	}
	return 0, "", false
}

func isDefaultText(raw string) bool {
	switch comparableText(raw) {
	case "your custom text here", "add your heading text here", "your title here", "lorem ipsum dolor sit amet":
		return true
	}
	return false
}
