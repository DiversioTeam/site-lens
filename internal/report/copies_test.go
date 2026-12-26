package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Eight open pages with two print copies each, one of them behind a forwarding page.
func printCopies() RunSnapshot {
	r := sampledRun(1)
	for i := range 8 {
		hash := strings.Repeat(string(rune('a'+i%6)), 63) + string(rune('0'+i))
		page := "https://site.test/" + string(rune('a'+i))
		for _, u := range []string{page, page + "/print", page + "/plain"} {
			r.Pages = append(r.Pages, PageFact{URL: u, ContentType: "text/html", StatusCode: 200, TextHash: hash, CanonicalURL: page, NoIndex: u != page, DirectivesObserved: true})
			r.Attempts = append(r.Attempts, AttemptFact{URL: u, StatusCode: new(200)})
		}
	}
	r.Pages = append(r.Pages, PageFact{URL: "https://site.test/", ContentType: "text/html", StatusCode: 200, RefreshURL: "https://site.test/a", DirectivesObserved: true})
	r.Attempts = append(r.Attempts, AttemptFact{URL: "https://site.test/", StatusCode: new(200)})
	r.BaseURL = "https://site.test/"
	return r
}

func TestClosedCopiesAreNotUrgent(t *testing.T) {
	r := printCopies()
	r.Issues = []seo.DetectedIssue{finding("https://site.test/a/print", "noindex_robots_meta")}
	d := Build(r, BuildOptions{})
	if row := plainFindings(d)[0]; row.Priority != "P1" {
		t.Error(row)
	}
	for j := range r.Pages {
		r.Pages[j].NoIndex = r.Pages[j].NoIndex || j < 15
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; row.Priority != "P0" {
		t.Error("five of eight pages are closed", row)
	}
}

func TestReportCountsPagesOnce(t *testing.T) {
	d := Build(printCopies(), BuildOptions{})
	html, err := RenderStakeholderHTML(d)
	if err != nil || !strings.Contains(html, "We reviewed 8 pages.") || !strings.Contains(html, "<span>Pages reviewed</span><strong>8</strong>") || strings.Contains(html, "25 pages") {
		t.Error(err, d.Coverage.SavedHTMLPages)
	}
	if text := RenderMarkdown(d); !strings.Contains(text, "Header evidence for 24 of 24 saved pages") {
		t.Error(text)
	}
}

func TestCopiesInComparisons(t *testing.T) {
	page := func(u, canonical string) PageFact {
		return PageFact{URL: u, ContentType: "text/html", StatusCode: 200, TextHash: strings.Repeat("a", 64), CanonicalURL: canonical}
	}
	ok := func(u string) AttemptFact { return AttemptFact{URL: u, StatusCode: new(200)} }
	const a, b = "https://site.test/a", "https://site.test/b"
	one, two := sampledRun(1), sampledRun(2)
	one.Pages, one.Attempts = []PageFact{page(a, "")}, []AttemptFact{ok(a)}
	one.Issues = []seo.DetectedIssue{finding(a, "canonical_missing")}
	two.Pages, two.Attempts = []PageFact{page(a, ""), page(b, "")}, []AttemptFact{ok(a), ok(b)}
	two.Issues = []seo.DetectedIssue{finding(a, "page_alias")}

	d := Compare(one, two)
	if d.FindingCounts["fixed"] != 0 || d.FindingCounts["introduced"] != 1 || d.FindingCounts["first_seen"] != 0 {
		t.Error("a new copy", d.FindingCounts)
	}
	if d.Totals.BasePages != 1 || d.Totals.TargetPages != 1 || d.SavedPagesDelta != 0 {
		t.Error("page totals", d.Totals, d.SavedPagesDelta)
	}
	unfinished := one
	unfinished.CompletionReason = "budget"
	if d := Compare(unfinished, two); d.FindingCounts["first_seen"] != 1 {
		t.Error("the first crawl may have missed the copy", d.FindingCounts)
	}

	for name, attempt := range map[string]AttemptFact{
		"redirect": {URL: b, StatusCode: new(200), Redirected: true, FinalURL: a},
		"gone":     {URL: b, StatusCode: new(404)},
	} {
		after := one
		after.RunID = 3
		after.Attempts = []AttemptFact{ok(a), attempt}
		if d := Compare(two, after); d.FindingCounts["fixed"] != 1 || d.FindingCounts["unobserved"] != 0 || d.FindingCounts["introduced"] != 0 {
			t.Error(name, d.FindingCounts)
		}
	}
	forwarding := one
	forwarding.Pages = []PageFact{page(a, ""), {URL: b, ContentType: "text/html", StatusCode: 200, RefreshURL: a}}
	forwarding.Attempts = two.Attempts
	if d := Compare(two, forwarding); d.FindingCounts["fixed"] != 1 {
		t.Error("forwarding page", d.FindingCounts)
	}
	if d := Compare(two, one); d.FindingCounts["unobserved"] != 1 {
		t.Error("nobody asked for the copy", d.FindingCounts)
	}
}

func TestReportNamesPagesOutsideTheStart(t *testing.T) {
	r := sampledRun(1, "https://site.test/docs/", "https://site.test/docs/a", "https://site.test/shop", "https://site.test/about")
	r.BaseURL = "https://site.test"
	for start, want := range map[string]string{"https://site.test/docs/": "The review also read 2 addresses outside /docs/.", "https://site.test/": ""} {
		r.ConfigJSON = `{"audit":true,"seed_url":"` + start + `"}`
		d := Build(r, BuildOptions{})
		if got := outsideStart(d); got != want {
			t.Error(start, got, d.Run.StartURL)
		}
	}
	// The typed address forwards into a section. Nobody asked to stay there.
	r.ConfigJSON = `{"audit":true,"seed_url":"https://site.test/"}`
	r.Pages = append(r.Pages, PageFact{URL: "https://site.test/", ContentType: "text/html", StatusCode: 200, RefreshURL: "https://site.test/docs/"})
	if n := Build(r, BuildOptions{}).Coverage.OutsideSeedPath; n == nil || *n != 0 {
		t.Error(n)
	}
}

func TestFullScoreHasNoReason(t *testing.T) {
	g := IssueGroupSummary{Code: "structured_data_missing", Category: seo.IssueCategoryAIGEO, Severity: seo.IssueInfo, Count: 1, EligibleCount: 20}
	got := computeHealthScores(CoverageSummary{SavedHTMLPages: 20}, []IssueGroupSummary{g}, "")
	if *got.AIGEO != 100 || len(got.Causes["ai_geo"]) != 0 || len(got.Causes["overall"]) != 0 {
		t.Error(*got.AIGEO, got.Causes)
	}
}

func TestOwnerReportNamesARepeatedFieldID(t *testing.T) {
	r := sampledRun(1, "https://site.test/")
	r.Pages[0].Accessible.Elements = map[string][]string{"unlabelled_form_field": {"<input id=\"name\" class=\"" + strings.Repeat("wide ", 20) + "\"> no name. An earlier element has the same ID, so a label for this ID does not reach this field"}}
	r.Issues = []seo.DetectedIssue{finding("https://site.test/", "unlabelled_form_field")}
	rows := plainFindings(Build(r, BuildOptions{}))
	if len(rows) != 1 || !strings.Contains(rows[0].Impact, "an earlier element has the same ID") || strings.Contains(rows[0].Element, "An e") {
		t.Error(rows)
	}
}

func TestEqualLossesNameTheWorstBarrierFirst(t *testing.T) {
	var groups []IssueGroupSummary
	for _, code := range []string{"heading_level_skip", "main_landmark_missing", "missing_image_alt", "unlabelled_form_field"} {
		groups = append(groups, IssueGroupSummary{Code: code, Category: seo.IssueCategoryAccessibility, Severity: seo.IssueWarning, Count: 15, EligibleCount: 15})
	}
	got := computeHealthScores(CoverageSummary{SavedHTMLPages: 15}, groups, "")
	for _, key := range []string{"overall", "accessibility"} {
		if want := explanations["missing_image_alt"].Problem + explanations["unlabelled_form_field"].Problem; strings.Join(got.Causes[key], "") != want {
			t.Error(key, got.Causes[key])
		}
	}
}
