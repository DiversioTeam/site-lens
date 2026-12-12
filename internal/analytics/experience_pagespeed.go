package analytics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// PageSpeed analysis time and the Lighthouse configuration cannot identify
// a field-data collection period or device. Keep those assertions explicit.
type pageSpeedArchive struct {
	Device   string `json:"form_factor"`
	Start    string `json:"period_start"`
	End      string `json:"period_end"`
	Response struct {
		Kind       string               `json:"kind"`
		ID         string               `json:"id"`
		At         string               `json:"analysisUTCTimestamp"`
		Loading    *pageSpeedExperience `json:"loadingExperience"`
		Origin     *pageSpeedExperience `json:"originLoadingExperience"`
		Lighthouse json.RawMessage      `json:"lighthouseResult"`
		Version    json.RawMessage      `json:"version"`
		Captcha    string               `json:"captchaResult"`
	} `json:"response"`
}

type pageSpeedExperience struct {
	ID             string                     `json:"id"`
	InitialURL     string                     `json:"initial_url"`
	OriginFallback bool                       `json:"origin_fallback"`
	Overall        string                     `json:"overall_category"`
	Metrics        map[string]pageSpeedMetric `json:"metrics"`
}

type pageSpeedMetric struct {
	Percentile    *int32 `json:"percentile"`
	Category      string `json:"category"`
	Device        string `json:"formFactor"`
	ID            string `json:"metricId"`
	Median        *int32 `json:"median"`
	Distributions []struct {
		Min        *int32   `json:"min"`
		Max        *int32   `json:"max"`
		Proportion *float64 `json:"proportion"`
	} `json:"distributions"`
}

var psiMetricKey = regexp.MustCompile(`^[A-Z][A-Z_0-9]{0,79}$`)
var errPSI = errors.New("expected 1–128 PageSpeed v5 archives with unique fields and bounded metrics")

// The typed JSON decoder normally accepts a second occurrence of an outer
// key. That could replace an archive or its observation time silently.
func uniquePageSpeedEnvelope(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	var skip json.RawMessage
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		key := strings.ToLower(name)
		if err != nil || !ok || seen[key] || d.Decode(&skip) != nil {
			return false
		}
		seen[key] = true
	}
	return true
}

// Check container sizes and repeated fields before allocating typed slices.
// Opaque Lighthouse results may contain arbitrary JSON including nulls.
// They are discarded and never become measurements or stored data.
func boundedPSI(d *json.Decoder, depth int, field string) bool {
	if depth > 8 {
		return false
	}
	if depth == 3 && (field == "lighthouseResult" || field == "version") {
		var skip json.RawMessage
		return d.Decode(&skip) == nil
	}
	item, err := d.Token()
	if err != nil {
		return false
	}
	if item == nil {
		return field == "percentile"
	}
	token, ok := item.(json.Delim)
	if !ok {
		return true
	}
	limit := 32
	if depth == 0 {
		limit = 128
	}
	if field == "distributions" {
		limit = 16
	}
	seen := map[string]bool{}
	for d.More() {
		if limit == 0 {
			return false
		}
		limit--
		name := ""
		if token == '{' {
			v, err := d.Token()
			key, ok := v.(string)
			id := strings.ToLower(key)
			if err != nil || !ok || seen[id] {
				return false
			}
			seen[id] = true
			name = key
		}
		if !boundedPSI(d, depth+1, name) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func pageSpeedFields(raw []byte, origin string, collected time.Time) ([]seo.FieldObservation, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !utf8.Valid(raw) || !boundedPSI(d, 0, "") || d.Decode(new(any)) != io.EOF {
		return nil, errPSI
	}
	var records []pageSpeedArchive
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&records) != nil || len(records) == 0 || len(records) > 128 {
		return nil, errPSI
	}
	var out []seo.FieldObservation
	for i, rec := range records {
		rows, err := rec.fields(origin, collected)
		if err != nil {
			return nil, fmt.Errorf("PageSpeed record %d: %w", i+1, err)
		}
		out = append(out, rows...)
	}
	return out, nil
}

func psiURL(raw, origin string) (string, error) {
	u, ok := httpURL(raw)
	if !ok || len(raw) > 4096 || strings.ContainsAny(raw, "# \\*\r\n\t") || strings.HasSuffix(u.Host, ":") || strings.Contains(u.Path, "*") {
		return "", errors.New("expected one absolute PageSpeed URL without credentials, patterns or fragments")
	}
	base, err := normalize.Normalize(u.Scheme + "://" + u.Host)
	if err != nil || base != origin {
		return "", errors.New("PageSpeed URL outside the selected run origin")
	}
	key, err := normalize.Normalize(raw)
	if err != nil {
		return "", errors.New("invalid PageSpeed URL")
	}
	return key, nil
}

func (a pageSpeedArchive) fields(origin string, collected time.Time) ([]seo.FieldObservation, error) {
	r := a.Response
	if !validForm(a.Device) || r.Kind != "" && r.Kind != "pagespeedonline#result" || r.Loading == nil && r.Origin == nil {
		return nil, errors.New("require an explicit mobile or desktop device and saved v5 field data")
	}
	page, err := psiURL(r.ID, origin)
	if err != nil {
		return nil, err
	}
	analysis := collected
	if r.At != "" {
		analysis, err = time.Parse(time.RFC3339, r.At)
		if err != nil || analysis.After(collected) {
			return nil, errors.New("invalid PageSpeed analysis timestamp or later than collected_at")
		}
	}
	if a.End > analysis.UTC().Format(time.DateOnly) {
		return nil, errors.New("PageSpeed field window ends after observation")
	}
	base := seo.FieldObservation{Source: "pagespeed", FormFactor: a.Device, Start: a.Start, End: a.End, Scope: "url", URL: page, Availability: "unavailable"}
	if err := validateField(base); err != nil {
		return nil, err
	}
	var out []seo.FieldObservation
	var aggregate *seo.FieldObservation
	for i, block := range []*pageSpeedExperience{r.Loading, r.Origin} {
		if block == nil {
			continue
		}
		if block.InitialURL != "" {
			if _, err := psiURL(block.InitialURL, origin); err != nil {
				return nil, err
			}
		}
		id := ""
		bare := false
		if block.ID != "" {
			id, err = psiURL(block.ID, origin)
			if err != nil {
				return nil, err
			}
			u, _ := httpURL(block.ID)
			bare = u.Path == "" && u.RawQuery == "" && !u.ForceQuery
		} else if len(block.Metrics) > 0 {
			return nil, errors.New("PageSpeed measurements require a response block id")
		}
		// A bare host describes the origin. The separate origin block is
		// always aggregate data, even when the analyzed page is the root.
		fallback := block.OriginFallback || i == 0 && bare
		isOrigin := i == 1 || fallback
		if i == 1 && id != "" && id != origin || i == 0 && id != "" && id != page && !(isOrigin && id == origin) {
			return nil, errors.New("ambiguous PageSpeed URL or origin identity")
		}
		row := base
		if isOrigin {
			row.Scope, row.URL = "origin", origin
			if fallback {
				row.FallbackFor = page
				if i == 0 {
					out = append(out, base)
				}
			}
		}
		if err := block.readMetrics(&row); err != nil {
			return nil, err
		}
		if !isOrigin {
			out = append(out, row)
			continue
		}
		if aggregate != nil {
			// PSI can repeat exactly the same aggregate in both blocks.
			// Never mix disagreeing percentiles from two observations.
			row.FallbackFor = aggregate.FallbackFor
			if row.Availability == "unavailable" {
				continue
			}
			if aggregate.Availability != "unavailable" && !reflect.DeepEqual(*aggregate, row) {
				return nil, errors.New("conflicting PageSpeed origin and fallback measurements")
			}
		}
		aggregate = &row
	}
	if aggregate != nil {
		out = append(out, *aggregate)
	}
	return out, nil
}

// PSI v5 encodes LCP and INP in milliseconds and CLS in hundredths.
// Percentile pointers distinguish an omitted metric from a measured zero.
func (b pageSpeedExperience) readMetrics(row *seo.FieldObservation) error {
	for _, name := range slices.Sorted(maps.Keys(b.Metrics)) {
		m := b.Metrics[name]
		if !psiMetricKey.MatchString(name) || m.ID != "" && m.ID != name || m.Percentile != nil && *m.Percentile < 0 || m.Median != nil && *m.Median < 0 {
			return errors.New("invalid PageSpeed metric or percentile")
		}
		switch strings.ToUpper(m.Device) {
		case "":
		case "MOBILE", "PHONE":
			if row.FormFactor != "mobile" {
				return errors.New("conflicting PageSpeed field device")
			}
		case "DESKTOP":
			if row.FormFactor != "desktop" {
				return errors.New("conflicting PageSpeed field device")
			}
		default:
			return errors.New("unknown PageSpeed field device")
		}
		if err := m.validateDistribution(); err != nil {
			return err
		}
	}
	count := 0
	for _, item := range []struct {
		key    string
		target **float64
		scale  float64
	}{
		{"LARGEST_CONTENTFUL_PAINT_MS", &row.LCP, 1},
		{"INTERACTION_TO_NEXT_PAINT", &row.INP, 1},
		{"EXPERIMENTAL_INTERACTION_TO_NEXT_PAINT", &row.INP, 1},
		{"CUMULATIVE_LAYOUT_SHIFT_SCORE", &row.CLS, 100},
	} {
		v := b.Metrics[item.key].Percentile
		if v == nil {
			continue
		}
		n := float64(*v) / item.scale
		if *item.target != nil {
			if **item.target != n {
				return errors.New("conflicting PageSpeed INP percentiles")
			}
			continue
		}
		*item.target = &n
		count++
	}
	row.Availability = []string{"unavailable", "partial", "partial", "available"}[count]
	return nil
}

func (m pageSpeedMetric) validateDistribution() error {
	var last int32
	var total float64
	complete := true
	for i, part := range m.Distributions {
		var lo int32
		if part.Min != nil {
			lo = *part.Min
		}
		if lo < last || part.Max != nil && *part.Max <= lo || part.Max == nil && i != len(m.Distributions)-1 {
			return errors.New("invalid PageSpeed distribution range")
		}
		if part.Max != nil {
			last = *part.Max
		}
		if part.Proportion == nil {
			complete = false
			continue
		}
		if *part.Proportion < 0 || *part.Proportion > 1 {
			return errors.New("invalid PageSpeed distribution proportion")
		}
		total += *part.Proportion
	}
	if len(m.Distributions) > 0 && complete && math.Abs(total-1) > .001 {
		return errors.New("invalid PageSpeed distribution total")
	}
	return nil
}
