package extract

import (
	"regexp"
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

	// Matches trailing outdated guide/freshness year suffixes in titles before an
	// optional brand suffix ("| Brand" or "- Brand"), such as:
	//   "Recruiting Strategy (2024 Guide) | Example"
	//   "Sourcing Playbook in 2024 | Example"
	//   "Onboarding Checklist for 2023"
	// Deliberately avoids flagging historical events or legislation mid-title.
	staleGuideYearSuffixPattern = regexp.MustCompile(
		`(?i)(?:\(\s*(20\d{2})\s+guide\s*\)|[-–:|]\s*(20\d{2})\s+guide|\b(?:in|for)\s+(20\d{2}))\s*(?:[|–-]\s*[^|–-]{1,40})?$`,
	)
)

const maxTemplateLeakExamples = 5

func detectTemplateVariableLeaks(page IssuePage) ([]string, []string) {
	candidates := []struct {
		field  string
		values []string
	}{
		{field: "title", values: []string{page.Title}},
		{field: "meta_description", values: []string{page.MetaDescription}},
		{field: "h1", values: []string{page.H1}},
		{field: "og:title", values: page.OGTags["og:title"]},
		{field: "og:description", values: page.OGTags["og:description"]},
		{field: "twitter:title", values: page.TwitterTags["twitter:title"]},
		{field: "twitter:description", values: page.TwitterTags["twitter:description"]},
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

func detectStaleGuideYearInTitle(title string, referenceYear int) (int, string, bool) {
	if referenceYear <= 2000 {
		return 0, "", false
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return 0, "", false
	}
	submatches := staleGuideYearSuffixPattern.FindStringSubmatch(trimmed)
	if len(submatches) == 0 {
		return 0, "", false
	}
	yearStr := ""
	for _, group := range submatches[1:] {
		if group != "" {
			yearStr = group
			break
		}
	}
	year, err := strconv.Atoi(yearStr)
	if err != nil || year < 2000 || year >= referenceYear {
		return 0, "", false
	}
	return year, strings.TrimSpace(submatches[0]), true
}
