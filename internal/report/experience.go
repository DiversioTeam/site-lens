package report

import (
	"cmp"
	"slices"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ExperienceSummary intentionally has no combined grade. Each observation has
// a different population, collection method and potential for missing data.
type ExperienceSummary struct {
	Field      []FieldAssessment  `json:"field"`
	Lab        []LabAssessment    `json:"lab"`
	Scans      []ScannedState     `json:"axe_states"`
	Components []ComponentFinding `json:"axe_components"`
	Manual     []ManualAssessment `json:"manual"`
	Checklist  []ReviewTask       `json:"review_checklist"`
}

type FieldAssessment struct {
	seo.FieldObservation
	CollectedAt string   `json:"collected_at"`
	Result      string   `json:"result"`
	Exceeded    []string `json:"above_threshold,omitempty"`
}
type LabAssessment struct {
	seo.LabObservation
	CollectedAt string         `json:"collected_at"`
	Median      seo.LabMetrics `json:"median"`
	Result      string         `json:"result"`
	Exceeded    []string       `json:"above_budget,omitempty"`
}
type ScannedState struct {
	URL         string `json:"url"`
	Version     string `json:"version"`
	State       string `json:"state"`
	CollectedAt string `json:"collected_at"`
	PassedRules int    `json:"passed_rules"`
	Violations  int    `json:"violating_nodes"`
	NeedsReview int    `json:"nodes_to_review"`
}
type ComponentFinding struct {
	seo.AxeFinding
	Version     string `json:"version"`
	ScanIndexes []int  `json:"scan_indexes"`
}
type ManualAssessment struct {
	seo.ManualCheck
	CollectedAt string `json:"collected_at"`
}
type ReviewTask struct {
	Check    string `json:"check"`
	Criteria string `json:"wcag_22"`
	Action   string `json:"action"`
}

// SummarizeExperience uses only validated observations. Keep identical
// component fingerprints together across states while retaining each scan.
func SummarizeExperience(sets []seo.ExperienceEvidence) *ExperienceSummary {
	if len(sets) == 0 {
		return nil
	}
	s := &ExperienceSummary{
		Field: []FieldAssessment{}, Lab: []LabAssessment{}, Scans: []ScannedState{}, Components: []ComponentFinding{}, Manual: []ManualAssessment{},
		Checklist: []ReviewTask{
			{"keyboard", "2.1.1, 2.1.2", "Complete the task with a keyboard. Check dialog entry, escape and focus return."},
			{"focus", "2.4.3, 2.4.7, 2.4.11", "Inspect focus order, visibility and obstruction by sticky controls."},
			{"zoom", "1.4.4, 1.4.10", "Check 200% text size and reflow at 320 CSS pixels."},
			{"screen_reader", "1.3.1, 4.1.2, 4.1.3", "Verify names, roles, state changes and status announcements with a screen reader."},
			{"forms", "3.3.1, 3.3.2, 3.3.3", "Check instructions, labels, errors and recovery on a test form."},
		},
	}
	type componentKey struct{ engine, rule, component, result, impact string }
	seen := map[componentKey]int{}
	for _, set := range sets {
		for _, f := range set.Field {
			a := FieldAssessment{FieldObservation: f, CollectedAt: set.CollectedAt, Result: "unknown"}
			for _, m := range []struct {
				name  string
				value *float64
				limit float64
			}{{"LCP", f.LCP, 2500}, {"INP", f.INP, 200}, {"CLS", f.CLS, .1}} {
				if m.value != nil && *m.value > m.limit {
					a.Exceeded = append(a.Exceeded, m.name)
				}
			}
			if len(a.Exceeded) > 0 {
				a.Result = "above_target"
			} else if f.LCP != nil && f.INP != nil && f.CLS != nil {
				a.Result = "good"
			}
			s.Field = append(s.Field, a)
		}
		for _, l := range set.Lab {
			a := LabAssessment{LabObservation: l, CollectedAt: set.CollectedAt, Result: "within_budget"}
			a.Median = seo.LabMetrics{
				LCP: median(l.Runs, func(r seo.LabMetrics) *float64 { return r.LCP }),
				TBT: median(l.Runs, func(r seo.LabMetrics) *float64 { return r.TBT }),
				CLS: median(l.Runs, func(r seo.LabMetrics) *float64 { return r.CLS }),
			}
			for _, m := range []struct {
				name         string
				value, limit *float64
			}{{"LCP", a.Median.LCP, l.Budgets.LCP}, {"TBT", a.Median.TBT, l.Budgets.TBT}, {"CLS", a.Median.CLS, l.Budgets.CLS}} {
				if m.limit == nil || m.value == nil {
					a.Result = "unknown"
					continue
				}
				if *m.value > *m.limit {
					a.Exceeded = append(a.Exceeded, m.name)
				}
			}
			if len(a.Exceeded) > 0 {
				a.Result = "above_budget"
			}
			s.Lab = append(s.Lab, a)
		}
		for _, scan := range set.Axe {
			state := ScannedState{URL: scan.URL, Version: scan.Version, State: scan.State, CollectedAt: set.CollectedAt, PassedRules: scan.PassedRules}
			for _, f := range scan.Findings {
				if f.Result == "violation" {
					state.Violations += f.Nodes
				} else {
					state.NeedsReview += f.Nodes
				}
				key := componentKey{scan.Version, f.Rule, f.Component, f.Result, f.Impact}
				i, ok := seen[key]
				if !ok {
					i = len(s.Components)
					seen[key] = i
					s.Components = append(s.Components, ComponentFinding{AxeFinding: f, Version: scan.Version})
				} else {
					s.Components[i].Nodes += f.Nodes
				}
				c := &s.Components[i]
				if n := len(c.ScanIndexes); n == 0 || c.ScanIndexes[n-1] != len(s.Scans) {
					c.ScanIndexes = append(c.ScanIndexes, len(s.Scans))
				}
			}
			s.Scans = append(s.Scans, state)
		}
		for _, m := range set.Manual {
			s.Manual = append(s.Manual, ManualAssessment{ManualCheck: m, CollectedAt: set.CollectedAt})
		}
	}
	slices.SortFunc(s.Components, func(a, b ComponentFinding) int {
		return cmp.Or(cmp.Compare(b.Result, a.Result), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Component, b.Component), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Impact, b.Impact))
	})
	return s
}

func median(runs []seo.LabMetrics, metric func(seo.LabMetrics) *float64) *float64 {
	if len(runs) < 3 {
		return nil
	}
	values := make([]float64, len(runs))
	for i, r := range runs {
		v := metric(r)
		if v == nil {
			return nil
		}
		values[i] = *v
	}
	slices.Sort(values)
	i := len(values) / 2
	if len(values)%2 == 1 {
		return &values[i]
	}
	return new(values[i-1]/2 + values[i]/2)
}
