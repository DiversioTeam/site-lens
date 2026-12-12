package analytics

import (
	"encoding/json"
	"strings"
	"testing"
)

const cruxEvidence = `{
	"version":1, "collected_at":"2026-10-01T12:00:00Z",
	"crux_records":[
		{
			"key":{"url":"https://example.test/guide?token=private-value","formFactor":"PHONE"},
			"metrics":{
				"largest_contentful_paint":{"percentiles":{"p75":2800}},
				"interaction_to_next_paint":{"percentiles":{"p75":98}},
				"cumulative_layout_shift":{"percentiles":{"p75":"0.00"}}
			},
			"collectionPeriod":{"firstDate":{"year":2026,"month":9,"day":1},"lastDate":{"year":2026,"month":9,"day":28}}
		}
	],
	"field":[
		{"url":"https://example.test","scope":"origin","fallback_for":"https://example.test/guide","source":"crux","form_factor":"desktop","period_start":"2026-09-01","period_end":"2026-09-28","availability":"partial","lcp_p75_ms":1100,"cls_p75":0.04},
		{"url":"https://example.test/guide","scope":"url","source":"rum","form_factor":"desktop","period_start":"2026-09-01","period_end":"2026-09-30","availability":"unavailable","sample_count":0}
	]
}`

func TestExperienceCrUXMobileDesktopAndMissingSamples(t *testing.T) {
	e, err := ParseExperience([]byte(cruxEvidence), "https://example.test/seed")
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Field) != 3 || e.Field[0].Scope != "origin" || e.Field[0].FallbackFor != "https://example.test/guide" || e.Field[0].INP != nil || e.Field[0].FormFactor != "desktop" {
		t.Fatalf("fallback %+v", e)
	}
	if e.Field[1].SampleCount == nil || *e.Field[1].SampleCount != 0 || e.Field[1].LCP != nil || e.Field[1].Availability != "unavailable" {
		t.Fatalf("missing sample %+v", e.Field[1])
	}
	mobile := e.Field[2]
	if mobile.FormFactor != "mobile" || mobile.SampleCount != nil || *mobile.CLS != 0 || *mobile.LCP != 2800 || *mobile.INP != 98 || mobile.Availability != "available" {
		t.Fatalf("mobile %+v", mobile)
	}
	b, err := json.Marshal(e)
	if err != nil || strings.Contains(string(b), "private-value") {
		t.Fatal("secret reached stored evidence")
	}
}

func TestExperiencePreservesEncodedRoute(t *testing.T) {
	input := strings.ReplaceAll(cruxEvidence, "example.test/guide", "example.test/café/a%2fb")
	e, err := ParseExperience([]byte(input), "https://example.test/")
	if err != nil || e.Field[0].FallbackFor != "https://example.test/caf%C3%A9/a%2Fb" || e.Field[1].URL != e.Field[0].FallbackFor {
		t.Fatalf("URL identities changed on import: %+v, %v", e, err)
	}
}

func TestExperienceRejectsInventedCoverage(t *testing.T) {
	for _, pair := range [][2]string{
		{"PHONE", "TABLET"},
		{"2026-09-28", "2026-09-26"},
		{"https://example.test/guide", "https://other.example.test/guide"},
		{"partial", "available"},
		{"unavailable", "partial"},
		{"sample_count", "unsupported"},
		{"0.04", "-0.01"},
	} {
		if _, err := ParseExperience([]byte(strings.Replace(cruxEvidence, pair[0], pair[1], 1)), "https://example.test/"); err == nil {
			t.Errorf("accepted invalid replacement %v", pair)
		}
	}
	const lab = `{"version":1,"collected_at":"2026-10-01T00:00:00Z","lab":[{"url":"https://example.test/a","template":"offer","form_factor":"mobile","lighthouse_version":"13.8.0","browser_version":"160.0.1.0","budgets":{"lcp_ms":2500,"tbt_ms":200,"cls":0.1},"runs":[{"lcp_ms":10,"tbt_ms":0,"cls":0},{"lcp_ms":20,"tbt_ms":15,"cls":0},{"lcp_ms":4,"tbt_ms":1,"cls":0}],"diagnostics":["scripts"]}]}`
	if _, err := ParseExperience([]byte(lab), "https://example.test"); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []string{
		strings.Replace(lab, `"tbt_ms":0,`, "", 1),
		strings.Replace(lab, `{"lcp_ms":10,"tbt_ms":0,"cls":0},`, "", 1),
		strings.Replace(lab, "scripts", "<script>", 1),
	} {
		if _, err := ParseExperience([]byte(sample), "https://example.test"); err == nil {
			t.Error("missing lab evidence or unexpected diagnostics accepted")
		}
	}
}
