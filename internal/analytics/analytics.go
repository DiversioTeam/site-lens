// Package analytics provides provider-agnostic contracts, AI/LLM referral
// classification, JSON snapshot ingestion, and longitudinal trend aggregation
// for search-console and web-analytics data (such as GSC and GA4).
//
// Design boundary:
//   - No direct SQLite imports; callers persist returned seo.AnalyticsSnapshot
//     values via internal/storage.
//   - No hardcoded company domains, credentials, or property IDs.
//   - Live API clients implement GSCProvider / GA4Provider behind explicit
//     context-aware interfaces so offline imports and tests need zero secrets.
package analytics

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// DateRange defines an inclusive reporting window in YYYY-MM-DD format.
type DateRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// GSCProvider defines the read-only Search Console ingestion contract.
// Implementations query Google Search Console searchAnalytics (clicks,
// impressions, CTR, position) and external link totals for a configured property.
type GSCProvider interface {
	FetchGSCSnapshot(ctx context.Context, property string, window DateRange) (seo.AnalyticsSnapshot, error)
}

// GA4Provider defines the read-only GA4 ingestion contract.
// Implementations query Google Analytics Data API (views, sessions, active
// users, key events, plus sessionSource/landingPage breakdowns classified via
// ClassifyAIReferrer).
type GA4Provider interface {
	FetchGA4Snapshot(ctx context.Context, propertyID string, window DateRange) (seo.AnalyticsSnapshot, error)
}

// DefaultAIReferrerHosts maps normalized referrer host substrings to canonical
// AI answer-engine names. Callers may extend or override this map via config.
var DefaultAIReferrerHosts = map[string]string{
	"chatgpt.com":           "ChatGPT",
	"chat.openai.com":       "ChatGPT",
	"openai.com":            "ChatGPT",
	"perplexity.ai":         "Perplexity",
	"claude.ai":             "Claude",
	"gemini.google.com":     "Gemini",
	"bard.google.com":       "Gemini",
	"copilot.microsoft.com": "Copilot",
	"edgeservices.bing.com": "Copilot",
	"meta.ai":               "Meta AI",
	"chat.deepseek.com":     "DeepSeek",
	"deepseek.com":          "DeepSeek",
	"grok.com":              "Grok",
	"you.com":               "You.com",
	"phind.com":             "Phind",
	"kagi.com":              "Kagi",
}

// ClassifyAIReferrer determines whether a GA4 sessionSource / referrer value
// represents an AI/LLM answer engine. Custom host->label overrides take
// precedence over DefaultAIReferrerHosts.
func ClassifyAIReferrer(rawSource string, customHosts map[string]string) (engine string, ok bool) {
	source := normalizeReferrerHost(rawSource)
	if source == "" {
		return "", false
	}

	if label, matched := matchHostMap(source, customHosts); matched {
		return label, true
	}
	if label, matched := matchHostMap(source, DefaultAIReferrerHosts); matched {
		return label, true
	}
	return "", false
}

func normalizeReferrerHost(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			raw = u.Hostname()
		}
	}
	// Strip optional path or port fragments if a caller passed "chatgpt.com/c/123".
	if idx := strings.IndexAny(raw, "/:?#"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimPrefix(strings.TrimSpace(raw), "www.")
}

func matchHostMap(host string, hostLabels map[string]string) (string, bool) {
	if len(hostLabels) == 0 {
		return "", false
	}
	// Sort keys for deterministic matching when multiple suffixes could apply.
	keys := make([]string, 0, len(hostLabels))
	for k := range hostLabels {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, pattern := range keys {
		normPattern := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(pattern)), "www.")
		if normPattern == "" {
			continue
		}
		if host == normPattern || strings.HasSuffix(host, "."+normPattern) {
			return hostLabels[pattern], true
		}
	}
	return "", false
}

// ReferrerRow represents one raw analytics row (for example from GA4
// sessionSource + landingPage) to aggregate into AI referral totals.
type ReferrerRow struct {
	Source      string `json:"source"`
	LandingPage string `json:"landing_page"`
	Sessions    int64  `json:"sessions"`
	Users       int64  `json:"users,omitempty"`
	KeyEvents   int64  `json:"key_events,omitempty"`
}

// AggregateAIReferrals classifies raw traffic rows into per-engine and
// per-landing-page AI referral summaries.
func AggregateAIReferrals(rows []ReferrerRow, customHosts map[string]string) (seo.AnalyticsSnapshotMetrics, []seo.AIEngineMetric, []seo.AnalyticsPageMetric) {
	engineMap := make(map[string]*seo.AIEngineMetric)
	pageMap := make(map[string]*seo.AnalyticsPageMetric)
	pageEngineSet := make(map[string]map[string]bool)

	var metrics seo.AnalyticsSnapshotMetrics
	for _, row := range rows {
		engine, isAI := ClassifyAIReferrer(row.Source, customHosts)
		if !isAI {
			continue
		}
		metrics.AIReferralSessions += row.Sessions
		metrics.AIReferralKeyEvents += row.KeyEvents

		em := engineMap[engine]
		if em == nil {
			em = &seo.AIEngineMetric{Engine: engine}
			engineMap[engine] = em
		}
		em.Sessions += row.Sessions
		em.Users += row.Users
		em.KeyEvents += row.KeyEvents

		pageURL := strings.TrimSpace(row.LandingPage)
		if pageURL != "" {
			pm := pageMap[pageURL]
			if pm == nil {
				pm = &seo.AnalyticsPageMetric{URL: pageURL}
				pageMap[pageURL] = pm
				pageEngineSet[pageURL] = make(map[string]bool)
			}
			pm.AIReferralSessions += row.Sessions
			pm.AIKeyEvents += row.KeyEvents
			pageEngineSet[pageURL][engine] = true
		}
	}

	if metrics.AIReferralSessions > 0 {
		metrics.AIReferralConvRate = float64(metrics.AIReferralKeyEvents) / float64(metrics.AIReferralSessions)
	}
	metrics.AIUniqueLandingURLs = int64(len(pageMap))

	engines := make([]seo.AIEngineMetric, 0, len(engineMap))
	for _, em := range engineMap {
		if em.Sessions > 0 {
			em.ConvRate = float64(em.KeyEvents) / float64(em.Sessions)
		}
		engines = append(engines, *em)
	}
	sort.Slice(engines, func(i, j int) bool {
		if engines[i].Sessions != engines[j].Sessions {
			return engines[i].Sessions > engines[j].Sessions
		}
		return engines[i].Engine < engines[j].Engine
	})

	pages := make([]seo.AnalyticsPageMetric, 0, len(pageMap))
	for urlKey, pm := range pageMap {
		engList := make([]string, 0, len(pageEngineSet[urlKey]))
		for eng := range pageEngineSet[urlKey] {
			engList = append(engList, eng)
		}
		sort.Strings(engList)
		pm.TopAIEngines = engList
		pages = append(pages, *pm)
	}
	sort.Slice(pages, func(i, j int) bool {
		if pages[i].AIReferralSessions != pages[j].AIReferralSessions {
			return pages[i].AIReferralSessions > pages[j].AIReferralSessions
		}
		return pages[i].URL < pages[j].URL
	})

	return metrics, engines, pages
}

// ParseSnapshotJSON decodes and validates a normalized analytics snapshot JSON
// payload (for CLI `analytics import` or external connectors).
func ParseSnapshotJSON(data []byte, fallbackSource seo.AnalyticsSource) (seo.AnalyticsSnapshot, error) {
	// A scoped Google export could otherwise decode as a legacy GSC
	// snapshot with every measurement silently replaced by zero.
	var shape map[string]json.RawMessage
	if json.Unmarshal(data, &shape) == nil && (shape["scope"] != nil || shape["grain"] != nil || shape["rows"] != nil) {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("scoped observations require analytics import-observations")
	}
	var snap seo.AnalyticsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("parse analytics snapshot JSON: %w", err)
	}
	if strings.TrimSpace(string(snap.Source)) == "" {
		snap.Source = fallbackSource
	}
	switch snap.Source {
	case seo.AnalyticsSourceGSC, seo.AnalyticsSourceGA4, seo.AnalyticsSourceAIReferrals, seo.AnalyticsSourceCombined:
	default:
		return seo.AnalyticsSnapshot{}, fmt.Errorf("unsupported analytics source %q (expected gsc, ga4, ai_referrals, or combined)", snap.Source)
	}
	if strings.TrimSpace(snap.PeriodStart) == "" || strings.TrimSpace(snap.PeriodEnd) == "" {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("analytics snapshot requires period_start and period_end (YYYY-MM-DD)")
	}
	start, startErr := time.Parse(time.DateOnly, snap.PeriodStart)
	end, endErr := time.Parse(time.DateOnly, snap.PeriodEnd)
	if startErr != nil || endErr != nil || start.Year() < 1 || end.Year() < 1 || start.After(end) {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("use real dates in YYYY-MM-DD order with period_start on or before period_end")
	}
	m := snap.Metrics
	if min(m.Clicks, m.Impressions, m.ExternalBacklinks, m.ReferringDomains, m.Views, m.Sessions, m.ActiveUsers, m.KeyEvents, m.OrganicSessions, m.OrganicKeyEvents, m.AIReferralSessions, m.AIReferralKeyEvents, m.AIUniqueLandingURLs) < 0 {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("use counts of zero or more in metrics")
	}
	if m.OrganicConvRate < 0 || m.AIReferralConvRate < 0 {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("use rates of zero or more in metrics")
	}
	var given struct {
		Metrics map[string]json.RawMessage
		Pages   []struct {
			Impressions, Sessions *int64
			KeyEvents             *int64 `json:"key_events"`
		} `json:"top_pages"`
	}
	_ = json.Unmarshal(data, &given)
	for i, p := range snap.TopPages {
		var impressions *int64
		if i < len(given.Pages) && given.Pages[i].Impressions != nil {
			impressions = &p.Impressions
		}
		if err := searchRange(&p.Clicks, impressions, nil, &p.AveragePosition); err != nil {
			return seo.AnalyticsSnapshot{}, fmt.Errorf("top_pages entry %d: %w", i+1, err)
		}
		if i < len(given.Pages) && (given.Pages[i].Sessions != nil && p.AIReferralSessions > p.Sessions || given.Pages[i].KeyEvents != nil && p.AIKeyEvents > p.KeyEvents) {
			return seo.AnalyticsSnapshot{}, fmt.Errorf("top_pages entry %d: one channel is larger than the total", i+1)
		}
		if min(p.Clicks, p.Impressions, p.ExternalBacklinks, p.ReferringDomains, p.Views, p.Sessions, p.KeyEvents, p.AIReferralSessions, p.AIKeyEvents) < 0 {
			return seo.AnalyticsSnapshot{}, fmt.Errorf("use counts of zero or more in top_pages entry %d", i+1)
		}
	}
	for i, e := range snap.AIEngines {
		if min(e.Sessions, e.Users, e.KeyEvents) < 0 {
			return seo.AnalyticsSnapshot{}, fmt.Errorf("use counts of zero or more in ai_engines entry %d", i+1)
		}
	}
	snap.Metrics.Measured = nil
	for name, value := range given.Metrics {
		name = strings.ToLower(name)
		if string(value) != "null" && slices.Contains(metricNames, name) && !slices.Contains(snap.Metrics.Measured, name) {
			snap.Metrics.Measured = append(snap.Metrics.Measured, name)
		}
	}
	slices.Sort(snap.Metrics.Measured)
	m = snap.Metrics // A measured 0 counts below.
	var impressions *int64
	if snap.Metrics.Has("impressions") {
		impressions = &m.Impressions
	}
	if err := searchRange(&m.Clicks, impressions, &m.AverageCTR, &m.AveragePosition); err != nil {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("metrics: %w", err)
	}
	if m.Has("sessions") && max(m.OrganicSessions, m.AIReferralSessions) > m.Sessions {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("%d sessions cannot include %d from one channel", m.Sessions, max(m.OrganicSessions, m.AIReferralSessions))
	}
	if m.Has("key_events") && max(m.OrganicKeyEvents, m.AIReferralKeyEvents) > m.KeyEvents {
		return seo.AnalyticsSnapshot{}, fmt.Errorf("%d key events cannot include %d from one channel", m.KeyEvents, max(m.OrganicKeyEvents, m.AIReferralKeyEvents))
	}
	if snap.Metrics.AIReferralSessions > 0 && !m.Has("ai_referral_conversion_rate") && snap.Metrics.AIReferralKeyEvents > 0 {
		snap.Metrics.AIReferralConvRate = float64(snap.Metrics.AIReferralKeyEvents) / float64(snap.Metrics.AIReferralSessions)
	}
	if snap.Metrics.OrganicSessions > 0 && !m.Has("organic_conversion_rate") && snap.Metrics.OrganicKeyEvents > 0 {
		snap.Metrics.OrganicConvRate = float64(snap.Metrics.OrganicKeyEvents) / float64(snap.Metrics.OrganicSessions)
	}
	return snap, nil
}

// LongitudinalSummary aggregates chronological analytics snapshots so reports
// and CLI summaries can show both the latest period and period-over-period
// deltas across the year.
type LongitudinalSummary struct {
	SnapshotCount int                     `json:"snapshot_count"`
	Latest        *seo.AnalyticsSnapshot  `json:"latest,omitempty"`
	Previous      *seo.AnalyticsSnapshot  `json:"previous,omitempty"`
	Deltas        *AnalyticsMetricDeltas  `json:"deltas,omitempty"`
	Timeline      []seo.AnalyticsSnapshot `json:"timeline,omitempty"`
}

// AnalyticsMetricDeltas captures change from previous to latest snapshot. A
// number that one of them lacks has no delta.
type AnalyticsMetricDeltas struct {
	Clicks             *int64 `json:"clicks_delta,omitempty"`
	Impressions        *int64 `json:"impressions_delta,omitempty"`
	ExternalBacklinks  *int64 `json:"external_backlinks_delta,omitempty"`
	Views              *int64 `json:"views_delta,omitempty"`
	KeyEvents          *int64 `json:"key_events_delta,omitempty"`
	AIReferralSessions *int64 `json:"ai_referral_sessions_delta,omitempty"`
	AIReferralEvents   *int64 `json:"ai_referral_key_events_delta,omitempty"`
}

// Line is one line of a summary in words.
type Line struct{ Name, Text string }

// Lines describes only what the latest period measured.
func (s *LongitudinalSummary) Lines() (lines []Line) {
	m := s.Latest.Metrics
	add := func(name string, parts ...string) {
		if parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" }); len(parts) > 0 {
			lines = append(lines, Line{name, strings.Join(parts, " | ")})
		}
	}
	count := func(name string, n int64, label string) string {
		if !m.Has(name) {
			return ""
		}
		return fmt.Sprintf("%d %s", n, label)
	}
	add("Search Console", count("clicks", m.Clicks, "clicks"), count("impressions", m.Impressions, "impressions"),
		count("external_backlinks", m.ExternalBacklinks, "external backlinks"), count("referring_domains", m.ReferringDomains, "referring domains"))
	add("Web analytics", count("views", m.Views, "views"), count("sessions", m.Sessions, "sessions"), count("key_events", m.KeyEvents, "key events"))
	rate := ""
	if m.AIReferralSessions > 0 && m.Has("ai_referral_key_events") {
		rate = fmt.Sprintf("%.2f%% conversion rate", m.AIReferralConvRate*100)
	}
	add("AI referrals", count("ai_referral_sessions", m.AIReferralSessions, "sessions"), count("ai_referral_key_events", m.AIReferralKeyEvents, "key events"), rate,
		count("ai_unique_landing_urls", m.AIUniqueLandingURLs, "landing URLs"))
	if d := s.Deltas; d != nil {
		change := func(label string, n *int64) string {
			if n == nil {
				return ""
			}
			return fmt.Sprintf("%s %+d", label, *n)
		}
		add("Change since "+s.Previous.PeriodEnd, change("Clicks", d.Clicks), change("Impressions", d.Impressions), change("Views", d.Views), change("AI referral sessions", d.AIReferralSessions))
	}
	return lines
}

var metricNames = func() (names []string) {
	for _, field := range reflect.VisibleFields(reflect.TypeFor[seo.AnalyticsSnapshotMetrics]()) {
		if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "measured" {
			names = append(names, name)
		}
	}
	return names
}()

// similarLength keeps a week from being compared with a month. Months differ by
// up to three days.
func similarLength(a, b seo.AnalyticsSnapshot) bool {
	days := func(s seo.AnalyticsSnapshot) float64 {
		start, _ := time.Parse(time.DateOnly, s.PeriodStart)
		end, _ := time.Parse(time.DateOnly, s.PeriodEnd)
		return end.Sub(start).Hours() / 24
	}
	x, y := days(a), days(b)
	return x == y || min(x, y) > 14 && max(x, y)-min(x, y) <= 3
}

// SummarizeLongitudinal merges snapshots ordered by period_end ascending into
// a longitudinal summary with latest vs previous deltas.
func SummarizeLongitudinal(snapshots []seo.AnalyticsSnapshot) *LongitudinalSummary {
	if len(snapshots) == 0 {
		return nil
	}
	ordered := make([]seo.AnalyticsSnapshot, len(snapshots))
	copy(ordered, snapshots)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].PeriodEnd != ordered[j].PeriodEnd {
			return ordered[i].PeriodEnd < ordered[j].PeriodEnd
		}
		return ordered[i].ID < ordered[j].ID
	})

	// A second import of one period replaces the first.
	type period struct {
		source               seo.AnalyticsSource
		property, start, end string
	}
	newest := map[period]int64{}
	key := func(s seo.AnalyticsSnapshot) period {
		return period{s.Source, s.PropertyID, s.PeriodStart, s.PeriodEnd}
	}
	for _, s := range ordered {
		newest[key(s)] = max(newest[key(s)], s.ID)
	}
	ordered = slices.DeleteFunc(ordered, func(s seo.AnalyticsSnapshot) bool { return s.ID != newest[key(s)] })

	latest := ordered[len(ordered)-1]
	summary := &LongitudinalSummary{
		SnapshotCount: len(ordered),
		Latest:        &latest,
		Timeline:      ordered,
	}
	// Compare only periods of one source and property. Others count something else.
	for _, prev := range slices.Backward(ordered[:len(ordered)-1]) {
		if prev.Source != latest.Source || prev.PropertyID != latest.PropertyID || prev.PeriodEnd == latest.PeriodEnd || prev.PeriodEnd > cmp.Or(latest.PeriodStart, latest.PeriodEnd) || !similarLength(prev, latest) {
			continue
		}
		a, b := prev.Metrics, latest.Metrics
		change := func(name string, from, to int64) *int64 {
			if !a.Has(name) || !b.Has(name) {
				return nil
			}
			return new(to - from)
		}
		summary.Previous = &prev
		summary.Deltas = &AnalyticsMetricDeltas{
			Clicks:             change("clicks", a.Clicks, b.Clicks),
			Impressions:        change("impressions", a.Impressions, b.Impressions),
			ExternalBacklinks:  change("external_backlinks", a.ExternalBacklinks, b.ExternalBacklinks),
			Views:              change("views", a.Views, b.Views),
			KeyEvents:          change("key_events", a.KeyEvents, b.KeyEvents),
			AIReferralSessions: change("ai_referral_sessions", a.AIReferralSessions, b.AIReferralSessions),
			AIReferralEvents:   change("ai_referral_key_events", a.AIReferralKeyEvents, b.AIReferralKeyEvents),
		}
		if *summary.Deltas == (AnalyticsMetricDeltas{}) {
			summary.Previous, summary.Deltas = nil, nil
		}
		break
	}
	return summary
}
