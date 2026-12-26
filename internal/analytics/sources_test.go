package analytics

import (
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
	if s.Deltas == nil || s.Deltas.Clicks != 150 || s.Previous.ID != 1 {
		t.Error(s.Deltas, s.Previous)
	}
	if s := SummarizeLongitudinal([]seo.AnalyticsSnapshot{snap(1, "gsc", "2026-08-31", 500), snap(2, "gsc", "2026-08-31", 510)}); s.Deltas != nil {
		t.Error("the same month imported twice is no change", s.Deltas)
	}
}
