package report

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// OutcomeAudit describes an explicitly selected release. It contains no
// health score, causality verdict, inferred provider traffic or synthetic rows.
type OutcomeAudit struct {
	Version     int               `json:"version"`
	RunID       int64             `json:"run_id"`
	BeforeRunID int64             `json:"before_run_id,omitempty"`
	PlanHash    string            `json:"plan_sha256"`
	Revision    string            `json:"revision"`
	ReleaseDate string            `json:"release_date"`
	Mapping     string            `json:"url_mapping_version"`
	Timezone    string            `json:"timezone"`
	AsOf        string            `json:"as_of,omitempty"`
	Before      seo.OutcomePeriod `json:"before"`
	After       seo.OutcomePeriod `json:"after"`
	Warnings    []string          `json:"warnings"`
	Comparable  bool              `json:"windows_comparable"`
	Routes      []OutcomeRoute    `json:"routes"`
	Sets        []OutcomeSet      `json:"stored_sets"`
	Rows        []OutcomeRow      `json:"observations"`
	Counts      map[string]int    `json:"row_counts"`
	Estimates   []OutcomeEstimate `json:"estimates"`
}

type OutcomeRoute struct {
	Pair   string        `json:"pair"`
	Arm    string        `json:"arm"`
	Before RouteEvidence `json:"before"`
	After  RouteEvidence `json:"after"`
	Moved  bool          `json:"moved"`
}

type RouteEvidence struct {
	URL           string            `json:"url"`
	RunID         int64             `json:"run_id,omitempty"`
	ObservedAt    string            `json:"observed_at,omitempty"`
	HTTP          *int              `json:"http_status"`
	Final         string            `json:"final_url,omitempty"`
	Disposition   string            `json:"disposition"`
	Index         string            `json:"index_directive"`
	PolicyVersion string            `json:"policy_version,omitempty"`
	Permission    map[string]string `json:"permission_by_product_and_purpose,omitempty"`
	Ambiguous     bool              `json:"ambiguous_mapping,omitempty"`
}

type OutcomeSet struct {
	ID           int64                 `json:"id"`
	Label        string                `json:"label"`
	Period       string                `json:"period"`
	Revision     int64                 `json:"revision"`
	RetrievedAt  string                `json:"retrieved_at"`
	Completeness string                `json:"completeness"`
	Window       seo.ObservationWindow `json:"window"`
	Records      int                   `json:"rows"`
	Warnings     []string              `json:"warnings,omitempty"`
}

// Each recorded row survives joining, including suppressed, out-of-cohort
// and ambiguous rows. A row references either a stored set or a local receipt.
type OutcomeRow struct {
	Period   string                `json:"period"`
	Series   string                `json:"series"`
	Stage    string                `json:"stage"`
	Scope    string                `json:"scope"`
	Source   string                `json:"source"`
	Grain    string                `json:"grain"`
	Slice    string                `json:"slice,omitempty"`
	Pair     string                `json:"pair,omitempty"`
	Arm      string                `json:"arm,omitempty"`
	Page     string                `json:"mapped_page,omitempty"`
	State    string                `json:"state"`
	Reasons  []string              `json:"reasons,omitempty"`
	StoredID int64                 `json:"observation_id,omitempty"`
	Provider *seo.Observation      `json:"provider_row,omitempty"`
	Local    *seo.OutcomeAggregate `json:"aggregate,omitempty"`
}

type OutcomeEstimate struct {
	Series          string           `json:"series"`
	Stage           string           `json:"stage"`
	Source          string           `json:"source"`
	Scope           string           `json:"scope"`
	Grain           string           `json:"grain"`
	Slice           string           `json:"slice,omitempty"`
	Metric          string           `json:"metric"`
	Unit            string           `json:"unit"`
	Denominator     string           `json:"denominator"`
	Matched         int              `json:"matched_pairs"`
	Total           int              `json:"planned_pairs"`
	TreatmentBefore *float64         `json:"treatment_before_mean"`
	TreatmentAfter  *float64         `json:"treatment_after_mean"`
	ControlBefore   *float64         `json:"control_before_mean"`
	ControlAfter    *float64         `json:"control_after_mean"`
	Delta           *float64         `json:"adjusted_mean_change"`
	Interval        *[2]float64      `json:"confidence_interval_95"`
	Warnings        []string         `json:"warnings,omitempty"`
	Values          []MatchedOutcome `json:"matched"`
}

type MatchedOutcome struct {
	Pair            string  `json:"pair"`
	TreatmentBefore float64 `json:"treatment_before"`
	TreatmentAfter  float64 `json:"treatment_after"`
	ControlBefore   float64 `json:"control_before"`
	ControlAfter    float64 `json:"control_after"`
	Delta           float64 `json:"adjusted_change"`
}

// OutcomeMeasures describes the exact units available for one row. There
// is no denominator inference across rows, cohorts, time periods or sources.
func OutcomeMeasures(row OutcomeRow, emit func(name, denominator string, value *float64)) {
	count := func(name string, v *int64) {
		var n *float64
		if v != nil && *v >= 0 && *v <= 1<<53 {
			n = new(float64(*v))
		}
		emit(name, "", n)
	}
	rate := func(name, den string, num, total *int64) {
		var f *float64
		if num != nil && total != nil && *total > 0 && *num >= 0 && *num <= *total && *total <= 1<<53 {
			f = new(100 * float64(*num) / float64(*total))
		}
		emit(name, den, f)
	}
	if local := row.Local; local != nil {
		den := map[string]string{"mentions": "reviewed answers", "qualified": "sessions", "delivery": "requests", "branding": "impressions"}[local.Kind]
		count(local.Kind+"_count", local.Count)
		rate(local.Kind+"_share", den, local.Count, local.Denominator)
		return
	}
	p := row.Provider
	if p == nil {
		return
	}
	switch row.Source {
	case "gsc":
		count("impressions", p.Impressions)
		count("clicks", p.Clicks)
		rate("click_through_rate", "impressions", p.Clicks, p.Impressions)
	case "bing":
		count("citations", p.Citations)
	case "web":
		count("sessions", p.Sessions)
		count("views", p.Views)
		emit("key_events", "", p.KeyEvents)
	}
}

type outcomeSeriesKey struct{ series, stage, source, scope, grain, slice, metric string }
type outcomeCell struct {
	values    [4]float64
	present   [4]bool
	duplicate bool
}
type outcomeAccumulator struct {
	e     OutcomeEstimate
	cells map[string]*outcomeCell
}

// SummarizeOutcomes takes the complete four-cell intersection per measure.
// Do not construct a product of all URLs and series. Each eligible input
// row occupies at most three cells. Outcomes from different sets never pool.
func SummarizeOutcomes(a *OutcomeAudit) {
	const maxGroups = 4096
	limited := false
	groups := make(map[outcomeSeriesKey]*outcomeAccumulator)
	a.Counts = make(map[string]int)
	a.Estimates = []OutcomeEstimate{}
	for _, row := range a.Rows {
		a.Counts[row.State]++
		if row.State == "unmatched" || row.State == "context_only" || row.Stage == "indexed_copy" {
			continue
		}
		OutcomeMeasures(row, func(name, den string, value *float64) {
			key := outcomeSeriesKey{row.Series, row.Stage, row.Source, row.Scope, row.Grain, row.Slice, name}
			g := groups[key]
			if g == nil && len(groups) >= maxGroups {
				limited = true
				return
			}
			if g == nil {
				g = &outcomeAccumulator{e: OutcomeEstimate{Series: row.Series, Stage: row.Stage, Source: row.Source, Scope: row.Scope, Grain: row.Grain, Slice: row.Slice, Metric: name, Unit: "count per page", Denominator: "one page per window", Total: len(a.Routes) / 2, Values: []MatchedOutcome{}}, cells: make(map[string]*outcomeCell)}
				if den != "" {
					g.e.Unit = "percentage points"
					g.e.Denominator = den
				}
				groups[key] = g
			}
			if !a.Comparable || row.State != "mapped" || value == nil || row.Pair == "" || math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0 || *value > 1<<53 {
				return
			}
			idx := 0
			if row.Arm == "control" {
				idx += 2
			}
			if row.Period == "after" {
				idx++
			}
			cell := g.cells[row.Pair]
			if cell == nil {
				cell = &outcomeCell{}
				g.cells[row.Pair] = cell
			}
			if cell.present[idx] {
				cell.duplicate = true
				return
			}
			cell.present[idx] = true
			cell.values[idx] = *value
		})
	}
	if limited {
		// Do not select a favorable subset by input ordering.
		if !slices.Contains(a.Warnings, "too_many_measurement_groups") {
			a.Warnings = append(a.Warnings, "too_many_measurement_groups")
		}
		return
	}
	for _, g := range groups {
		e := &g.e
		var duplicates bool
		for id, cell := range g.cells {
			if cell.duplicate {
				duplicates = true
				continue
			}
			if slices.Contains(cell.present[:], false) {
				continue
			}
			v := cell.values
			e.Values = append(e.Values, MatchedOutcome{id, v[0], v[1], v[2], v[3], (v[1] - v[0]) - (v[3] - v[2])})
		}
		slices.SortFunc(e.Values, func(x, y MatchedOutcome) int { return strings.Compare(x.Pair, y.Pair) })
		if duplicates {
			e.Warnings = append(e.Warnings, "duplicate_cell")
		}
		if !a.Comparable {
			e.Warnings = append(e.Warnings, "incompatible_windows")
		}
		e.summarize()
		a.Estimates = append(a.Estimates, *e)
	}
	slices.SortFunc(a.Estimates, func(x, y OutcomeEstimate) int {
		return cmp.Or(strings.Compare(x.Series, y.Series), strings.Compare(x.Stage, y.Stage), strings.Compare(x.Source, y.Source), strings.Compare(x.Scope, y.Scope), strings.Compare(x.Grain, y.Grain), strings.Compare(x.Slice, y.Slice), strings.Compare(x.Metric, y.Metric))
	})
}

func (e *OutcomeEstimate) summarize() {
	e.Matched = len(e.Values)
	if e.Matched < e.Total {
		e.Warnings = append(e.Warnings, "partial_pair_coverage")
	}
	if e.Matched == 0 {
		e.Warnings = append(e.Warnings, "no_complete_pairs")
		return
	}
	var means [5]float64
	var sumsq float64
	for i, v := range e.Values {
		previous := means[4]
		for k, n := range []float64{v.TreatmentBefore, v.TreatmentAfter, v.ControlBefore, v.ControlAfter, v.Delta} {
			means[k] += (n - means[k]) / float64(i+1)
		}
		sumsq += (v.Delta - previous) * (v.Delta - means[4])
	}
	e.TreatmentBefore, e.TreatmentAfter, e.ControlBefore, e.ControlAfter, e.Delta = &means[0], &means[1], &means[2], &means[3], &means[4]
	if e.Matched < 5 {
		e.Warnings = append(e.Warnings, "too_few_pairs_for_interval")
		return
	}
	if sumsq <= 0 {
		e.Warnings = append(e.Warnings, "no_observed_variation")
		return
	}
	margin := outcomeCritical(e.Matched-1) * math.Sqrt(sumsq/(float64(e.Matched-1)*float64(e.Matched)))
	e.Interval = &[2]float64{means[4] - margin, means[4] + margin}
}

// Two-sided 95% Student critical values from the NIST table. For large
// samples use the next lower tabulated degrees of freedom (conservative).
func outcomeCritical(df int) float64 {
	const minDF = 4
	values := [...]float64{2.776, 2.571, 2.447, 2.365, 2.306, 2.262, 2.228, 2.201, 2.179, 2.160, 2.145, 2.131, 2.120, 2.110, 2.101, 2.093, 2.086, 2.080, 2.074, 2.069, 2.064, 2.060, 2.056, 2.052, 2.048, 2.045, 2.042}
	switch {
	case df >= 100:
		return 1.984
	case df >= 80:
		return 1.990
	case df >= 60:
		return 2.000
	case df >= 40:
		return 2.021
	}
	return values[min(len(values)-1, max(0, df-minDF))]
}
