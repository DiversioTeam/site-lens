package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	axeRuleID       = regexp.MustCompile(`^[a-z][a-z0-9-]{0,79}$`)
	axeComponent    = regexp.MustCompile(`^[a-f0-9]{24}$`)
	axeCriterion    = regexp.MustCompile(`^[1-4]\.[1-5]\.\d{1,2}$`)
	axeVersion      = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	experienceState = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
)

// ValidateAxeScan validates the worker-owned fields only. URL binding stays
// with the caller, who has the authoritative response identity.
func ValidateAxeScan(scan seo.AxeScan) error {
	if !experienceState.MatchString(scan.State) || !axeVersion.MatchString(scan.Version) || scan.PassedRules < 0 || scan.PassedRules > 1000 || len(scan.Findings) > 2000 || scan.Findings == nil {
		return fmt.Errorf("invalid axe state, version or coverage")
	}
	for _, f := range scan.Findings {
		if !axeRuleID.MatchString(f.Rule) || !axeComponent.MatchString(f.Component) || !slices.Contains([]string{"critical", "serious", "moderate", "minor", "unknown"}, f.Impact) || !slices.Contains([]string{"violation", "needs_review"}, f.Result) || f.Nodes <= 0 || f.Nodes > 2000 || len(f.Criteria) > 20 {
			return fmt.Errorf("invalid axe finding")
		}
		for _, criterion := range f.Criteria {
			if !axeCriterion.MatchString(criterion) {
				return fmt.Errorf("invalid WCAG criterion")
			}
		}
	}
	return nil
}

var browserVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`)

// ParseExperience validates and redacts all URLs at import, before any
// observations reach storage. Field evidence may refer to a URL omitted by a
// crawl budget. Bind the evidence to the same origin, without fabricating a hit.
func ParseExperience(raw []byte, baseURL string) (seo.ExperienceEvidence, error) {
	var input struct {
		seo.ExperienceEvidence
		CrUX      []json.RawMessage `json:"crux_records"`
		PageSpeed json.RawMessage   `json:"pagespeed_records"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > MaxExportBytes || d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		return seo.ExperienceEvidence{}, fmt.Errorf("expected one experience evidence file with known fields")
	}
	e := input.ExperienceEvidence
	for i, raw := range input.CrUX {
		row, err := cruxField(raw)
		if err != nil {
			return e, fmt.Errorf("CrUX record %d: %w", i+1, err)
		}
		e.Field = append(e.Field, row)
	}
	collected, err := time.Parse(time.RFC3339, e.CollectedAt)
	if e.Version != 1 || err != nil {
		return e, fmt.Errorf("experience requires version 1, collected_at in RFC3339 and 1–10000 observations")
	}
	base, ok := httpURL(baseURL)
	if !ok {
		return e, fmt.Errorf("invalid run origin")
	}
	origin, err := normalize.Normalize(base.Scheme + "://" + base.Host)
	if err != nil {
		return e, fmt.Errorf("invalid run origin")
	}
	if len(input.PageSpeed) > 0 {
		if !uniquePageSpeedEnvelope(raw) {
			return e, errPSI
		}
		fields, err := pageSpeedFields(input.PageSpeed, origin, collected)
		if err != nil {
			return e, err
		}
		e.Field = append(e.Field, fields...)
	}
	if n := len(e.Field) + len(e.Lab) + len(e.Axe) + len(e.Manual); n < 1 || n > 10000 {
		return e, fmt.Errorf("experience requires 1–10000 observations")
	}
	bind := func(raw *string, originOnly bool) bool {
		u, ok := httpURL(*raw)
		if !ok || strings.Contains(*raw, "#") {
			return false
		}
		actual, err := normalize.Normalize(u.Scheme + "://" + u.Host)
		if err != nil || actual != origin {
			return false
		}
		if originOnly {
			if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery {
				return false
			}
			*raw = origin
			return true
		}
		*raw, err = normalize.Normalize(*raw)
		return err == nil
	}
	for i := range e.Field {
		f := &e.Field[i]
		if !bind(&f.URL, f.Scope == "origin") || f.FallbackFor != "" && (f.Scope != "origin" || !bind(&f.FallbackFor, false)) {
			return e, fmt.Errorf("field %d: URL or fallback outside the selected run origin", i+1)
		}
		if err := validateField(*f); err != nil {
			return e, fmt.Errorf("field %d: %w", i+1, err)
		}
		if f.Source == "pagespeed" && f.End > collected.UTC().Format(time.DateOnly) {
			return e, fmt.Errorf("field %d: PageSpeed period ends after collection", i+1)
		}
	}
	for i := range e.Lab {
		l := &e.Lab[i]
		if !bind(&l.URL, false) || !experienceState.MatchString(l.Template) || !browserVersion.MatchString(l.Browser) ||
			!axeVersion.MatchString(l.Engine) || !validForm(l.FormFactor) || len(l.Runs) < 3 || len(l.Runs) > 15 || !validLabMetrics(l.Budgets) {
			return e, fmt.Errorf("lab %d: require an in-origin URL, template, browser and Lighthouse versions, device, budgets and 3–15 runs", i+1)
		}
		for _, run := range l.Runs {
			if !validLabMetrics(run) {
				return e, fmt.Errorf("lab %d: expected non-negative LCP, TBT and CLS for each run", i+1)
			}
		}
		for _, v := range l.Diagnostics {
			if !slices.Contains([]string{"images", "scripts", "layout_shift", "blocking_resources"}, v) {
				return e, fmt.Errorf("lab %d: invalid diagnostic category", i+1)
			}
		}
		if len(l.Resources) > 100 {
			return e, fmt.Errorf("lab %d: at most 100 resource examples", i+1)
		}
		for j := range l.Resources {
			asset := &l.Resources[j]
			if !bind(&asset.URL, false) || !slices.Contains([]string{"script", "stylesheet", "image"}, asset.Kind) || asset.MaxBytes < 0 {
				return e, fmt.Errorf("lab %d: invalid resource example", i+1)
			}
		}
		slices.Sort(l.Diagnostics)
		l.Diagnostics = slices.Compact(l.Diagnostics)
	}
	for i := range e.Axe {
		scan := &e.Axe[i]
		if !bind(&scan.URL, false) {
			return e, fmt.Errorf("axe scan %d: URL outside selected run origin", i+1)
		}
		if err := ValidateAxeScan(*scan); err != nil {
			return e, fmt.Errorf("axe scan %d: %w", i+1, err)
		}
	}
	for i := range e.Manual {
		c := &e.Manual[i]
		if !bind(&c.URL, false) || !experienceState.MatchString(c.State) || !slices.Contains(ManualTasks(), c.Check) ||
			!slices.Contains([]string{"pass", "fail", "needs_review", "not_applicable"}, c.Result) {
			return e, fmt.Errorf("manual check %d: invalid URL, state, check or result", i+1)
		}
	}
	return e, nil
}

func ManualTasks() []string { return []string{"keyboard", "focus", "zoom", "screen_reader", "forms"} }

func validForm(form string) bool { return form == "mobile" || form == "desktop" }

func validLabMetrics(m seo.LabMetrics) bool {
	return m.LCP != nil && *m.LCP >= 0 && m.TBT != nil && *m.TBT >= 0 && m.CLS != nil && *m.CLS >= 0
}

func validateField(f seo.FieldObservation) error {
	if (f.Source != "crux" && f.Source != "rum" && f.Source != "pagespeed") || (f.Scope != "url" && f.Scope != "origin") || !validForm(f.FormFactor) {
		return fmt.Errorf("invalid source, scope or form factor")
	}
	start, err := time.Parse(time.DateOnly, f.Start)
	end, endErr := time.Parse(time.DateOnly, f.End)
	if err != nil || endErr != nil || start.After(end) || (f.Source == "crux" || f.Source == "pagespeed") && end.Sub(start) != 27*24*time.Hour {
		return fmt.Errorf("invalid collection window (CrUX uses 28 inclusive days)")
	}
	count := 0
	for _, v := range []*float64{f.LCP, f.INP, f.CLS} {
		if v != nil {
			if *v < 0 {
				return fmt.Errorf("negative field measurement")
			}
			count++
		}
	}
	if f.SampleCount != nil && (*f.SampleCount < 0 || *f.SampleCount == 0 && count > 0) {
		return fmt.Errorf("inconsistent sample count")
	}
	if (count == 0 && f.Availability == "unavailable") || (count > 0 && count < 3 && f.Availability == "partial") || (count == 3 && f.Availability == "available") {
		return nil
	}
	return fmt.Errorf("availability does not match measured p75 values")
}
