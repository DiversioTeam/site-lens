package extract

import (
	"regexp"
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

	// Documentation/tutorial context words that indicate a single template token
	// is likely being discussed intentionally rather than leaked by a CMS bug.
	templateDocsContextPattern = regexp.MustCompile(
		`(?i)\b(?:mustache|handlebars|liquid|jinja|twig|yoast|aioseo|rank\s*math|templates?|variables?|placeholders?|syntax|shortcodes?)\b`,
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

	// Trailing spaced brand-name delimiter (" | Brand", " - Brand", " – Brand").
	// Deliberately requires spaces around the delimiter so hyphenated brands ("Example-Co")
	// and year ranges ("2024-2026") are not split mid-token.
	spacedBrandDelimiterPattern = regexp.MustCompile(`\s+[|–-]\s+`)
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

func isLikelyIntentionalTemplateDocExample(raw string, matches []string) bool {
	// Multi-token strings (e.g. "%%title%% %%page%% | %%sitename%%" or "Topic %%sep%% %%sitename%%")
	// are almost always broken CMS template rendering, even if the page mentions templates.
	if len(matches) != 1 {
		return false
	}
	trimmed := strings.TrimSpace(raw)
	// A bare token (or token + brand delimiter) is a leak, not a doc sentence.
	withoutToken := strings.TrimSpace(templateVariablePattern.ReplaceAllString(trimmed, ""))
	withoutToken = strings.Trim(withoutToken, " |-–:")
	if len(withoutToken) < 12 {
		return false
	}
	return templateDocsContextPattern.MatchString(trimmed)
}

func detectTemplateVariableLeaks(page IssuePage) ([]string, []string) {
	candidates := []struct {
		field  string
		values []string
	}{
		{field: "title", values: []string{page.Title}},
		{field: "meta_description", values: []string{page.MetaDescription}},
		{field: "h1", values: []string{page.H1}},
		{field: "og:title", values: collectMetaValuesIgnoreCase(page.OGTags, "og:title")},
		{field: "og:description", values: collectMetaValuesIgnoreCase(page.OGTags, "og:description")},
		{field: "twitter:title", values: collectMetaValuesIgnoreCase(page.TwitterTags, "twitter:title")},
		{field: "twitter:description", values: collectMetaValuesIgnoreCase(page.TwitterTags, "twitter:description")},
	}

	var fields []string
	var tokens []string
	seenToken := make(map[string]struct{})

	for _, c := range candidates {
		fieldMatched := false
		for _, raw := range c.values {
			matches := templateVariablePattern.FindAllString(raw, -1)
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

// stripTrailingBrandSuffix removes a single trailing spaced-delimiter brand
// suffix (such as " | Example-Co" or " - Acme") while keeping internal hyphens
// and year ranges ("2024-2026") intact.
func stripTrailingBrandSuffix(title string) string {
	indices := spacedBrandDelimiterPattern.FindAllStringIndex(title, -1)
	if len(indices) == 0 {
		return title
	}
	last := indices[len(indices)-1]
	prefix := strings.TrimSpace(title[:last[0]])
	suffix := strings.TrimSpace(title[last[1]:])
	// Do not strip if the suffix itself looks like a guide phrase (e.g. "- 2024 Guide")
	// or is empty/too long to be a brand name.
	if prefix == "" || suffix == "" || len(suffix) > 40 || strings.Contains(strings.ToLower(suffix), "guide") {
		return title
	}
	return prefix
}

func detectStaleGuideYearInTitle(title string, referenceYear int) (int, string, bool) {
	if referenceYear <= 2000 {
		return 0, "", false
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return 0, "", false
	}

	core := stripTrailingBrandSuffix(trimmed)

	var yearStr, matched string
	if sub := explicitGuideYearSuffixPattern.FindStringSubmatch(core); len(sub) > 0 {
		matched = strings.TrimSpace(sub[0])
		if sub[1] != "" {
			yearStr = sub[1]
		} else {
			yearStr = sub[2]
		}
	} else if evergreenGuideSignalPattern.MatchString(core) {
		if sub := evergreenInForYearSuffixPattern.FindStringSubmatch(core); len(sub) > 0 {
			matched = strings.TrimSpace(sub[0])
			yearStr = sub[1]
		}
	}

	if yearStr == "" {
		return 0, "", false
	}
	year, err := strconv.Atoi(yearStr)
	if err != nil || year < 2000 || year >= referenceYear {
		return 0, "", false
	}
	return year, matched, true
}
