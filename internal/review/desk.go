package review

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/report"
)

// Desk is the same immutable view for explanation, retest and offline display.
// A contract control is one origin, path and code. Multiple broken targets
// on the same route remain separate witnesses on that control.
type Desk struct {
	Version   int                    `json:"version"`
	RunID     int64                  `json:"run_id"`
	PlanHash  string                 `json:"plan_sha256"`
	Parent    string                 `json:"parent_sha256,omitempty"`
	AsOf      string                 `json:"as_of"`
	Decision  report.ReleaseResult   `json:"decision"`
	Visits    []Visit                `json:"visits"`
	Counts    map[string]int         `json:"control_counts"`
	Items     []Item                 `json:"controls"`
	Cohorts   []Cohort               `json:"cohorts,omitempty"`
	Waivers   []config.ReleaseWaiver `json:"waivers,omitempty"`
	Inventory map[string]int         `json:"inventory_counts,omitempty"`
	plan      Plan
}
type Visit struct {
	RunID    int64  `json:"run_id"`
	At       string `json:"captured_at"`
	Revision string `json:"revision,omitempty"`
	State    string `json:"state"`
	Role     string `json:"role"`
}
type Observation struct {
	RunID    int64    `json:"run_id"`
	State    string   `json:"state"`
	Status   int      `json:"http,omitempty"`
	Index    string   `json:"index,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Gaps     []string `json:"gaps,omitempty"`
}
type Item struct {
	ID           string                `json:"control_id"`
	Code         string                `json:"code"`
	Path         string                `json:"path"`
	Family       string                `json:"family"`
	Owner        string                `json:"owner"`
	Cohorts      []string              `json:"cohorts,omitempty"`
	State        string                `json:"state"`
	Note         string                `json:"note,omitempty"`
	Retest       string                `json:"retest"`
	Action       string                `json:"action"`
	Waiver       *config.ReleaseWaiver `json:"waiver,omitempty"`
	Expired      bool                  `json:"expired"`
	Observations []Observation         `json:"observations"`
}

func at(s report.RunSnapshot) (time.Time, error) {
	raw := cmp.Or(s.StartedAt, s.CreatedAt)
	t, err := time.Parse(time.DateTime, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
	}
	return t.UTC(), err
}

func finished(s report.RunSnapshot, start time.Time) (time.Time, error) {
	if s.CompletedAt == "" {
		return start, nil
	}
	end, err := at(report.RunSnapshot{StartedAt: s.CompletedAt})
	if err != nil || end.Before(start) {
		return time.Time{}, fmt.Errorf("invalid completion date for run %d", s.RunID)
	}
	return end, nil
}

// Build uses one baseline for every sample so the definition of a newly
// introduced problem cannot shift between the initial check and its retest.
func (s Service) Build(target report.RunSnapshot, raw []byte) (*Desk, error) {
	p, err := ParsePlan(raw)
	if err != nil {
		return nil, err
	}
	base, err := s.Run(p.Base)
	if err != nil {
		return nil, err
	}
	date, _ := time.Parse(time.DateOnly, p.AsOf)
	stamp, err := at(base)
	if err != nil {
		return nil, fmt.Errorf("missing baseline date")
	}
	d := &Desk{Version: 1, RunID: target.RunID, PlanHash: digest(raw), Parent: p.Parent, AsOf: p.AsOf, Counts: map[string]int{"open": 0, "waived": 0, "verified": 0, "unverified": 0}, Items: []Item{}, Cohorts: p.Cohorts, Waivers: p.Contract.Waivers, plan: p}
	d.Visits = []Visit{{RunID: p.Base, At: stamp.Format(time.RFC3339), State: base.State, Role: "baseline"}}
	stamp, err = finished(base, stamp)
	if err != nil {
		return nil, err
	}
	previous := base.RunID
	decisions := make([]report.ReleaseResult, 0, len(p.History)+1)
	for i, id := range append(slices.Clone(p.History), target.RunID) {
		current := target
		latest := i == len(p.History)
		if !latest {
			current, err = s.Run(id)
			if err != nil {
				return nil, err
			}
		}
		when, err := at(current)
		if err != nil || id <= previous || when.Before(stamp) || when.Format(time.DateOnly) > p.AsOf {
			return nil, fmt.Errorf("use chronological, distinct runs captured on or before as_of")
		}
		end, err := finished(current, when)
		if err != nil || end.Format(time.DateOnly) > p.AsOf {
			return nil, fmt.Errorf("run %d not completed by the review date", id)
		}
		if current.SiteID != target.SiteID || p.Contract.Environment == "production" && current.SiteID != base.SiteID {
			return nil, fmt.Errorf("review history must belong to the same target site")
		}
		contract := p.Contract
		role := "current"
		if !latest {
			// Previous visits show the original evidence without backdating
			// today's revision requirement or waiver.
			contract.SourceRevision = ""
			contract.Waivers = nil
			role = "history"
		}
		result, err := report.CheckRelease(base, current, contract, date)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			d.Visits[0].Revision = result.Base.Settings.Revision
		}
		report.VerifyRetestSubjects(&result, current, decisions)
		decisions = append(decisions, result)
		d.Visits = append(d.Visits, Visit{RunID: id, At: when.Format(time.RFC3339), Revision: result.Target.Settings.Revision, Role: role, State: current.State})
		previous, stamp = id, end
	}
	d.Decision = decisions[len(decisions)-1]
	if inv := report.AuditDiscovery(target); inv != nil {
		d.Inventory = inv.InventoryCounts
	}
	d.collect(decisions)
	return d, nil
}

func (d *Desk) collect(checks []report.ReleaseResult) {
	owners := map[string]Assignment{}
	for _, a := range d.plan.Assignments {
		owners[a.ID] = a
	}
	exceptions := map[string]*config.ReleaseWaiver{}
	for i, w := range d.Waivers {
		exceptions[report.ReleaseControlID(d.plan.Contract.TargetOrigin, w.Path, w.Code)] = &d.Waivers[i]
	}
	labels := map[string][]string{}
	for _, g := range d.Cohorts {
		for _, p := range g.Paths {
			labels[p] = append(labels[p], g.Name)
		}
	}
	for index, route := range d.Decision.Routes {
		codes := map[string]bool{}
		for _, check := range checks {
			for _, f := range check.Routes[index].Findings {
				codes[f.Code] = true
			}
		}
		for _, code := range config.ReleaseControls() {
			id := report.ReleaseControlID(d.plan.Contract.TargetOrigin, route.Path, code)
			assigned, ok := owners[id]
			if !codes[code] && !ok && exceptions[id] == nil {
				continue
			}
			item := Item{ID: id, Code: code, Path: route.Path, Family: route.Family, Owner: cmp.Or(assigned.Owner, route.Owner), Note: assigned.Note,
				Retest: cmp.Or(assigned.Retest, "Capture this route again and run the same contract against the original baseline."),
				Action: report.ReleaseAction(code), Cohorts: labels[route.Path], Waiver: exceptions[id]}
			item.Expired = item.Waiver != nil && item.Waiver.Expires <= d.AsOf
			if item.Action == "" {
				item.Action = "Inspect the control evidence and repeat the check."
			}
			everFailed := false
			subjects := map[string]bool{}
			for _, check := range checks {
				decision := check.Routes[index]
				obs := Observation{RunID: check.Target.RunID, Status: decision.Target.Status, Index: decision.Target.Index, State: "unverified", Gaps: slices.Clone(decision.Unknown)}
				for _, reason := range check.IncompleteReasons {
					if reason != "critical_unobserved" && reason != "insufficient_coverage" {
						obs.Gaps = append(obs.Gaps, reason)
					}
				}
				for _, f := range decision.Findings {
					if f.ID != id {
						continue
					}
					obs.Evidence = append(obs.Evidence, f.Evidence)
					obs.State = "open"
					if f.Waiver != nil {
						obs.State = "waived"
					}
					if len(obs.Gaps) == 0 {
						everFailed = true
						if code == "broken_internal_link" || code == "provider_policy_mismatch" {
							subjects[f.Subject] = true
						}
					}
				}
				if len(obs.Evidence) == 0 {
					for _, subject := range slices.Sorted(maps.Keys(subjects)) {
						if _, resolved := slices.BinarySearch(decision.ResolvedSubjects[code], subject); !resolved {
							obs.Gaps = append(obs.Gaps, "subject_not_retested:"+subject)
						}
					}
					if !slices.Contains(decision.Eligible, code) && !(code == "broken_internal_link" && len(subjects) > 0 && len(obs.Gaps) == 0) {
						obs.Gaps = append(obs.Gaps, "control_not_evaluated")
					}
					if len(obs.Gaps) == 0 {
						obs.State = "clear"
						if everFailed {
							obs.State = "verified"
						}
					}
				}
				item.Observations = append(item.Observations, obs)
				item.State = obs.State
			}
			d.Counts[item.State]++
			d.Items = append(d.Items, item)
		}
	}
	priority := map[string]int{"open": 0, "unverified": 1, "waived": 2, "verified": 3, "clear": 4}
	slices.SortFunc(d.Items, func(a, b Item) int {
		return cmp.Or(cmp.Compare(priority[a.State], priority[b.State]), strings.Compare(a.Owner, b.Owner), strings.Compare(a.Path, b.Path), strings.Compare(a.Code, b.Code))
	})
}

func (d *Desk) Explain(id string) (Item, error) {
	for _, item := range d.Items {
		if item.ID == id {
			return item, nil
		}
	}
	return Item{}, fmt.Errorf("control ID is absent from this review")
}

// Retest appends the earlier target to the evidence history and applies the
// same controls to a later capture. An optional revision must match that
// capture and is never inferred from its contents.
func (s Service) Retest(previous *Desk, id string, later int64, asOf, revision string) (Item, Plan, error) {
	item, err := previous.Explain(id)
	if err != nil {
		return Item{}, Plan{}, err
	}
	if item.State != "waived" && item.State != "open" && item.State != "unverified" {
		return Item{}, Plan{}, fmt.Errorf("select an unresolved control")
	}
	if later <= previous.RunID || asOf < previous.AsOf {
		return Item{}, Plan{}, fmt.Errorf("retest requires a later run and nondecreasing review date")
	}
	p := previous.plan
	p.History = append(slices.Clone(p.History), previous.RunID)
	p.AsOf = asOf
	if revision != "" {
		p.Contract.SourceRevision = revision
	}
	p, err = previous.edited(p)
	if err != nil {
		return Item{}, Plan{}, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return Item{}, Plan{}, err
	}
	snap, err := s.Run(later)
	if err != nil {
		return Item{}, Plan{}, err
	}
	desk, err := s.Build(snap, raw)
	if err != nil {
		return Item{}, Plan{}, err
	}
	next, err := desk.Explain(id)
	return next, p, err
}
