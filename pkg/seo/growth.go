package seo

import (
	"errors"
	"net/url"
	"strings"
)

// GrowthLimits caps newly discovered URL families after scope, filters and
// deduplication. Zero limits leave the corresponding checks disabled.
type GrowthLimits struct {
	MaxSessionPaths  int              `json:"max_session_paths,omitempty"`
	MaxQueryVariants int              `json:"max_query_variants,omitempty"`
	QueryParameters  []string         `json:"query_parameters,omitempty"`
	MaxCalendarPages int              `json:"max_calendar_pages,omitempty"`
	Templates        []GrowthTemplate `json:"templates,omitempty"`
}

// GrowthTemplate matches a full path. A star represents one nonempty path
// segment. A more literal template overrides a less specific one.
type GrowthTemplate struct {
	Path    string `json:"path"`
	MaxURLs int    `json:"max_urls"`
}

func (g GrowthLimits) Validate() error {
	if g.MaxSessionPaths < 0 || g.MaxQueryVariants < 0 || g.MaxCalendarPages < 0 || len(g.QueryParameters) > 64 || len(g.Templates) > 64 ||
		len(g.QueryParameters) > 0 && g.MaxQueryVariants == 0 {
		return errors.New("crawl.growth requires nonnegative limits, up to 64 templates or parameters and a query limit when naming parameters")
	}
	params := map[string]bool{}
	for _, key := range g.QueryParameters {
		if key == "" || len(key) > 128 || strings.ContainsAny(key, " \t\r\n#&;=?") || params[key] {
			return errors.New("crawl.growth requires unique, nonempty query parameter names")
		}
		params[key] = true
	}
	paths := map[string]bool{}
	for _, rule := range g.Templates {
		raw := rule.Path
		u, err := url.ParseRequestURI(raw)
		if err != nil || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || len(raw) > 2048 ||
			u.Path != raw || strings.ContainsAny(raw, "\\ ?#\r\n\t") || paths[raw] || rule.MaxURLs <= 0 {
			return errors.New("crawl.growth requires unique absolute path templates and positive max_urls")
		}
		for _, segment := range strings.Split(raw, "/") {
			if segment == "." || segment == ".." || strings.Contains(segment, "*") && segment != "*" {
				return errors.New("crawl.growth accepts only literal path segments or a single star per segment")
			}
		}
		paths[raw] = true
	}
	return nil
}
