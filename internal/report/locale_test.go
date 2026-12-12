package report

import (
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLocaleEligibilityAndRendering(t *testing.T) {
	r := sampledRun(1, "/ja", "/th", "/fr", "/en")
	r.Locale = &seo.LocaleAudit{AcceptLanguage: "en-CA", Rows: []seo.LocaleRow{
		{URL: "/ja", Segmentation: "cjk_characters", Confidence: "high", Direction: "<script>"},
		{URL: "/th", Segmentation: "unknown", Confidence: "high"},
		{URL: "/fr", Segmentation: "whitespace", Threshold: &seo.LocaleThreshold{Template: "form", MinWords: 0}},
		{URL: "/en", Segmentation: "whitespace", Words: new(10)},
	}}
	for i := range r.Pages {
		r.Pages[i].TextHash = "present"
	}
	if got := indexRun(r).denominator(extract.IssueCodeThinContent); got != 1 {
		t.Fatalf("thin content denominator %d", got)
	}
	if s := string(LocaleHTML(r.Locale)); strings.Contains(s, "<script>") || !strings.Contains(s, "10 words") || !strings.Contains(s, "Word count unavailable") {
		t.Fatal(s)
	}
}

func TestLocaleComparisonMissingAndRedirectedDestinations(t *testing.T) {
	a := sampledRun(1, "/a", "/missing")
	b := sampledRun(2, "/b")
	a.Locale = &seo.LocaleAudit{AcceptLanguage: "en", Rows: []seo.LocaleRow{{URL: "/a", Declared: "en"}}}
	b.Locale = &seo.LocaleAudit{AcceptLanguage: "fr", Rows: []seo.LocaleRow{{URL: "/b", Declared: "fr"}}}
	a.Attempts[0].URL = "/start"
	a.Attempts[0].FinalURL = "/a"
	b.Attempts[0].URL = "/start"
	b.Attempts[0].FinalURL = "/b"
	diff, err := CompareLocales(a, b)
	if err != nil || len(diff.Rows) != 2 || !slices.Contains(diff.Rows[0].Changes, "unobserved") || !slices.Contains(diff.Rows[1].Changes, "destination") {
		t.Fatalf("locale comparison %+v %v", diff, err)
	}
	b.ConfigJSON = `{"user_agent":"OtherAgent"}`
	if _, err := CompareLocales(a, b); err == nil {
		t.Fatal("compared different agent profiles")
	}
}
