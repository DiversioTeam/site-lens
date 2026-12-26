package report

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestChangeLines(t *testing.T) {
	if got := changeLines(RunDiff{FindingChanges: []FindingChange{{Code: "twitter_card_missing", Change: "introduced"}, {Code: "missing_title", Change: "unobserved"}}}); got != nil {
		t.Error("nothing to say must give no card", got)
	}
	got := changeLines(RunDiff{FixedBrokenURLs: []string{"https://site.test/a"}, NewlyBrokenURLs: []string{"https://site.test/b"}, FindingChanges: []FindingChange{
		{Code: "missing_title", Change: "introduced", URL: "https://site.test/1"}, {Code: "missing_title", Change: "introduced", URL: "https://site.test/2"},
		{Code: "unnamed_button", Change: "first_seen", URL: "https://site.test/1"},
	}})
	want := []string{"Works again — https://site.test/a", "No longer opens — https://site.test/b", "New — " + explanations["missing_title"].Problem + " (2 pages)", "Seen for the first time — " + explanations["unnamed_button"].Problem}
	if !reflect.DeepEqual(got, want) {
		t.Error(strings.Join(got, "\n"))
	}
}

func TestAnalyticsZeroCounts(t *testing.T) {
	for source, want := range map[seo.AnalyticsSource][]string{
		seo.AnalyticsSourceGSC: {"GSC CLICKS", "GSC IMPRESSIONS", "EXT. BACKLINKS"}, seo.AnalyticsSourceGA4: {"WEB VIEWS", "AI REFERRAL SESSIONS"},
		seo.AnalyticsSourceAIReferrals: {"AI REFERRAL SESSIONS"},
	} {
		html, err := RenderTechnicalHTML(ReportData{Analytics: &analytics.LongitudinalSummary{Latest: &seo.AnalyticsSnapshot{Source: source}}})
		if err != nil {
			t.Fatal(err)
		}
		for _, tile := range []string{"GSC CLICKS", "GSC IMPRESSIONS", "EXT. BACKLINKS", "WEB VIEWS", "AI REFERRAL SESSIONS"} {
			if strings.Contains(html, tile) != slices.Contains(want, tile) {
				t.Errorf("%s: %s shown is %v", source, tile, !slices.Contains(want, tile))
			}
		}
	}
}
