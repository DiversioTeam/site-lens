package crawl

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	sessionLimit  = "session_limit"
	queryLimit    = "query_family_limit"
	calendarLimit = "calendar_limit"
	templateLimit = "template_limit"
)

func growthSkipped(reason string) bool {
	return reason == sessionLimit || reason == queryLimit || reason == calendarLimit || reason == templateLimit
}

var sessionParameter = regexp.MustCompile(`(?i);(jsessionid|phpsessid|sessionid|sid)=[^/;]*`)

type growthTemplate struct {
	seo.GrowthTemplate
	segments []string
	literals int
}

// The scheduler mutex covers admission, counting and URL identity together.
// Counter keys stay in memory. Restore rebuilds them from the exact admitted
// identities, excluding explicitly requested pages and owner inventory.
type growthTracker struct {
	limits    seo.GrowthLimits
	templates []growthTemplate
	counts    map[string]int
	owners    map[string]bool
}

func newGrowthTracker(g seo.GrowthLimits) *growthTracker {
	if g.MaxSessionPaths == 0 && g.MaxQueryVariants == 0 && g.MaxCalendarPages == 0 && len(g.Templates) == 0 {
		return nil
	}
	tracker := &growthTracker{limits: g, counts: make(map[string]int), owners: make(map[string]bool)}
	for _, rule := range g.Templates {
		segments := strings.Split(rule.Path, "/")
		tracker.templates = append(tracker.templates, growthTemplate{rule, segments, len(segments) - strings.Count(rule.Path, "*")})
	}
	slices.SortStableFunc(tracker.templates, func(a, b growthTemplate) int { return b.literals - a.literals })
	return tracker
}

// A literal slash is a boundary, an escaped slash is part of one segment.
func (g *growthTracker) matchTemplate(path string) *growthTemplate {
	if len(g.templates) == 0 {
		return nil
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		segments[i], _ = url.PathUnescape(seg)
	}
next:
	for i, t := range g.templates {
		if len(t.segments) != len(segments) {
			continue
		}
		for j, part := range t.segments {
			if part == "*" && segments[j] != "" {
				continue
			}
			if part != segments[j] {
				continue next
			}
		}
		return &g.templates[i]
	}
	return nil
}

// Keep other parameters as dimensions. For example, grouping only "color"
// preserves distinct caps for each ?category= value on the same path.
func queryBucket(q url.Values, facets []string) string {
	changed := false
	group := url.Values{}
	for key, values := range q {
		if len(facets) == 0 || slices.Contains(facets, key) {
			group.Set(key, "")
			changed = true
		} else {
			group[key] = values
		}
	}
	if !changed {
		return ""
	}
	return group.Encode()
}

func calendarShape(raw string) string {
	var layout string
	switch len(raw) {
	case len("2006-01"):
		layout = "2006-01"
	case len("2006-01-02"):
		layout = "2006-01-02"
	default:
		return ""
	}
	if _, err := time.Parse(layout, raw); err != nil {
		return ""
	}
	return layout
}

// Bound only complete, valid year/month or year/month/day suffixes and
// explicit date parameters. Isolated numbers, IDs and dated article slugs
// must not absorb one another's budgets.
func calendarBucket(path string, q url.Values) string {
	suffix := ""
	if strings.HasSuffix(path, "/") {
		suffix = "/"
	}
	p := strings.TrimSuffix(path, "/")
	for n := 1; n <= 3 && p != ""; n++ {
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			break
		}
		part := strings.TrimSuffix(path[i+1:], "/")
		if n == 1 || !strings.Contains(part, "-") {
			if shape := calendarShape(strings.ReplaceAll(part, "/", "-")); shape != "" {
				return "path:" + p[:i] + ":" + shape + ":" + strconv.Itoa(n) + suffix + "?" + q.Encode()
			}
		}
		p = p[:i]
	}
	for _, key := range []string{"date", "month"} {
		if len(q[key]) == 1 {
			if shape := calendarShape(q.Get(key)); shape != "" {
				return "query:" + path + ":" + shape + "?" + queryBucket(q, []string{key})
			}
		}
	}
	if len(q["year"]) != 1 || len(q["month"]) != 1 || q.Has("day") && len(q["day"]) != 1 {
		return ""
	}
	keys := []string{"year", "month"}
	date := q.Get("year") + "-" + q.Get("month")
	if q.Has("day") {
		keys = append(keys, "day")
		date += "-" + q.Get("day")
	}
	if shape := calendarShape(date); shape != "" {
		return "query:" + path + ":" + shape + "?" + queryBucket(q, keys)
	}
	return ""
}

// admit charges all matching limits together or none. A denial cannot
// consume a slot in another family. The most specific reason is reported.
func (g *growthTracker) admit(key string, owner bool) string {
	if owner {
		g.owners[key] = true
		return ""
	}
	return g.adjust(key, 1)
}

func (g *growthTracker) adjust(key string, delta int) string {
	u, err := url.Parse(key)
	if err != nil {
		return "scope"
	}
	path, origin := u.EscapedPath(), u.Scheme+"://"+u.Host+"\x00"
	var buckets [4]string
	if g.limits.MaxSessionPaths > 0 && sessionParameter.MatchString(path) {
		buckets[3] = "session:" + origin + sessionParameter.ReplaceAllString(path, ";session")
		if delta > 0 && g.counts[buckets[3]] >= g.limits.MaxSessionPaths {
			return sessionLimit
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err == nil && g.limits.MaxCalendarPages > 0 {
		if family := calendarBucket(path, q); family != "" {
			buckets[0] = "date:" + origin + family
			if delta > 0 && g.counts[buckets[0]] >= g.limits.MaxCalendarPages {
				return calendarLimit
			}
		}
	}
	if err == nil && g.limits.MaxQueryVariants > 0 && len(q) > 0 {
		if family := queryBucket(q, g.limits.QueryParameters); family != "" {
			buckets[1] = "query:" + origin + path + "?" + family
			if delta > 0 && g.counts[buckets[1]] >= g.limits.MaxQueryVariants {
				return queryLimit
			}
		}
	}
	if rule := g.matchTemplate(path); rule != nil {
		buckets[2] = "template:" + origin + rule.Path
		if delta > 0 && g.counts[buckets[2]] >= rule.MaxURLs {
			return templateLimit
		}
	}
	for _, bucket := range buckets {
		if bucket != "" {
			g.counts[bucket] += delta
		}
	}
	return ""
}

func (g *growthTracker) replay(state *ResumeState) bool {
	if g == nil {
		return len(state.OwnerSeeds) == 0
	}
	for _, key := range state.OwnerSeeds {
		g.owners[key] = true
	}
	owners := 0
	for _, key := range state.Seen {
		if g.owners[key] {
			owners++
			continue
		}
		if g.admit(key, false) != "" {
			return false
		}
	}
	return owners == len(state.OwnerSeeds)
}
