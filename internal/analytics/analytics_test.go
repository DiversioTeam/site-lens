package analytics

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestClassifyAIReferrer(t *testing.T) {
	tests := []struct {
		source string
		custom map[string]string
		want   string
		ok     bool
	}{
		{source: "chatgpt.com", want: "ChatGPT", ok: true},
		{source: "https://chat.openai.com/c/123", want: "ChatGPT", ok: true},
		{source: "www.perplexity.ai", want: "Perplexity", ok: true},
		{source: "claude.ai", want: "Claude", ok: true},
		{source: "gemini.google.com", want: "Gemini", ok: true},
		{source: "copilot.microsoft.com", want: "Copilot", ok: true},
		{source: "google", want: "", ok: false},
		{source: "linkedin.com", want: "", ok: false},
		{source: "custom.ai-answer.example", custom: map[string]string{"ai-answer.example": "CustomAI"}, want: "CustomAI", ok: true},
	}

	for _, tt := range tests {
		got, ok := ClassifyAIReferrer(tt.source, tt.custom)
		if ok != tt.ok || got != tt.want {
			t.Errorf("ClassifyAIReferrer(%q) = (%q, %v), want (%q, %v)", tt.source, got, ok, tt.want, tt.ok)
		}
	}
}

func TestAggregateAIReferrals(t *testing.T) {
	rows := []ReferrerRow{
		{Source: "chatgpt.com", LandingPage: "/pricing/", Sessions: 40, Users: 35, KeyEvents: 2},
		{Source: "perplexity.ai", LandingPage: "/pricing/", Sessions: 10, Users: 9, KeyEvents: 1},
		{Source: "claude.ai", LandingPage: "/docs/guide/", Sessions: 25, Users: 20, KeyEvents: 0},
		{Source: "google", LandingPage: "/pricing/", Sessions: 500, Users: 450, KeyEvents: 1},
	}

	metrics, engines, pages := AggregateAIReferrals(rows, nil)
	if metrics.AIReferralSessions != 75 || metrics.AIReferralKeyEvents != 3 {
		t.Fatalf("metrics = %+v, want 75 sessions and 3 key events", metrics)
	}
	if metrics.AIUniqueLandingURLs != 2 {
		t.Fatalf("AIUniqueLandingURLs = %d, want 2", metrics.AIUniqueLandingURLs)
	}
	if len(engines) != 3 || engines[0].Engine != "ChatGPT" || engines[0].Sessions != 40 {
		t.Fatalf("engines = %+v, want ChatGPT first with 40 sessions", engines)
	}
	if len(pages) != 2 || pages[0].URL != "/pricing/" || pages[0].AIReferralSessions != 50 {
		t.Fatalf("pages = %+v, want /pricing/ first with 50 sessions", pages)
	}
}

func TestParseSnapshotJSONAndLongitudinalSummary(t *testing.T) {
	snap1, err := ParseSnapshotJSON([]byte(`{
		"source": "combined",
		"property_id": "sc-domain:example.com",
		"period_start": "2026-01-01",
		"period_end": "2026-01-31",
		"metrics": {
			"clicks": 1000,
			"impressions": 50000,
			"external_backlinks": 120,
			"views": 4000,
			"key_events": 12,
			"ai_referral_sessions": 80,
			"ai_referral_key_events": 1
		}
	}`), "")
	if err != nil {
		t.Fatalf("ParseSnapshotJSON 1: %v", err)
	}
	snap2, err := ParseSnapshotJSON([]byte(`{
		"property_id": "sc-domain:example.com",
		"period_start": "2026-02-01",
		"period_end": "2026-02-28",
		"metrics": {
			"clicks": 1350,
			"impressions": 62000,
			"external_backlinks": 145,
			"views": 5100,
			"key_events": 18,
			"ai_referral_sessions": 140,
			"ai_referral_key_events": 3
		}
	}`), seo.AnalyticsSourceCombined)
	if err != nil {
		t.Fatalf("ParseSnapshotJSON 2: %v", err)
	}

	summary := SummarizeLongitudinal([]seo.AnalyticsSnapshot{snap2, snap1})
	if summary == nil || summary.SnapshotCount != 2 || summary.Deltas == nil {
		t.Fatalf("summary = %+v, want 2 snapshots with deltas", summary)
	}
	if *summary.Deltas.Clicks != 350 || *summary.Deltas.AIReferralSessions != 60 || *summary.Deltas.AIReferralEvents != 2 {
		t.Fatalf("deltas = %+v, unexpected values", summary.Deltas)
	}
}

func TestRejectInvalidSnapshotValues(t *testing.T) {
	for _, fields := range []string{
		`"period_start":"2026-02-29","period_end":"2026-03-01"`,
		`"period_start":"2026-01-02","period_end":"2026-01-01"`,
		`"period_start":"2026-01-01","period_end":"2026-01-01","metrics":{"clicks":-1}`,
		`"period_start":"2026-01-01","period_end":"2026-01-01","top_pages":[{"sessions":-1}]`,
		`"period_start":"2026-01-01","period_end":"2026-01-01","ai_engines":[{"users":-1}]`,
	} {
		if _, err := ParseSnapshotJSON([]byte("{"+fields+"}"), "gsc"); err == nil {
			t.Error(fields)
		}
	}
}

func TestImpossibleNumbers(t *testing.T) {
	for metrics, ok := range map[string]bool{
		`"clicks":5,"impressions":5`: true, `"clicks":5`: true, `"average_ctr":0.03,"average_position":4.5`: true, `"key_events":9,"sessions":2`: true,
		`"clicks":6,"impressions":5`: false, `"clicks":6,"impressions":0`: false, `"average_ctr":3`: false, `"average_ctr":-0.1`: false, `"average_position":-1`: false, `"average_position":0.5`: false, `"average_position":1`: true, `"organic_conversion_rate":-1`: false, `"sessions":9,"organic_sessions":10`: false, `"sessions":9,"ai_referral_sessions":9`: true,
	} {
		if _, err := ParseSnapshotJSON([]byte(`{"source":"gsc","period_start":"2026-08-01","period_end":"2026-08-31","metrics":{`+metrics+`}}`), ""); (err == nil) != ok {
			t.Error(metrics, err)
		}
	}
	for page, ok := range map[string]bool{`"clicks":2,"impressions":3`: true, `"clicks":4,"impressions":3`: false, `"clicks":4,"impressions":0`: false, `"clicks":4`: true, `"average_position":-2`: false} {
		if _, err := ParseSnapshotJSON([]byte(`{"source":"gsc","period_start":"2026-08-01","period_end":"2026-08-31","metrics":{},"top_pages":[{"url":"/","`+page[1:]+`}]}`), ""); (err == nil) != ok {
			t.Error(page, err)
		}
	}
}

func TestTrendStaysWithinOneProperty(t *testing.T) {
	month := func(property, m string) seo.AnalyticsSnapshot {
		return seo.AnalyticsSnapshot{Source: "gsc", PropertyID: property, PeriodStart: m + "-01", PeriodEnd: m + "-28", Metrics: seo.AnalyticsSnapshotMetrics{Clicks: 10}}
	}
	a, other, b := month("one", "2026-01"), month("two", "2026-02"), month("one", "2026-03")
	if s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{a, other}); s.Deltas != nil {
		t.Error("compared two properties")
	}
	if s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{a, other, b}); s.Previous == nil || s.Previous.PropertyID != "one" {
		t.Error("lost the trend of the property")
	}
}

func TestMeasuredZeroIsWritten(t *testing.T) {
	s, err := ParseSnapshotJSON([]byte(`{"source":"gsc","period_start":"2026-03-01","period_end":"2026-03-31","metrics":{"clicks":0,"impressions":7}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(raw), `"impressions":7,"clicks":0}`) || strings.Contains(string(raw), "views") {
		t.Fatal(string(raw), err)
	}
	if again, err := ParseSnapshotJSON(raw, ""); err != nil || !again.Metrics.Has("clicks") || again.Metrics.Has("views") {
		t.Fatal(again, err)
	}
}

// Two properties can count different sites. An unnamed one proves nothing.
func TestTrendNeedsOneProperty(t *testing.T) {
	for _, tc := range []struct {
		first, second string
		trend         bool
	}{{"sc-domain:a.test", "sc-domain:a.test", true}, {"", "", true}, {"sc-domain:a.test", "", false}, {"sc-domain:a.test", "sc-domain:b.test", false}} {
		var snaps []seo.AnalyticsSnapshot
		for month, property := range []string{tc.first, tc.second} {
			s, err := ParseSnapshotJSON(fmt.Appendf(nil, `{"source":"gsc","property_id":%q,"period_start":"2026-0%d-01","period_end":"2026-0%d-28","metrics":{"clicks":9,"impressions":90}}`, property, month+1, month+1), "")
			if err != nil {
				t.Fatal(err)
			}
			snaps = append([]seo.AnalyticsSnapshot{s}, snaps...)
		}
		if got := SummarizeLongitudinal(snaps); (got.Deltas != nil) != tc.trend {
			t.Error(tc, got.Deltas)
		}
	}
}

// The second import of a month replaces the first.
func TestOneSnapshotForEachPeriod(t *testing.T) {
	var snaps []seo.AnalyticsSnapshot
	for i, in := range []struct{ month, metrics string }{{"07", `{"sessions":3}`}, {"08", `{"sessions":5}`}, {"08", `{"sessions":6,"clicks":0}`}} {
		s, err := ParseSnapshotJSON(fmt.Appendf(nil, `{"source":"ga4","period_start":"2026-%s-01","period_end":"2026-%s-31","metrics":%s}`, in.month, in.month, in.metrics), "")
		if err != nil {
			t.Fatal(err)
		}
		s.ID = int64(i + 1)
		snaps = append(snaps, s)
	}
	got := SummarizeLongitudinal(snaps)
	if got.SnapshotCount != 2 || got.Latest.ID != 3 || got.Deltas != nil || got.Previous != nil {
		t.Errorf("%+v", got)
	}
}

func TestMeasuredRateStays(t *testing.T) {
	for metrics, want := range map[string]float64{`{"ai_referral_sessions":80,"ai_referral_key_events":5,"ai_referral_conversion_rate":0}`: 0, `{"ai_referral_sessions":80,"ai_referral_key_events":4}`: 0.05} {
		s, err := ParseSnapshotJSON([]byte(`{"source":"ga4","period_start":"2026-08-01","period_end":"2026-08-31","metrics":`+metrics+`}`), "")
		if err != nil || s.Metrics.AIReferralConvRate != want {
			t.Error(metrics, s.Metrics.AIReferralConvRate, err)
		}
	}
}

// Half a month is no month before.
func TestTrendSkipsOverlappingPeriods(t *testing.T) {
	var snaps []seo.AnalyticsSnapshot
	for i, in := range [][3]string{{"2026-07-01", "2026-07-31", "500"}, {"2026-08-01", "2026-08-29", "900"}, {"2026-08-01", "2026-08-31", "960"}} {
		s, err := ParseSnapshotJSON(fmt.Appendf(nil, `{"source":"gsc","period_start":%q,"period_end":%q,"metrics":{"clicks":%s,"impressions":2000}}`, in[0], in[1], in[2]), "")
		if err != nil {
			t.Fatal(err)
		}
		s.ID = int64(i + 1)
		snaps = append(snaps, s)
	}
	if got := SummarizeLongitudinal(snaps); got.Previous == nil || got.Previous.ID != 1 || *got.Deltas.Clicks != 460 {
		t.Errorf("%+v", got)
	}
}

// Some exports end a period on the day the next one begins.
func TestTrendAcceptsASharedDay(t *testing.T) {
	var snaps []seo.AnalyticsSnapshot
	for i, in := range [][2]string{{"2026-07-01", "2026-08-01"}, {"2026-08-01", "2026-09-01"}} {
		s, err := ParseSnapshotJSON(fmt.Appendf(nil, `{"source":"gsc","period_start":%q,"period_end":%q,"metrics":{"clicks":%d,"impressions":2000}}`, in[0], in[1], 500+i), "")
		if err != nil {
			t.Fatal(err)
		}
		s.ID = int64(i + 1)
		snaps = append(snaps, s)
	}
	if got := SummarizeLongitudinal(snaps); got.Previous == nil || *got.Deltas.Clicks != 1 {
		t.Errorf("%+v", got)
	}
}
