package report

import (
	"crypto/sha256"
	"encoding/base64"
	"reflect"
	"regexp"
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
	want := []string{"Works again — https://site.test/a", "No longer opens — https://site.test/b", "New — " + explanations["missing_title"].Problem + " (2 pages)", "Seen for the first time — " + explanations["unnamed_button"].Problem + " (site.test/1)"}
	if !reflect.DeepEqual(got, want) {
		t.Error(strings.Join(got, "\n"))
	}
}

func TestChangeLinesNameThePage(t *testing.T) {
	for page, want := range map[string]string{
		"https://site.test/": " (site.test)", "https://site.test/?page=2": " (site.test/?page=2)",
		"https://site.test/blog?page=2": " (site.test/blog?page=2)", "": "",
	} {
		got := changeLines(RunDiff{FindingChanges: []FindingChange{{Code: "missing_title", Change: "fixed", URL: page}}})
		if !slices.Equal(got, []string{"The page now has a title." + want}) {
			t.Errorf("%q: %q", page, got)
		}
	}
}

func TestAnalyticsZeroCounts(t *testing.T) {
	for source, want := range map[string][]string{
		`{"clicks":0,"impressions":0,"external_backlinks":0}`: {"GSC CLICKS", "GSC IMPRESSIONS", "EXT. BACKLINKS"}, `{"views":0,"ai_referral_sessions":0}`: {"WEB VIEWS", "AI REFERRAL SESSIONS"},
		`{"impressions":2400,"clicks":null}`: {"GSC IMPRESSIONS"}, `{}`: nil,
	} {
		latest, err := analytics.ParseSnapshotJSON([]byte(`{"source":"combined","period_start":"2026-08-01","period_end":"2026-08-31","metrics":`+source+`}`), "")
		if err != nil {
			t.Fatal(err)
		}
		html, err := RenderTechnicalHTML(ReportData{Analytics: &analytics.LongitudinalSummary{Latest: &latest}})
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

func TestOnlyAUsableReplacementIsAFix(t *testing.T) {
	const page = "https://site.test/a"
	for _, tc := range []struct {
		name, code, now string
		change          func(*PageFact)
		want            string
	}{
		{"new title", "missing_title", "", func(p *PageFact) { p.Title = "Chairs" }, "fixed"},
		{"empty title before another", "missing_title", "multiple_titles", func(p *PageFact) { p.Title = "" }, "still_failing"},
		{"title that shows nothing", "missing_title", "", func(p *PageFact) { p.Title = "\u200b" }, "still_failing"},
		{"short title gone", "title_too_short", "missing_title", func(p *PageFact) { p.Title = "\u200b" }, "unobserved"},
		{"new address", "canonical_missing", "", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = page, 1 }, "fixed"},
		{"two addresses", "canonical_missing", "canonical_conflict", func(p *PageFact) { p.CanonicalCount = 2 }, "still_failing"},
		{"other address not read", "canonical_points_to_different_url", "", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = "https://site.test/b", 1 }, "unobserved"},
		{"another page of the own host", "canonical_host_differs", "", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = "https://site.test/b", 1 }, "fixed"},
		{"no address", "canonical_host_differs", "canonical_invalid", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = "://bad", 1 }, "unobserved"},
		{"an email address", "canonical_host_differs", "canonical_invalid", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = "mailto:info@site.test", 1 }, "unobserved"},
		{"another foreign host", "canonical_host_differs", "", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = "https://else.test/a", 1 }, "unobserved"},
		{"own address", "canonical_points_to_different_url", "", func(p *PageFact) { p.CanonicalURL, p.CanonicalCount = page, 1 }, "fixed"},
	} {
		a, b := sampledRun(1, page), sampledRun(2, page)
		a.Issues = []seo.DetectedIssue{finding(page, tc.code)}
		tc.change(&b.Pages[0])
		if tc.now != "" {
			b.Issues = []seo.DetectedIssue{finding(page, tc.now)}
		}
		got := ""
		for _, c := range Compare(a, b).FindingChanges {
			if c.Code == tc.code {
				got = c.Change
			}
		}
		if got != tc.want {
			t.Error(tc.name, got)
		}
	}
}

// One score without a comparison must not hide what surely changed.
func TestChangesWithoutAnOverallScore(t *testing.T) {
	data := Build(sampledRun(1, "https://site.test/a"), BuildOptions{})
	data.Diff = &RunDiff{ScoreUnavailableReason: "No shared search pages", A11yScoreDelta: new(-7), NewlyBrokenURLs: []string{"https://site.test/gone"}}
	page, err := RenderStakeholderHTML(data)
	if err != nil {
		t.Fatal(err)
	}
	text := RenderMarkdown(data)
	for where, ok := range map[string]bool{
		"owner's changes": strings.Contains(page, "No longer opens — https://site.test/gone"), "owner's score": strings.Contains(page, "Change: -7"),
		"owner's reason": strings.Contains(page, "The pages open to search changed, or there were none."),
		"text":           strings.Contains(text, "Accessibility -7") && strings.Contains(text, "Some score changes unavailable. No shared search pages."),
	} {
		if !ok {
			t.Error("missing in the", where)
		}
	}
}

// The browser runs a script only if its hash is the one in the policy.
func TestReportPolicies(t *testing.T) {
	data := ReportData{SampleHealth: HealthScores{Overall: new(61), SEO: new(40)}, Discovery: &DiscoveryAudit{Rows: []RouteCheck{{URL: "https://site.test/"}}}}
	data.Health.UnavailableReason = "The crawl stopped early"
	technical, err := RenderTechnicalHTML(data)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(technical, "<script>")
	script, _, _ := strings.Cut(rest, "</script>")
	sum := sha256.Sum256([]byte(script))
	if !strings.Contains(technical, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") || strings.Count(technical, "<script") != 1 || !strings.Contains(script, "addEventListener") {
		t.Error("the policy does not fit the script")
	}
	if !strings.Contains(technical, `id="route-state"`) || !strings.Contains(technical, `id="cat"`) {
		t.Error("a filter is missing")
	}
	stakeholder, err := RenderStakeholderHTML(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stakeholder, "default-src 'none'") || strings.Contains(stakeholder, "<script") {
		t.Error("the owner report allows a script")
	}
	handler := regexp.MustCompile(`<[^>]* on[a-z]+=`)
	for _, page := range []string{technical, stakeholder} {
		if got := handler.FindString(page); got != "" {
			t.Error("the policy blocks", got)
		}
	}
	summary := RenderMarkdown(data)
	if !strings.Contains(summary, "| Dimension | Sample score |") || !strings.Contains(summary, "| Overall | **61** |") || !strings.Contains(summary, "| Technical | **N/A** |") {
		t.Error(summary)
	}
}
