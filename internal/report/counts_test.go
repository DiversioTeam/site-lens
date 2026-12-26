package report

import (
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestControlCounts(t *testing.T) {
	snap := releaseEvidenceRun(t, 1)
	snap.Pages[0].Accessible.Controls = &seo.ControlNames{Buttons: 2, UnnamedButtons: 2, Fields: 2, UnlabelledFields: 2}
	got := buildAccessibilitySummary(indexRun(snap), map[string]int{"unnamed_button": 1, "unlabelled_form_field": 1})
	if *got.UnnamedButtons != 2 || *got.UnlabelledFields != 2 {
		t.Fatal(*got.UnnamedButtons, *got.UnlabelledFields)
	}
}

// The label says what the number counts: controls, and not pages.
func TestControlLabels(t *testing.T) {
	two := 2
	data := ReportData{Accessibility: AccessibilitySummary{UnnamedButtons: &two, UnlabelledFields: &two}}
	for _, line := range []string{"**2** unnamed buttons", "**2** fields without a label"} {
		if !strings.Contains(RenderMarkdown(data), line) {
			t.Errorf("missing %q", line)
		}
	}
}

func TestOrderTemplateAndRareBarrier(t *testing.T) {
	data := ReportData{Coverage: CoverageSummary{SavedHTMLPages: 15}}
	for _, g := range []IssueGroupSummary{{Code: "unlabelled_link_element", Count: 1}, {Code: "heading_level_skip", Count: 15, TemplatePages: 13, TemplateElement: "h5#notice"}, {Code: "html_lang_missing", Count: 14}} {
		g.Severity = seo.IssueWarning
		g.EligibleCount = 15
		g.Examples = []IssueExample{{URL: "https://site.test/"}}
		data.IssueGroups = append(data.IssueGroups, g)
	}
	rows := FirstRequests(data, 3)
	if rows[2].Affected != 1 || !strings.Contains(rows[0].Scope, "One element repeats on 13 of these 15 pages. Start with the shared layout, then check for others.") {
		t.Fatal(rows)
	}
}

func TestFiveWarningsLeaveThirtySeven(t *testing.T) {
	var groups []IssueGroupSummary
	for _, code := range []string{"html_lang_missing", "main_landmark_missing", "heading_level_skip", "unlabelled_form_field", "unnamed_button"} {
		groups = append(groups, IssueGroupSummary{Code: code, Category: seo.IssueCategoryAccessibility, Count: 1, EligibleCount: 1, Severity: seo.IssueWarning})
	}
	got := computeHealthScores(CoverageSummary{}, groups, "")
	if *got.Accessibility != 37 || len(got.Causes["accessibility"]) != 2 || len(got.Causes["overall"]) != 2 {
		t.Fatal(*got.Accessibility)
	}
}

func TestScopesAndPausedAccess(t *testing.T) {
	d := ReportData{Coverage: CoverageSummary{SavedHTMLPages: 10}, AIGEO: AIGEOSummary{PausedAccess: []seo.AICrawlerPolicy{{Role: seo.CrawlerRoleWeb, Pages: 1}}}, IssueGroups: []IssueGroupSummary{{Code: "unlabelled_form_field", Count: 7, EligibleCount: 9}, {Code: "unnamed_button", Count: 1, EligibleCount: 1}}}
	d.Run.State = "paused"
	html, err := RenderStakeholderHTML(d)
	for _, s := range []string{"7 of 9 pages with forms", "1 of 1 page with buttons", "Web search services", "allowed"} {
		if err != nil || !strings.Contains(html, s) {
			t.Error(s, err)
		}
	}
}

// One page with a faulty optional part must not weigh as much as a fault on
// every page, although it is the only page that has this part.
func TestScoreCountsAllSavedPages(t *testing.T) {
	score := func(count, eligible int, scope string) int {
		g := IssueGroupSummary{Code: "canonical_target_redirect", Scope: scope, Severity: seo.IssueWarning, Category: seo.IssueCategorySEO, Count: count, EligibleCount: eligible}
		return *computeHealthScores(CoverageSummary{SavedHTMLPages: 20}, []IssueGroupSummary{g}, "").SEO
	}
	if one, all, site := score(1, 1, "page"), score(20, 20, "page"), score(1, 1, "site"); one != 99 || all != 82 || site != 82 {
		t.Fatal(one, all, site)
	}
}

// The weakest part must supply the reasons for the overall score, even when
// several findings share its loss.
func TestOverallCausesNameTheWeakestPart(t *testing.T) {
	groups := []IssueGroupSummary{{Code: "title_too_long", Category: seo.IssueCategorySEO, Severity: seo.IssueInfo, Count: 10, EligibleCount: 14}}
	for _, code := range []string{"html_lang_missing", "main_landmark_missing", "heading_level_skip", "unlabelled_form_field", "unnamed_button", "unlabelled_link_element"} {
		groups = append(groups, IssueGroupSummary{Code: code, Category: seo.IssueCategoryAccessibility, Severity: seo.IssueWarning, Count: 14, EligibleCount: 14})
	}
	got := computeHealthScores(CoverageSummary{SavedHTMLPages: 14}, groups, "")
	for _, cause := range got.Causes["overall"] {
		if cause == explanations["title_too_long"].Problem {
			t.Fatal(got.Causes)
		}
	}
}

// A finding about the whole site always counts once. That does not make it rare.
func TestSiteFindingsAreNotRare(t *testing.T) {
	data := ReportData{Coverage: CoverageSummary{SavedHTMLPages: 10, ObservedURLs: 10}, PriorityFixes: []PriorityFix{{Code: "broken_key_urls", Priority: "P0", Affected: 1}}}
	data.IssueGroups = []IssueGroupSummary{
		{Code: "template_variable_leak", Severity: seo.IssueError, Scope: "page", Count: 5, EligibleCount: 10},
		{Code: "missing_meta_description", Severity: seo.IssueWarning, Scope: "page", Count: 5, EligibleCount: 10},
		{Code: "search_crawler_blocked", Severity: seo.IssueWarning, Scope: "site", Count: 1, EligibleCount: 1, Examples: []IssueExample{{Details: "blocked on 1 of 10 pages"}}},
	}
	var got []string
	for _, r := range plainFindings(data) {
		got = append(got, r.Request)
	}
	want := []string{actions["broken_key_urls"], actions["template_variable_leak"], actions["search_crawler_blocked"], actions["missing_meta_description"]}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The owner reads why there is no score, which address was reviewed and
// what to ask for. Names of settings help nobody there.
func TestOwnerReportSaysWhatHappened(t *testing.T) {
	d := ReportData{Site: SiteSummary{BaseURL: "https://site.test/", BaseDomain: "site.test"}, Coverage: CoverageSummary{SavedHTMLPages: 1}}
	d.Run.StartURL = "https://site.test/guide/"
	d.Health.UnavailableReason = "Discovery sources are incomplete"
	d.SampleHealth = HealthScores{UnavailableReason: "Every page asks to stay out of search"}
	d.Diff = &RunDiff{ScoreUnavailableReason: "The starting address (seed_url) differs"}
	d.IssueGroups = []IssueGroupSummary{{Code: "canonical_missing", Severity: seo.IssueInfo, Count: 1, EligibleCount: 1}}
	html, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"No score. Every page asks to stay out of search.", `<a href="https://site.test/guide/"`, ">site.test/guide/<", "The two reviews differ in their pages, settings or checks, or one is unfinished.", "Name in the code:", "rel=&#34;canonical&#34;"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"seed_url", "Discovery sources"} {
		if strings.Contains(html, bad) {
			t.Errorf("found %q", bad)
		}
	}
}

func TestLocalServerIsNoLink(t *testing.T) {
	for address, linked := range map[string]bool{"http://127.0.0.1:8080/": false, "http://[::1]/": false, "http://localhost:3000/": false, "https://site.test/": true} {
		d := ReportData{Site: SiteSummary{BaseURL: address, BaseDomain: "name"}}
		html, err := RenderStakeholderHTML(d)
		if err != nil || strings.Contains(html, `<h1><a href=`) != linked {
			t.Error(address, err)
		}
	}
}

// The hint for a developer names only what is missing. An empty page needs
// another sentence than a short one.
func TestRowsFitTheFinding(t *testing.T) {
	d := ReportData{Coverage: CoverageSummary{SavedHTMLPages: 4, IncompletePreviews: 3}}
	d.IssueGroups = []IssueGroupSummary{
		{Code: "og_image_missing", Severity: seo.IssueInfo, Count: 3, EligibleCount: 1},
		{Code: "thin_content", Severity: seo.IssueWarning, Count: 3, InfoPages: 2, EligibleCount: 4},
	}
	for _, r := range plainFindings(d) {
		switch r.Problem {
		case explanations["previews"].Problem:
			if r.Term != "og:image" || !strings.HasPrefix(r.Scope, "3 of 3 pages") {
				t.Error(r)
			}
		case explanations["thin_content"].Problem:
			if r.Impact != "Visitors may find an empty page. On the pages for review, a short text may be enough." {
				t.Error(r)
			}
		default:
			t.Error(r)
		}
	}
}
