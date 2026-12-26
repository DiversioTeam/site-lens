package extract

import (
	"net/url"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ExactContentKey uses the complete body, even when the saved excerpt is short.
// Similar wording alone cannot establish that two addresses are interchangeable.
func ExactContentKey(hash string) string { return comparableContentHash(hash) }

func pageAliases(pages []IssuePage) ([]IssuePage, map[string][]IssuePage, map[string]bool) {
	var logical []IssuePage
	aliases := map[string][]IssuePage{}
	extra := map[string]bool{}
	first := map[string]string{}
	for _, p := range pages {
		key := ExactContentKey(p.TextHash)
		if key != "" {
			if first[key] == "" {
				first[key] = p.URL
			} else {
				extra[p.URL] = true
			}
			aliases[first[key]] = append(aliases[first[key]], p)
		}
		if !extra[p.URL] {
			logical = append(logical, p)
		}
	}
	for _, group := range aliases {
		for _, p := range group {
			aliases[p.URL] = group
		}
	}
	return logical, aliases, extra
}

func directoryAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	for _, file := range []string{"index.html", "index.htm", "index.php", "default.htm", "default.html", "default.aspx"} {
		if strings.HasSuffix(u.EscapedPath(), "/"+file) {
			u.Path = strings.TrimSuffix(u.Path, file)
			u.RawPath = strings.TrimSuffix(u.RawPath, file)
			break
		}
	}
	return u.String()
}

func joinedAddresses(group []IssuePage) bool {
	addresses := map[string]bool{}
	for _, p := range group {
		addresses[directoryAddress(p.URL)] = true
	}
	for _, p := range group {
		if target, err := normalize.Normalize(p.CanonicalURL); err == nil && addresses[directoryAddress(target)] && directoryAddress(target) != directoryAddress(p.URL) {
			delete(addresses, directoryAddress(p.URL))
		}
	}
	return len(addresses) <= 1
}

// PageKey falls back to the address when there is no exact body evidence.
func PageKey(address, hash string) string {
	if key := ExactContentKey(hash); key != "" {
		return "text:" + key
	}
	return address
}

// IssueCounts keeps the highest severity observed per check and distinct
// page. The caller retains all address-level rows for storage and examples.
type IssueCounts struct {
	Total      int
	Severity   map[seo.IssueSeverity]int
	Category   map[seo.IssueCategory]int
	Code, Info map[string]int
}

func CountIssues(issues []seo.DetectedIssue, identity map[string]string) IssueCounts {
	totals := IssueCounts{Severity: map[seo.IssueSeverity]int{seo.IssueError: 0, seo.IssueWarning: 0, seo.IssueInfo: 0}, Category: map[seo.IssueCategory]int{}, Code: map[string]int{}, Info: map[string]int{}}
	type subject struct{ code, key string }
	seen := map[subject]seo.IssueSeverity{}
	for _, i := range issues {
		key := identity[i.URL]
		if key == "" {
			key = i.URL
		}
		id := subject{i.Code, key}
		if previous, ok := seen[id]; ok {
			if previous == seo.IssueError || i.Severity == seo.IssueInfo || previous == i.Severity {
				continue
			}
			totals.Severity[previous]--
			if previous == seo.IssueInfo {
				totals.Info[i.Code]--
			}
		} else {
			totals.Total++
			totals.Code[i.Code]++
			totals.Category[i.Category]++
		}
		seen[id] = i.Severity
		totals.Severity[i.Severity]++
		if i.Severity == seo.IssueInfo {
			totals.Info[i.Code]++
		}
	}
	return totals
}
