package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
)

type Plan struct {
	Version     int                    `json:"version"`
	Base        int64                  `json:"base_run_id"`
	History     []int64                `json:"history,omitempty"`
	AsOf        string                 `json:"as_of"`
	Contract    config.ReleaseContract `json:"contract"`
	Assignments []Assignment           `json:"assignments,omitempty"`
	Cohorts     []Cohort               `json:"cohorts,omitempty"`
	Parent      string                 `json:"parent_sha256,omitempty"`
}
type Assignment struct {
	ID     string `json:"control_id"`
	Owner  string `json:"owner"`
	Note   string `json:"note"`
	Retest string `json:"retest"`
}
type Cohort struct {
	Name       string   `json:"name"`
	Annotation string   `json:"annotation"`
	Paths      []string `json:"paths"`
}

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var idPattern = regexp.MustCompile("^control-[0-9a-f]{24}$")

func label(s string, n int) bool {
	return strings.TrimSpace(s) == s && s != "" && len(s) <= n && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}
func NewPlan(base int64, c config.ReleaseContract, date string) (Plan, error) {
	p := Plan{Version: 1, Base: base, Contract: c, AsOf: date}
	err := p.validate()
	return p, err
}
func ParsePlan(raw []byte) (Plan, error) {
	var p Plan
	if len(raw) > 4<<20 || !utf8.Valid(raw) {
		return p, fmt.Errorf("expected a UTF-8 review plan of at most 4 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !uniqueFields(d, 0) || d.Decode(new(any)) != io.EOF {
		return p, fmt.Errorf("expected one review plan with unique lowercase fields and no null values")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, fmt.Errorf("invalid review plan: %w", err)
	}
	err := p.validate()
	return p, err
}

func uniqueFields(d *json.Decoder, depth int) bool {
	if depth > 10 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			t, err := d.Token()
			k, ok := t.(string)
			if err != nil || !ok || k == "" || strings.ToLower(k) != k || seen[k] {
				return false
			}
			seen[k] = true
		}
		if !uniqueFields(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}
func (p *Plan) validate() error {
	if p.Version != 1 || p.Base < 1 || len(p.History) > 12 || len(p.Contract.Routes) > 1000 || len(p.Assignments) > 2000 || len(p.Cohorts) > 64 || p.Parent != "" && !digestPattern.MatchString(p.Parent) {
		return fmt.Errorf("expected desk plan v1, positive baseline, at most 12 history runs, 1000 routes, 2000 assignments and 64 cohorts")
	}
	if _, err := time.Parse(time.DateOnly, p.AsOf); err != nil {
		return fmt.Errorf("as_of requires a UTC date")
	}
	if err := p.Contract.Validate(); err != nil {
		return err
	}
	seen := map[int64]bool{p.Base: true}
	for _, id := range p.History {
		if id <= 0 || seen[id] {
			return fmt.Errorf("history requires distinct positive runs")
		}
		seen[id] = true
	}
	routes := map[string]bool{}
	controls := map[string]bool{}
	for _, r := range p.Contract.Routes {
		routes[r.Path] = true
		for _, code := range config.ReleaseControls() {
			controls[report.ReleaseControlID(p.Contract.TargetOrigin, r.Path, code)] = true
		}
	}
	owned, names := map[string]bool{}, map[string]bool{}
	for _, v := range p.Assignments {
		if !idPattern.MatchString(v.ID) || !controls[v.ID] || owned[v.ID] || !label(v.Owner, 120) || !label(v.Note, 500) || !label(v.Retest, 500) {
			return fmt.Errorf("invalid assignment: use a unique route control ID, owner, note and retest")
		}
		owned[v.ID] = true
	}
	for _, g := range p.Cohorts {
		if names[g.Name] || !label(g.Name, 100) || !label(g.Annotation, 500) || len(g.Paths) == 0 {
			return fmt.Errorf("invalid or duplicate annotated cohort")
		}
		names[g.Name] = true
		paths := map[string]bool{}
		for _, v := range g.Paths {
			if !routes[v] || paths[v] {
				return fmt.Errorf("cohort requires unique paths from the release contract")
			}
			paths[v] = true
		}
	}
	return nil
}

func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// All edits create new plans. A caller never changes a snapshot or rewrites
// the source plan, even if it is the only copy on the reviewer's machine.
func (d *Desk) edited(p Plan) (Plan, error) {
	p.Parent = d.PlanHash
	raw, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	return ParsePlan(raw)
}
func (d *Desk) Assign(a Assignment) (Plan, error) {
	if _, err := d.Explain(a.ID); err != nil {
		return Plan{}, err
	}
	p := d.plan
	p.Assignments = slices.DeleteFunc(slices.Clone(p.Assignments), func(v Assignment) bool { return v.ID == a.ID })
	p.Assignments = append(p.Assignments, a)
	return d.edited(p)
}
func (d *Desk) Waive(id, owner, reason, expires string) (Plan, error) {
	item, err := d.Explain(id)
	if err != nil {
		return Plan{}, err
	}
	if item.State != "open" || expires <= d.AsOf {
		return Plan{}, fmt.Errorf("waivers require an open control and expiry after the review date")
	}
	p := d.plan
	p.Contract.Waivers = slices.DeleteFunc(slices.Clone(p.Contract.Waivers), func(w config.ReleaseWaiver) bool { return w.Code == item.Code && w.Path == item.Path })
	p.Contract.Waivers = append(p.Contract.Waivers, config.ReleaseWaiver{Path: item.Path, Code: item.Code, Owner: owner, Reason: reason, Expires: expires})
	return d.edited(p)
}
