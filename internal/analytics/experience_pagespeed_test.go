package analytics_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const psiSite = "https://example.org/"
const psiPage = psiSite + "guide/"

func psiFile(response string) string {
	return `{"version":1,"collected_at":"2026-10-01T12:00:00Z","pagespeed_records":[{"form_factor":"mobile","period_start":"2026-09-01","period_end":"2026-09-28","response":{"id":"https://example.org/guide/",` + response + `}}]}`
}

func TestExperiencePageSpeedFieldAndOriginReplay(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/experience/pagespeed.json")
	if err != nil {
		t.Fatal(err)
	}
	e, err := analytics.ParseExperience(raw, psiSite)
	if err != nil || len(e.Field) != 4 || len(e.Lab) != 0 {
		t.Fatalf("bad PSI archive: %+v, %v", e, err)
	}
	url, origin, unknown, fallback := e.Field[0], e.Field[1], e.Field[2], e.Field[3]
	if url.URL != psiPage || url.Source != "pagespeed" || url.Scope != "url" || url.FormFactor != "mobile" || url.Start != "2026-09-01" || url.End != "2026-09-28" || url.Availability != "available" || *url.LCP != 2700 || *url.INP != 180 || *url.CLS != .08 || url.SampleCount != nil {
		t.Fatalf("URL metrics %+v", url)
	}
	if origin.URL != psiSite || origin.Scope != "origin" || origin.FallbackFor != "" || origin.Availability != "available" || *origin.LCP != 1800 || *origin.CLS != 0 {
		t.Fatalf("origin %+v", origin)
	}
	if unknown.URL != psiPage || unknown.Scope != "url" || unknown.FormFactor != "desktop" || unknown.Availability != "unavailable" || unknown.CLS != nil || unknown.LCP != nil || unknown.INP != nil {
		t.Fatalf("fabricated URL availability %+v", unknown)
	}
	if fallback.URL != psiSite || fallback.FallbackFor != psiPage || fallback.Scope != "origin" || fallback.FormFactor != "desktop" || fallback.Availability != "partial" || fallback.INP != nil || *fallback.CLS != .09 {
		t.Fatalf("lost URL fallback marker %+v", fallback)
	}
	path := filepath.Join(t.TempDir(), "experience.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, err := db.CreateProject("fixture", "Fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.CreateSite(p.ID, psiSite, "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(s.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = db.SaveExperience(run.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	sets, err := ro.Experience(run.ID)
	if err != nil || len(sets) != 1 || !reflect.DeepEqual(sets[0], e) {
		t.Fatalf("stored evidence changed: %+v %v", sets, err)
	}
	summary := report.SummarizeExperience(sets)
	if summary.Field[0].Result != "above_target" || summary.Field[1].Result != "good" || summary.Field[2].Result != "unknown" || summary.Field[3].Result != "unknown" {
		t.Fatalf("incorrect scoring %+v", summary.Field)
	}
	for _, s := range []string{report.ExperienceMarkdown(summary), string(report.ExperienceHTML(summary))} {
		if !strings.Contains(s, "pagespeed") || !strings.Contains(s, "fallback for") || !strings.Contains(s, "0.08") {
			t.Fatal("missing field provenance", s)
		}
	}
}

func TestExperiencePageSpeedHandlesMissingZeroAndOpaqueLabData(t *testing.T) {
	read := func(response string) []seo.FieldObservation {
		t.Helper()
		e, err := analytics.ParseExperience([]byte(psiFile(response)), psiSite)
		if err != nil || len(e.Lab) != 0 {
			t.Fatalf("archive %s: %v", response, err)
		}
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "private-value") || strings.Contains(string(raw), "lighthouseResult") {
			t.Fatal("retained dropped fields")
		}
		return e.Field
	}
	lab := `"lighthouseResult":{"configSettings":{"formFactor":"desktop"},"audits":{"private-value":{"score":null,"numericValue":9999}}},`
	rows := read(lab + `"loadingExperience":{"initial_url":"https://example.org/guide/?token=private-value","id":"https://example.org/guide/","metrics":{"FIRST_INPUT_DELAY_MS":{"percentile":20},"FIRST_CONTENTFUL_PAINT_MS":{"percentile":300},"INTERACTION_TO_NEXT_PAINT":{"percentile":null},"CUMULATIVE_LAYOUT_SHIFT_SCORE":{"percentile":0}}}`)
	if len(rows) != 1 || rows[0].FormFactor != "mobile" || rows[0].LCP != nil || rows[0].INP != nil || *rows[0].CLS != 0 || rows[0].Availability != "partial" {
		t.Fatalf("inferred lab or diagnostic value: %+v", rows)
	}
	rows = read(`"loadingExperience":{},"originLoadingExperience":{"id":"https://example.org","metrics":{"EXPERIMENTAL_INTERACTION_TO_NEXT_PAINT":{"percentile":220},"INTERACTION_TO_NEXT_PAINT":{"percentile":220}}}`)
	if len(rows) != 2 || rows[0].Availability != "unavailable" || rows[1].Scope != "origin" || rows[1].FallbackFor != "" || *rows[1].INP != 220 || rows[1].Availability != "partial" {
		t.Fatalf("lost empty block or counted INP twice %+v", rows)
	}
	rows = read(`"originLoadingExperience":{"id":"https://example.org/","metrics":{"EXPERIMENTAL_INTERACTION_TO_NEXT_PAINT":{"percentile":240}}}`)
	if len(rows) != 1 || rows[0].Scope != "origin" || *rows[0].INP != 240 {
		t.Fatalf("invented URL observation %+v", rows)
	}
	const aggregate = `{"id":"https://example.org","metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":0}}}`
	for _, extra := range []string{aggregate, `{"id":"https://example.org/guide/","origin_fallback":true,"metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":0}}}`, `{"origin_fallback":true}`} {
		rows = read(`"loadingExperience":` + extra + `,"originLoadingExperience":` + aggregate)
		if len(rows) != 2 || rows[0].Availability != "unavailable" || rows[1].Scope != "origin" || *rows[1].INP != 0 || rows[1].FallbackFor != psiPage {
			t.Fatalf("duplicated or misattributed aggregate %+v", rows)
		}
	}
}

func TestExperiencePageSpeedRejectsInvalidScopeAndMeasurements(t *testing.T) {
	const block = `"loadingExperience":{"id":"https://example.org/guide/","initial_url":"https://example.org/old/","metrics":{"LARGEST_CONTENTFUL_PAINT_MS":{"percentile":2500},"INTERACTION_TO_NEXT_PAINT":{"percentile":200},"CUMULATIVE_LAYOUT_SHIFT_SCORE":{"percentile":10}}}`
	input := psiFile(block)
	reject := func(raw string) {
		t.Helper()
		if _, err := analytics.ParseExperience([]byte(raw), psiSite); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("accepted malformed PSI or leaked credential: %.200s", raw)
		}
	}
	for _, change := range [][2]string{
		{`"form_factor":"mobile",`, ``}, {`"mobile"`, `"tablet"`}, {`"mobile"`, `"mobile","form_factor":"desktop"`},
		{`"period_start":"2026-09-01",`, ``}, {`"period_end":"2026-09-28",`, ``}, {`2026-09-01`, `2026-08-31`}, {`2026-09-28`, `2026-09-31`}, {`2026-10-01`, `2026-09-27`},
		{`"loadingExperience":`, `"analysisUTCTimestamp":"bad","loadingExperience":`}, {`"loadingExperience":`, `"analysisUTCTimestamp":"2026-10-03T00:00:00Z","loadingExperience":`},
		{`"loadingExperience":`, `"analysisUTCTimestamp":"2026-09-20T00:00:00Z","loadingExperience":`},
		{`"pagespeed_records":`, `"pagespeed_records":[],"pagespeed_records":`},
		{`"loadingExperience":`, `"unknown":true,"loadingExperience":`},
		{`"loadingExperience":`, `"loadingExperience":{},"loadingExperience":`},
		{`"loadingExperience":`, `"kind":"other","loadingExperience":`},
		{`"loadingExperience":{"id":"https://example.org/guide/"`, `"loadingExperience":{"id":"https://example.org/other/"`},
		{`"loadingExperience":{"id":"https://example.org/guide/"`, `"loadingExperience":{"id":"https://other.example/guide/"`},
		{"https://example.org/guide/", "https://other.example/"}, {"https://example.org/old/", "https://other.example/old/"}, {"https://example.org/old/", "http://example.org/old/"}, {"https://example.org/old/", "https://user:private-value@example.org/"},
		{"https://example.org/old/", "https://example.org:444/old/"}, {"https://example.org/old/", "https://example.org/*"}, {"https://example.org/old/", "https://example.org/old/#fragment"},
		{`"percentile":2500`, `"percentile":-1`}, {`"percentile":2500`, `"percentile":2500.05`}, {`"percentile":2500`, `"percentile":"2500"`}, {`"percentile":2500`, `"percentile":2147483648`},
		{`"percentile":10`, `"percentile":0.1`}, {`"percentile":10`, `"percentile":10,"formFactor":"DESKTOP"`}, {`"percentile":10`, `"percentile":10,"formFactor":"TABLET"`},
		{`"percentile":10`, `"percentile":10,"metricId":"LARGEST_CONTENTFUL_PAINT_MS"`}, {`"percentile":10`, `"percentile":10,"percentile":2`},
		{`"percentile":10`, `"percentile":10,"distributions":[{"min":10,"max":5}]`},
		{`"percentile":10`, `"percentile":10,"distributions":[{"min":0,"max":10,"proportion":-1}]`},
		{`"percentile":10`, `"percentile":10,"distributions":[{"min":0,"max":10,"proportion":0.8},{"min":10,"proportion":0.3}]`},
		{`"metrics":{`, `"metrics":{"EXPERIMENTAL_INTERACTION_TO_NEXT_PAINT":{"percentile":300},`},
	} {
		bad := strings.Replace(input, change[0], change[1], 1)
		if bad == input {
			t.Fatal("fixture edit not applied", change)
		}
		reject(bad)
	}
	for _, bad := range []string{
		`"lighthouseResult":{"configSettings":{"formFactor":"mobile"}}`,
		`"originLoadingExperience":{"id":"https://example.org/guide/"}`,
		`"originLoadingExperience":{"id":"https://outside.example"}`,
		`"loadingExperience":{"metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":200}}}`,
		`"loadingExperience":{"origin_fallback":true,"id":"https://example.org","metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":200}}},"originLoadingExperience":{"id":"https://example.org","metrics":{"INTERACTION_TO_NEXT_PAINT":{"percentile":300}}}`,
	} {
		reject(psiFile(bad))
	}
	reject(strings.Replace(input, `"pagespeed_records":[`, `"pagespeed_records":[`+strings.Repeat(`{},`, 128), 1))
}
