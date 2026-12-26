package analytics

import (
	"reflect"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Numbers of two services are no trend.
func TestTrendsStayWithinOneSource(t *testing.T) {
	snap := func(id int64, source, end string, clicks int64) seo.AnalyticsSnapshot {
		return seo.AnalyticsSnapshot{ID: id, Source: seo.AnalyticsSource(source), PeriodEnd: end, Metrics: seo.AnalyticsSnapshotMetrics{Clicks: clicks}}
	}
	two := []seo.AnalyticsSnapshot{snap(1, "gsc", "2026-08-31", 500), snap(2, "ga4", "2026-08-31", 0)}
	if s := SummarizeLongitudinal(two); s.Deltas != nil || s.Previous != nil {
		t.Error(s.Deltas)
	}
	s := SummarizeLongitudinal(append(two, snap(3, "ga4", "2026-09-30", 0), snap(4, "gsc", "2026-09-30", 650)))
	if s.Deltas == nil || *s.Deltas.Clicks != 150 || s.Previous.ID != 1 {
		t.Error(s.Deltas, s.Previous)
	}
	if s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{snap(1, "gsc", "2026-08-31", 500), snap(2, "gsc", "2026-08-31", 510)}); s.Deltas != nil {
		t.Error("the same month imported twice is no change", s.Deltas)
	}
}

// A number that nobody supplied is neither a zero nor a decline.
func TestMissingNumbersHaveNoTrend(t *testing.T) {
	month := func(id int64, start, end, metrics string) seo.AnalyticsSnapshot {
		s, err := ParseSnapshotJSON([]byte(`{"source":"gsc","period_start":"`+start+`","period_end":"`+end+`","metrics":`+metrics+`}`), "")
		if err != nil {
			t.Fatal(err)
		}
		s.ID = id
		return s
	}
	january := month(1, "2026-01-01", "2026-01-31", `{"clicks":120,"impressions":2400}`)
	s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{january, month(2, "2026-02-01", "2026-02-28", `{"impressions":2400}`)})
	want := []Line{{"Search Console", "2400 impressions"}, {"Change since 2026-01-31", "Impressions +0"}}
	if s.Deltas.Clicks != nil || !reflect.DeepEqual(s.Lines(), want) {
		t.Error(s.Lines())
	}
	s = SummarizeLongitudinal([]seo.AnalyticsSnapshot{january, month(2, "2026-02-01", "2026-02-28", `{"clicks":0}`)})
	want = []Line{{"Search Console", "0 clicks"}, {"Change since 2026-01-31", "Clicks -120"}}
	if !reflect.DeepEqual(s.Lines(), want) {
		t.Error(s.Lines())
	}
	// A week is not a bad month.
	if s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{january, month(2, "2026-02-01", "2026-02-07", `{"clicks":30}`)}); s.Deltas != nil || s.Previous != nil {
		t.Error(s.Lines())
	}
}
