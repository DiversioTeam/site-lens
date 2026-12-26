package extract

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// RobotsDirectives retains the normalized token that establishes each
// restriction. Empty fields indicate that no restriction was seen in the
// supplied source. Callers track whether that source was available.
type RobotsDirectives struct {
	NoIndex   string
	NoSnippet string
}

var (
	directiveColon = regexp.MustCompile(`\s*:\s*`)
	// Keep a date together, including the optional comma after a weekday.
	directiveTokens = regexp.MustCompile(`(?i)(?:[^,;:\s]+:)?unavailable_after:(?:(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*,\s*)?(?:[a-z]+\s+\d{1,2},\s*\d{4})?[^,;]*|[^,;\s]+`)
)

// A named prefix on an HTTP field applies to its remaining tokens. A later
// field starts with fresh scope. Never treat a parameter such as the "none"
// in max-image-preview as a standalone indexing instruction.
func eachDirective(agent, value string, emit func(string, string)) {
	if strings.Contains(value, ":") {
		value = directiveColon.ReplaceAllString(value, ":")
	}
	for _, token := range directiveTokens.FindAllString(value, -1) {
		if key, rest, ok := strings.Cut(token, ":"); ok {
			switch strings.ToLower(key) {
			case "max-snippet", "max-image-preview", "max-video-preview", "unavailable_after", "ai-training", "ai-grounding":
			default:
				agent = strings.ToLower(key)
				token = rest
			}
		}
		if token != "" {
			emit(agent, strings.TrimSpace(token))
		}
	}
}

func (d *RobotsDirectives) add(value string) {
	eachDirective("robots", value, func(agent, directive string) {
		if agent != "robots" {
			return
		}
		switch token := strings.ToLower(directive); token {
		case "noindex", "none":
			d.NoIndex = token
		case "nosnippet", "max-snippet:0":
			d.NoSnippet = token
		}
	})
}

// ParseRobotsDirectives evaluates generic directives only.
func ParseRobotsDirectives(values ...string) RobotsDirectives {
	var d RobotsDirectives
	for _, value := range values {
		d.add(value)
	}
	return d
}

// RobotsMetaDirectives accounts for repeated generic tags, with the old
// scalar for snapshots that predate the full tag list.
func RobotsMetaDirectives(first string, tags []seo.MetaTag) RobotsDirectives {
	var d RobotsDirectives
	found := false
	for _, tag := range tags {
		if strings.EqualFold(strings.TrimSpace(tag.Name), "robots") {
			d.add(tag.Content)
			found = true
		}
	}
	if !found {
		d.add(first)
	}
	return d
}

func robotsEvidence(meta, header string) string {
	if meta == "" {
		return "x_robots_tag=" + header
	}
	if header == "" {
		return "robots_meta=" + meta
	}
	return "robots_meta=" + meta + " x_robots_tag=" + header
}

// DirectiveSources keeps the location of each declaration. Source positions
// are one-based within meta_tags_json or the final response's header list.
func DirectiveSources(first string, tags []seo.MetaTag, headers []string) []seo.DirectiveSource {
	var out []seo.DirectiveSource
	add := func(source string, position int, agent, value string) {
		eachDirective(agent, value, func(scope, token string) {
			d := seo.DirectiveSource{Source: source, Position: position, Agent: scope, Value: normalize.Redact(token)}
			key, arg, _ := strings.Cut(token, ":")
			switch strings.ToLower(key) {
			case "unavailable_after":
				if _, ok := parseDirectiveDate(arg); !ok {
					d.Error = "invalid_date"
				}
			case "max-snippet":
				if n, err := strconv.Atoi(arg); err != nil || n < -1 {
					d.Error = "invalid_limit"
				}
			case "ai-training", "ai-grounding":
				v := strings.ToLower(arg)
				if v != "allow" && v != "disallow" && !(strings.EqualFold(key, "ai-grounding") && v == "disallowextended") {
					d.Error = "invalid_preference"
				}
			}
			out = append(out, d)
		})
	}
	generic := false
	for i, tag := range tags {
		name := strings.ToLower(strings.TrimSpace(tag.Name))
		switch name {
		case "robots":
			generic = true
		case "googlebot", "googlebot-news", "bingbot":
		default:
			continue
		}
		add("meta", i+1, name, tag.Content)
	}
	if !generic && first != "" {
		add("legacy", 1, "robots", first)
	}
	for i, field := range headers {
		add("x-robots-tag", i+1, "robots", field)
	}
	return out
}

// Parse dates in UTC unless an offset is explicit. Avoid machine-local time
// and time.Parse's silent zero-offset fallback for unknown abbreviations.
func parseDirectiveDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := http.ParseTime(s); err == nil {
		return t.UTC(), true
	}
	// The RFC 822 US time zones have defined offsets. Leave other
	// abbreviations unknown instead of guessing from the host timezone.
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		offsets := map[string]string{
			"UTC": "+0000", "GMT": "+0000", "EST": "-0500", "EDT": "-0400",
			"CST": "-0600", "CDT": "-0500", "MST": "-0700", "MDT": "-0600",
			"PST": "-0800", "PDT": "-0700",
		}
		if offset, ok := offsets[s[i+1:]]; ok {
			s = s[:i+1] + offset
		}
	}
	for _, layout := range []string{time.RFC3339, time.DateTime, time.DateOnly, "2006-01-02T15:04", "2006-01-02T15:04:05",
		"January 2, 2006 15:04:05 -0700", "Jan 2, 2006 15:04:05 -0700", "January 2, 2006", "Jan 2, 2006", time.RFC1123Z, time.RFC822Z, "02 Jan 2006 15:04:05 -0700", "02 Jan 2006 15:04 -0700", "Mon, 02 Jan 2006 15:04 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// ExpiredSource identifies the generic instruction in effect at capture.
func ExpiredSource(d seo.IndexingDecision) string {
	if d.ExpiresAt == "" || d.Index != "restricted" {
		return ""
	}
	at, _ := parseDirectiveDate(d.AsOf)
	for _, src := range d.Directives {
		key, arg, _ := strings.Cut(src.Value, ":")
		if src.Agent == "robots" && strings.EqualFold(key, "unavailable_after") {
			if deadline, ok := parseDirectiveDate(arg); ok && !at.Before(deadline) {
				return src.Source
			}
		}
	}
	return ""
}

func stricterPreference(current, value string) string {
	if current == "disallow" || value == "disallow" {
		return "disallow"
	}
	if current == "disallowextended" || value == "disallowextended" {
		return "disallowextended"
	}
	return value
}

// ResolveIndexing evaluates generic restrictions and the explicit product
// scopes. It never infers provider-selected indexing from a successful crawl.
// A positive restriction is useful even on legacy runs missing header evidence.
func ResolveIndexing(d *seo.IndexingDecision, complete bool) {
	at, _ := parseDirectiveDate(d.AsOf)
	if !at.IsZero() {
		d.AsOf = at.Format(time.RFC3339)
	}
	generic := resolveProduct(*d, "robots", at, complete)
	d.Index, d.Preview, d.MaxSnippet, d.ExpiresAt = generic.Index, generic.Preview, generic.MaxSnippet, generic.ExpiresAt
	d.Products = nil
	for _, agent := range []string{"googlebot", "googlebot-news", "bingbot"} {
		d.Products = append(d.Products, resolveProduct(*d, agent, at, complete))
	}
}

func resolveProduct(d seo.IndexingDecision, agent string, at time.Time, complete bool) seo.ProductDecision {
	p := seo.ProductDecision{Product: agent, Index: "unknown", Preview: "unknown"}
	if d.Crawl != "fetched" {
		return p
	}
	if complete {
		p.Index, p.Preview = "unrestricted", "unrestricted"
	}
	for _, x := range d.Exclusions {
		if x.End > x.Start && (agent == "bingbot" || x.Element == "span" || x.Element == "div" || x.Element == "section") {
			p.Preview = "partial"
			break
		}
	}
	var expires time.Time
	for _, source := range d.Directives {
		if source.Error != "" || (source.Agent != "robots" && source.Agent != agent && !(agent == "googlebot-news" && source.Agent == "googlebot")) {
			continue
		}
		key, arg, _ := strings.Cut(source.Value, ":")
		switch strings.ToLower(key) {
		case "none", "noindex":
			p.Index = "restricted"
		case "nosnippet":
			p.MaxSnippet = new(0)
		case "max-snippet":
			n, err := strconv.Atoi(arg)
			if err == nil && n >= 0 && (p.MaxSnippet == nil || n < *p.MaxSnippet) {
				p.MaxSnippet = &n
			}
		case "unavailable_after":
			if agent != "bingbot" {
				t, ok := parseDirectiveDate(arg)
				if ok && (expires.IsZero() || t.Before(expires)) {
					expires = t
				}
			}
		case "noarchive":
			if agent == "bingbot" {
				p.NoArchive = true
			}
		case "nocache":
			if agent == "bingbot" {
				p.NoCache = true
			}
		case "ai-training":
			if agent == "bingbot" {
				p.AITraining = stricterPreference(p.AITraining, strings.ToLower(arg))
			}
		case "ai-grounding":
			if agent == "bingbot" {
				p.AIGrounding = stricterPreference(p.AIGrounding, strings.ToLower(arg))
			}
		}
	}
	if !expires.IsZero() {
		p.ExpiresAt = expires.Format(time.RFC3339)
		if at.IsZero() && p.Index != "restricted" {
			p.Index = "unknown"
		} else if !at.Before(expires) {
			p.Index = "restricted"
		}
	}
	if p.MaxSnippet != nil {
		p.Preview = "limited"
		if *p.MaxSnippet == 0 {
			p.Preview = "restricted"
		}
	}
	return p
}
