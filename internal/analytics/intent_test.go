package analytics

import (
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func intentExample(t *testing.T, stem string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/review/" + stem + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestIntentContractRejectsAmbiguousDecisions(t *testing.T) {
	raw := string(intentExample(t, "intent"))
	const origin = "https://example.org/"
	p, err := ParseIntentPlan([]byte(raw), origin)
	if err != nil || p.Reviews[0].Left.URL != origin+"setup/" {
		t.Fatalf("valid plan %+v, %v", p, err)
	}
	for _, edit := range [][2]string{
		{`"version": 1`, `"version": 2`}, {`"version": 1`, `"version": 1,"version":1`}, {`"version": 1`, `"version": 1,"VERSION":1`},
		{`"query":`, `"extra":1,"query":`}, {`"observation_id": 1`, `"observation_id": 0`}, {`"observation_id": 1`, `"observation_id": null`},
		{"Documentation", ""}, {"After deployment crawl both routes and compare the same query and device over a new equivalent window.", " "},
		{"/setup/", "https://other.example.org/"}, {"/setup/", "https://example.org.other.test/"}, {"/setup/", "//elsewhere.example/"}, {"/setup/", "/setup/?token=value"},
		{"/setup/", "/install/"}, {"/setup/", "/setup/#jump"}, {"/setup/", "/about/../setup/"}, {"/setup/", "https://name@example.org/"},
		{`"owner":`, `"approved_variant":true,"owner":`}, {`"owner":`, `"variant_reason":"optional","owner":`},
	} {
		v := strings.Replace(raw, edit[0], edit[1], 1)
		if _, err := ParseIntentPlan([]byte(v), origin); err == nil {
			t.Errorf("accepted %q", edit)
		}
	}
	for _, v := range []string{raw + "{}", strings.Repeat(" ", 256<<10) + raw} {
		if _, err := ParseIntentPlan([]byte(v), origin); err == nil {
			t.Fatal("invalid envelope")
		}
	}
}

func TestIntentDemandRequiresSingleQueryAndSupportsUnknown(t *testing.T) {
	const domain = "example.org"
	p, err := ParseIntentPlan(intentExample(t, "intent"), "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	raw := intentExample(t, "intent-observations")
	load := func() seo.StoredObservations {
		s, err := ParseObservations(domain, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return seo.StoredObservations{ID: 1, SiteID: 1, ObservationSet: s}
	}
	check := func(s seo.StoredObservations, expected string) seo.IntentDemand {
		t.Helper()
		items, err := IntentDemand(domain, normalize.Version, s, p.Reviews)
		if expected == "" {
			if err == nil {
				t.Errorf("accepted incompatible observations %+v", s)
			}
			return seo.IntentDemand{}
		}
		r := items["installation"]
		if err != nil || r.State != expected {
			t.Fatalf("expected %s:%+v %v", expected, r, err)
		}
		return r
	}
	s := load()
	if d := check(s, "shared_impressions"); *d.Left.Impressions != 240 || *d.Right.Clicks != 9 {
		t.Fatal(d)
	}
	s.Completeness = "partial"
	check(s, "shared_impressions")
	s.Rows[0].Impressions = new(int64(0))
	s.Rows[0].Clicks = new(int64(0))
	if d := check(s, "zero_on_one_or_both"); d.Right.Impressions == nil || *d.Right.Impressions != 0 {
		t.Fatal("measured zero lost")
	}
	s.Rows[0].Impressions = nil
	if d := check(s, "impressions_unavailable"); d.Right.Impressions != nil {
		t.Fatal("invented observations")
	}
	s.Rows = s.Rows[1:]
	if d := check(s, "page_missing"); d.Right.State != "page_missing" || d.Right.Impressions != nil {
		t.Fatal("missing was not unknown")
	}
	for _, status := range []string{"suppressed", "unknown"} {
		s = load()
		s.Completeness = status
		if d := check(s, status); d.Left.Impressions != nil || d.Right.Clicks != nil {
			t.Fatal("suppressed data exposed")
		}
	}
	for _, change := range []func(*seo.StoredObservations){
		func(s *seo.StoredObservations) { s.Scope = "generativeAi" },
		func(s *seo.StoredObservations) { s.Source = "bing" },
		func(s *seo.StoredObservations) { s.Grain = "query" },
		func(s *seo.StoredObservations) { s.Grain = "property" },
		func(s *seo.StoredObservations) { s.Aggregation = "byProperty" },
		func(s *seo.StoredObservations) { s.Aggregation = "" },
		func(s *seo.StoredObservations) { s.Type = "image" },
		func(s *seo.StoredObservations) { s.Filters["query"] = "different" },
		func(s *seo.StoredObservations) { s.Filters["page"] = "https://example.org/setup/" },
		func(s *seo.StoredObservations) { s.Filters = nil },
		func(s *seo.StoredObservations) { s.PropertyID = "https://other.test/" },
		func(s *seo.StoredObservations) { s.URLMappingVersion = "url-v1" },
		func(s *seo.StoredObservations) { s.ID = 17 },
		func(s *seo.StoredObservations) { s.Rows[0].Page = "https://example.org/setup/#alias" },
		func(s *seo.StoredObservations) { s.Rows[0].Page = s.Rows[1].Page },
		func(s *seo.StoredObservations) { s.Rows[0].Clicks = new(int64(-1)) },
	} {
		s = load()
		change(&s)
		check(s, "")
	}
}
