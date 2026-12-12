package analytics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func observationFixture(source, scope, kind, grain string) seo.ObservationSet {
	return seo.ObservationSet{
		ObservationWindow: seo.ObservationWindow{
			ObservationSeries: seo.ObservationSeries{Version: 1, Source: source, PropertyID: "sc-domain:example.com", Scope: scope, Type: kind, Grain: grain, Timezone: "America/Los_Angeles"},
			PeriodStart:       "2026-08-01", PeriodEnd: "2026-08-01",
		},
		Revision: 1, RetrievedAt: "2026-08-04T12:00:00Z", Completeness: "partial",
	}
}

func observationJSON(t *testing.T, s seo.ObservationSet) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestObservationSourcesAndNulls(t *testing.T) {
	s := observationFixture("gsc", "generativeAi", "web", "page")
	raw := []byte(`{"rows":[{"keys":["https://example.com/pricing?token=do-not-store"],"clicks":1,"impressions":4},{"keys":["https://example.com/a"],"clicks":0,"impressions":0,"ctr":0},{"keys":["https://example.com/b"],"clicks":null,"impressions":null}]}`)
	got, err := ParseObservations("example.com", observationJSON(t, s), raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 3 || got.Rows[0].CTR != nil || got.Rows[0].Impressions == nil || *got.Rows[0].Impressions != 0 || got.Rows[1].Clicks != nil || got.Rows[2].Position != nil || got.Rows[2].Query != "" || *got.Rows[2].CTR != .25 {
		t.Fatalf("unexpected measurements %+v", got.Rows)
	}
	if strings.Contains(string(observationJSON(t, got)), "do-not-store") {
		t.Fatal("credential was retained")
	}
	if _, err := ParseSnapshotJSON(observationJSON(t, got), "gsc"); err == nil {
		t.Fatal("legacy import swallowed provider dimensions")
	}

	inspection := observationFixture("inspection", "indexed", "index", "page")
	inspection.InspectionURL = "https://example.com/a"
	doc := []byte(`{"inspectionResult":{"indexStatusResult":{"verdict":"PASS","coverageState":"Indexed","googleCanonical":"https://example.com/b?sig=do-not-store","userCanonical":"https://example.com/a","lastCrawlTime":"2026-07-20T12:00:00Z"},"richResultsResult":{}}}`)
	got, err = ParseObservations("example.com", observationJSON(t, inspection), doc)
	if err != nil || got.Rows[0].Inspection.Verdict != "PASS" || !strings.Contains(got.Rows[0].Inspection.GoogleCanonical, "redacted-") || got.Rows[0].Inspection.UserCanonical != inspection.InspectionURL {
		t.Fatalf("inspection: %+v %v", got, err)
	}

	bing := observationFixture("bing", "ai", "citations", "query")
	got, err = ParseObservations("example.com", observationJSON(t, bing), []byte("Grounding Query,Total Citations,Citation Share\nquestion,17,12.5%\n"))
	if err != nil || *got.Rows[0].Citations != 17 || *got.Rows[0].CitationShare != .125 || got.Rows[0].Clicks != nil {
		t.Fatalf("Bing: %+v %v", got, err)
	}
	web := observationFixture("web", "visits", "aggregate", "page_source")
	got, err = ParseObservations("example.com", observationJSON(t, web), []byte("Landing Page,Session Source,Sessions,Key Events,Active Users\nhttps://example.com/a,chatgpt.com,10,2.5,\n"))
	if err != nil || *got.Rows[0].Sessions != 10 || *got.Rows[0].KeyEvents != 2.5 || got.Rows[0].ActiveUsers != nil {
		t.Fatalf("web: %+v %v", got, err)
	}
}

func TestObservationRejectsInvalidProviderCombinations(t *testing.T) {
	template := observationFixture("gsc", "generativeAi", "web", "property")
	for _, mutate := range []func(*seo.ObservationSet){
		func(s *seo.ObservationSet) { s.PropertyID = "sc-domain:other.example" },
		func(s *seo.ObservationSet) { s.PropertyID = "https://example.com.bad.invalid/" },
		func(s *seo.ObservationSet) { s.PeriodStart = "2026-05-17" },
		func(s *seo.ObservationSet) { s.Grain = "query" },
		func(s *seo.ObservationSet) { s.Filters = map[string]string{"query": "something"} },
		func(s *seo.ObservationSet) { s.Type = "news" },
		func(s *seo.ObservationSet) { s.Rows[0].Position = new(2.0) },
		func(s *seo.ObservationSet) { s.Rows[0].Sessions = new(int64(1)) },
		func(s *seo.ObservationSet) { s.Rows[0].Impressions = new(int64(-1)) },
		func(s *seo.ObservationSet) { s.Rows[0].Query = "something" },
		func(s *seo.ObservationSet) { s.Rows = append(s.Rows, s.Rows[0]) },
		func(s *seo.ObservationSet) { s.RetrievedAt = "invalid" },
		func(s *seo.ObservationSet) { s.Timezone = "UTC" },
	} {
		s := template
		s.Rows = []seo.Observation{{ObservationMetrics: seo.ObservationMetrics{Clicks: new(int64(2)), Impressions: new(int64(4))}}}
		mutate(&s)
		if _, err := ParseObservations("example.com", observationJSON(t, s), nil); err == nil {
			t.Errorf("accepted invalid dataset %s", observationJSON(t, s))
		}
	}
}

func TestObservationComparisonByKey(t *testing.T) {
	base := seo.StoredObservations{ID: 1, SiteID: 1, ObservationSet: observationFixture("gsc", "generativeAi", "web", "page")}
	page := func(u string, n *int64) seo.Observation {
		return seo.Observation{ObservationKey: seo.ObservationKey{Page: u}, ObservationMetrics: seo.ObservationMetrics{Clicks: n}}
	}
	base.Rows = []seo.Observation{page("/a", new(int64(2))), page("/b", nil), page("/d", new(int64(9)))}
	target := base
	target.ID = 2
	target.PeriodStart = "2026-08-02"
	target.PeriodEnd = target.PeriodStart
	target.Rows = []seo.Observation{page("/a", new(int64(3))), page("/b", new(int64(2))), page("/c", new(int64(8)))}
	d, err := CompareObservations(base, target)
	if err != nil || len(d.Rows) != 4 || *d.Rows[0].Measures.Clicks != 1 || d.Rows[1].Measures.Clicks != nil || d.Rows[2].State != "target_only" || d.Rows[3].State != "base_only" {
		t.Fatalf("delta %+v %v", d, err)
	}
	for _, mutate := range []func(*seo.StoredObservations){
		func(s *seo.StoredObservations) { s.Scope = "overall" },
		func(s *seo.StoredObservations) { s.PeriodStart = base.PeriodStart },
		func(s *seo.StoredObservations) { s.PeriodEnd = "2026-08-03" },
		func(s *seo.StoredObservations) { s.SiteID = 3 },
		func(s *seo.StoredObservations) { s.Filters = map[string]string{"device": "MOBILE"} },
	} {
		s := target
		mutate(&s)
		if _, err := CompareObservations(base, s); err == nil {
			t.Fatalf("accepted incompatible target %+v", s)
		}
	}
}

func testGoogleTime() time.Time { return time.Date(2026, time.August, 1, 14, 0, 0, 0, time.UTC) }

type recordingGoogleTransport func(*http.Request) (*http.Response, error)

func (f recordingGoogleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGoogleReadOnlyClientsAndOfflineParity(t *testing.T) {
	for _, inspection := range []bool{false, true} {
		s := observationFixture("gsc", "generativeAi", "web", "page")
		s.Filters = map[string]string{"device": "MOBILE"}
		result := `{"rows":[{"keys":["https://example.com/a"],"clicks":2,"impressions":20}]}`
		if inspection {
			s = observationFixture("inspection", "indexed", "index", "page")
			s.InspectionURL = "https://example.com/a"
			result = `{"inspectionResult":{"indexStatusResult":{"verdict":"PASS"}}}`
		}
		expected, err := ParseObservations("example.com", observationJSON(t, s), []byte(result))
		if err != nil {
			t.Fatal(err)
		}
		s.RetrievedAt = ""
		calls := 0
		g := googleReader{token: "opaque", now: testGoogleTime, transport: recordingGoogleTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			var body map[string]any
			if req.Method != "POST" || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "Bearer opaque" || json.NewDecoder(req.Body).Decode(&body) != nil {
				t.Fatalf("bad request")
			}
			if inspection {
				if req.URL.Host != "searchconsole.googleapis.com" || req.URL.Path != "/v1/urlInspection/index:inspect" || body["inspectionUrl"] != s.InspectionURL {
					t.Errorf("invalid inspection: %+v %v", req.URL, body)
				}
			} else if req.URL.Host != "www.googleapis.com" || !strings.HasSuffix(req.URL.Path, "/searchAnalytics/query") || body["scope"] != "generativeAi" || body["rowLimit"] != float64(MaxObservationRows) || body["dimensionFilterGroups"] == nil {
				t.Errorf("invalid search request: %+v %v", req.URL, body)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
		})}
		got, err := g.Fetch(context.Background(), "example.com", observationJSON(t, s))
		if err != nil || calls != 1 || got.RetrievedAt == "" {
			t.Fatalf("fetch: %v %d %+v", err, calls, got)
		}
		if inspection {
			s.PeriodStart = "2026-07-01"
			s.PeriodEnd = s.PeriodStart
			if _, err := g.Fetch(context.Background(), "example.com", observationJSON(t, s)); err == nil || calls != 1 {
				t.Fatal("accepted historical URL Inspection fetch")
			}
		}
		got.RetrievedAt = expected.RetrievedAt
		if !reflect.DeepEqual(expected, got) {
			t.Fatalf("file differs from API, got %+v expected %+v", got, expected)
		}
	}
}

func TestGoogleReadRejectsRedirectQuotaAndInvalidManifest(t *testing.T) {
	s := observationFixture("gsc", "overall", "web", "property")
	s.RetrievedAt = ""
	for _, status := range []int{302, 429, 503} {
		calls := 0
		g := googleReader{token: "opaque", now: testGoogleTime, transport: recordingGoogleTransport(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.org/"}}, Body: io.NopCloser(strings.NewReader("private-response"))}, nil
		})}
		if _, err := g.Fetch(context.Background(), "example.com", observationJSON(t, s)); err == nil || strings.Contains(err.Error(), "private-response") || calls != 1 {
			t.Fatalf("status %d: calls %d %v", status, calls, err)
		}
		if _, err := g.Fetch(context.Background(), "wrong.example", observationJSON(t, s)); err == nil || calls != 1 {
			t.Fatal("mismatched property fetched")
		}
	}
}

func TestSearchAggregationPropertyAndResponseBounds(t *testing.T) {
	s := observationFixture("gsc", "overall", "web", "property")
	out, err := ParseObservations("example.com", observationJSON(t, s), []byte(`{"responseAggregationType":"byProperty","rows":[{"clicks":6,"impressions":60,"ctr":0.1,"position":2.5}]}`))
	if err != nil || out.Aggregation != "byProperty" || *out.Rows[0].Position != 2.5 || out.URLMappingVersion == "" {
		t.Fatalf("bad aggregation %+v %v", out, err)
	}
	s.Aggregation = "byPage"
	if _, err := ParseObservations("example.com", observationJSON(t, s), []byte(`{"responseAggregationType":"byProperty","rows":[]}`)); err == nil {
		t.Fatal("conflicting aggregation accepted")
	}
	s.PropertyID = "sc-domain:com"
	if _, err := ParseObservations("example.com", observationJSON(t, s), []byte(`{"rows":[]}`)); err == nil {
		t.Fatal("public suffix accepted as a property")
	}
	if _, err := ReadExport(io.LimitReader(zeroReader{}, MaxExportBytes+1)); err == nil {
		t.Fatal("oversized export accepted")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestSearchCountsFromGoogleJSON(t *testing.T) {
	set := observationFixture("gsc", "generativeAi", "web", "property")
	rows, err := searchRows(&set, []byte(`{"rows":[{"clicks":3.0,"impressions":3.0e1}]}`))
	if err != nil || len(rows) != 1 || *rows[0].Clicks != 3 || *rows[0].Impressions != 30 {
		t.Fatalf("whole counts: %v %v", rows, err)
	}
	if _, err = searchRows(&set, []byte(`{"rows":[{"clicks":2.5}]}`)); err == nil {
		t.Fatal("fractional clicks accepted")
	}
}
