package analytics

import (
	"fmt"
	"reflect"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Match rows only within the same series. A missing row in a top-pages
// export has no measurable change. It must never be compared with zero.
type ObservationDelta struct {
	seo.ObservationKey
	State       string                 `json:"state"`
	Measures    seo.ObservationMetrics `json:"delta"`
	BeforeIndex *seo.IndexObservation  `json:"before_index,omitempty"`
	AfterIndex  *seo.IndexObservation  `json:"after_index,omitempty"`
}

type ObservationComparison struct {
	Series             seo.ObservationSeries `json:"series"`
	BaseID             int64                 `json:"base_id"`
	TargetID           int64                 `json:"target_id"`
	BaseStart          string                `json:"base_start"`
	BaseEnd            string                `json:"base_end"`
	TargetStart        string                `json:"target_start"`
	TargetEnd          string                `json:"target_end"`
	BaseCompleteness   string                `json:"base_completeness"`
	TargetCompleteness string                `json:"target_completeness"`
	Rows               []ObservationDelta    `json:"rows"`
}

func CompareObservations(before, after seo.StoredObservations) (ObservationComparison, error) {
	var d ObservationComparison
	if before.SiteID != after.SiteID || !reflect.DeepEqual(before.ObservationSeries, after.ObservationSeries) {
		return d, fmt.Errorf("incompatible property, source, scope, type, timezone, filters or grain")
	}
	duration := func(o seo.StoredObservations) time.Duration {
		start, _ := time.Parse(time.DateOnly, o.PeriodStart)
		end, _ := time.Parse(time.DateOnly, o.PeriodEnd)
		return end.Sub(start)
	}
	if before.PeriodEnd >= after.PeriodStart || duration(before) != duration(after) {
		return d, fmt.Errorf("comparison requires ordered, disjoint periods of equal duration")
	}
	d = ObservationComparison{Series: before.ObservationSeries, BaseID: before.ID, TargetID: after.ID,
		BaseStart: before.PeriodStart, BaseEnd: before.PeriodEnd, TargetStart: after.PeriodStart, TargetEnd: after.PeriodEnd,
		BaseCompleteness: before.Completeness, TargetCompleteness: after.Completeness, Rows: []ObservationDelta{}}
	prev := map[seo.ObservationKey]seo.Observation{}
	for _, r := range before.Rows {
		prev[r.ObservationKey] = r
	}
	for _, r := range after.Rows {
		key := r.ObservationKey
		entry := ObservationDelta{ObservationKey: key, State: "target_only", AfterIndex: r.Inspection}
		if old, ok := prev[key]; ok {
			entry.State = "matched"
			entry.BeforeIndex = old.Inspection
			entry.Measures = seo.ObservationMetrics{
				Clicks: delta(old.Clicks, r.Clicks), Impressions: delta(old.Impressions, r.Impressions),
				CTR: delta(old.CTR, r.CTR), Position: delta(old.Position, r.Position),
				Citations: delta(old.Citations, r.Citations), CitationShare: delta(old.CitationShare, r.CitationShare),
				AvgCitedPages: delta(old.AvgCitedPages, r.AvgCitedPages),
				Sessions:      delta(old.Sessions, r.Sessions), ActiveUsers: delta(old.ActiveUsers, r.ActiveUsers),
				Views: delta(old.Views, r.Views), KeyEvents: delta(old.KeyEvents, r.KeyEvents),
			}
			delete(prev, key)
		}
		d.Rows = append(d.Rows, entry)
	}
	for _, r := range before.Rows {
		if _, ok := prev[r.ObservationKey]; ok {
			d.Rows = append(d.Rows, ObservationDelta{ObservationKey: r.ObservationKey, State: "base_only", BeforeIndex: r.Inspection})
		}
	}
	return d, nil
}

func delta[T int64 | float64](before, after *T) *T {
	if before == nil || after == nil {
		return nil
	}
	return new(*after - *before)
}
