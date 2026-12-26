package extract

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var (
	// Matches CMS/SEO template placeholders that should never render in public HTML:
	// - Yoast / WordPress: %%title%%, %%sitename%%, %%sep%%, %%page%%, %%excerpt%%
	// - Mustache / Handlebars / Liquid: {{title}}, {{ page.title }}
	// - AIOSEO / RankMath named tokens: %title%, %sitename%, %post_title%, %site_title%
	templateVariablePattern = regexp.MustCompile(
		`(?i)(?:%%[a-z0-9_]+%%|\{\{\s*[a-z_][a-z0-9_.]*\s*\}\}|%(?:title|sitename|site_title|post_title|page|sep|excerpt|tagline|currentyear)%)`,
	)

	// Unambiguous template-engine / SEO-plugin names that clearly indicate
	// technical documentation when paired with a single token in prose.
	// Deliberately omits everyday English nouns like "liquid" or "twig".
	unambiguousTemplateEnginePattern = regexp.MustCompile(
		`(?i)\b(?:mustache|handlebars|jinja|yoast|aioseo|rank\s*math)\b`,
	)

	// Explicit documentation/teaching cues around template syntax.
	templateDocCuePattern = regexp.MustCompile(
		`(?i)\b(?:templates?|variables?|placeholders?|syntax|shortcodes?)\b`,
	)

	// Strict syntax-teaching cue required on a prefix segment before the token segment,
	// so product categories like "Liquid Soap" or "Resume Templates" cannot exempt leaks.
	templatePrefixSyntaxCuePattern = regexp.MustCompile(
		`(?i)\b(?:syntax|variables?|placeholders?|shortcodes?)\b`,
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
	trimmed := strings.TrimSpace(raw)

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

// LeaksTemplate checks the title and the description alone.
func LeaksTemplate(title, description string) bool {
	fields, _ := detectTemplateVariableLeaks(IssuePage{Title: title, MetaDescription: description})
	return len(fields) > 0
}

func detectTemplateVariableLeaks(page IssuePage) ([]string, []string) {
	type candidate struct {
		field  string
		values []string
	}
	candidates := []candidate{
		{field: "title", values: []string{page.Title}},
		{field: "meta_description", values: []string{page.MetaDescription}},
		{field: "h1", values: []string{page.H1}},
		{field: "heading", values: append(slices.Clone(page.H2), page.H3...)},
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
	client := page.Accessibility.ClientTemplate
	// Only a description that is all template is a leak. Others can teach syntax.
	alts := candidate{field: "image_alt"}
	for _, img := range page.Images {
		if (client == nil || !*client) && strings.TrimSpace(img.Alt) != "" && isPlaceholderOnlyText(img.Alt) {
			alts.values = append(alts.values, img.Alt)
		}
	}
	candidates = append(candidates, alts)
	var fields []string
	var tokens []string
	seenToken := make(map[string]struct{})

	for _, c := range candidates {
		fieldMatched := false
		for _, raw := range c.values {
			matches := templateVariablePattern.FindAllString(raw, -1)
			if client != nil && *client && (c.field == "heading" || c.field == "h1") {
				matches = slices.DeleteFunc(matches, func(m string) bool { return !strings.HasPrefix(m, "%") })
			}
			if c.field != "heading" && isDefaultText(raw) {
				matches = []string{cleanText(raw)}
			}
			if len(matches) == 0 {
				continue
			}
			if isLikelyIntentionalTemplateDocExample(raw, matches) {
				continue
			}
			fieldMatched = true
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
		if fieldMatched {
			fields = append(fields, c.field)
		}
	}

	return fields, tokens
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
