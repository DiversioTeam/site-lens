package analytics

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type collectionDate struct{ Year, Month, Day int }

// cruxField accepts the record object in a CrUX queryRecord response.
// Omit histograms and any other provider data from local storage. Google
// encodes CLS as a string but LCP and INP as numeric values.
func cruxField(raw []byte) (seo.FieldObservation, error) {
	var rec struct {
		Key              struct{ URL, Origin, FormFactor string }
		CollectionPeriod struct{ FirstDate, LastDate collectionDate }
		Metrics          map[string]struct{ Percentiles struct{ P75 *json.Number } }
	}
	var row seo.FieldObservation
	if err := json.Unmarshal(raw, &rec); err != nil {
		return row, fmt.Errorf("invalid CrUX record")
	}
	if (rec.Key.URL == "") == (rec.Key.Origin == "") {
		return row, fmt.Errorf("expected one URL or origin")
	}
	row.Source = "crux"
	row.Scope, row.URL = "url", rec.Key.URL
	if rec.Key.Origin != "" {
		row.Scope, row.URL = "origin", rec.Key.Origin
	}
	switch rec.Key.FormFactor {
	case "PHONE":
		row.FormFactor = "mobile"
	case "DESKTOP":
		row.FormFactor = "desktop"
	default:
		return row, fmt.Errorf("expected PHONE or DESKTOP")
	}
	date := func(d collectionDate) string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }
	row.Start = date(rec.CollectionPeriod.FirstDate)
	row.End = date(rec.CollectionPeriod.LastDate)
	count := 0
	for _, metric := range []struct {
		key string
		dst **float64
	}{
		{"largest_contentful_paint", &row.LCP},
		{"interaction_to_next_paint", &row.INP},
		{"cumulative_layout_shift", &row.CLS},
	} {
		value := rec.Metrics[metric.key].Percentiles.P75
		if value == nil {
			continue
		}
		n, err := strconv.ParseFloat(value.String(), 64)
		if err != nil {
			return row, fmt.Errorf("invalid %s percentile", metric.key)
		}
		*metric.dst = &n
		count++
	}
	row.Availability = []string{"unavailable", "partial", "partial", "available"}[count]
	return row, nil
}
