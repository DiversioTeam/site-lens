package report

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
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

func TestRefusedAddressesHideNoFailure(t *testing.T) {
	r := sampledRun(1, "https://site.test/")
	r.Attempted, r.FailedAttempts = 3, 2
	r.Attempts = append(r.Attempts, AttemptFact{URL: "https://site.test/gone", StatusCode: new(404)}, AttemptFact{URL: "https://site.test/later", StatusCode: new(429)})
	r.Dispositions = map[string]string{"https://site.test/gone": "http_error", "https://site.test/later": "rate_limited"}
	for _, u := range "abcde" {
		r.Dispositions["https://site.test/"+string(u)] = "rate_limited"
	}
	html, err := RenderStakeholderHTML(Build(r, BuildOptions{}))
	for _, want := range []string{"<span>Addresses that failed</span><strong>1</strong>", "read later</span><strong>1</strong>"} {
		if err != nil || !strings.Contains(html, want) {
			t.Error(want, err)
		}
	}
	// The address was refused once and opened on resume.
	r.Attempts = append(r.Attempts, AttemptFact{URL: "https://site.test/later", StatusCode: new(200)})
	r.Dispositions["https://site.test/later"] = "saved"
	if html, _ = RenderStakeholderHTML(Build(r, BuildOptions{})); !strings.Contains(html, "that failed</span><strong>1</strong>") || strings.Contains(html, "read later</span>") {
		t.Error("the address opened later")
	}
}

func TestBrokenStartIsUrgent(t *testing.T) {
	for name, forwards := range map[string]bool{"start": false, "destination": true} {
		r := sampledRun(1, "https://site.test/other")
		r.ConfigJSON = `{"audit":true,"seed_url":"https://SITE.test"}`
		broken := "https://site.test/"
		if forwards {
			broken = "https://site.test/new"
			r.Pages = append(r.Pages, PageFact{URL: "https://site.test/", ContentType: "text/html", StatusCode: 200, RefreshURL: broken})
			r.Attempts = append(r.Attempts, AttemptFact{URL: "https://site.test/", StatusCode: new(200)})
		}
		r.Attempts = append(r.Attempts, AttemptFact{URL: broken, StatusCode: new(404)})
		if d := Build(r, BuildOptions{}); len(d.PriorityFixes) == 0 || d.PriorityFixes[0].Code != "broken_key_urls" || d.PriorityFixes[0].Priority != "P0" {
			t.Error(name, d.PriorityFixes)
		}
	}
}

func TestPartlyRepairedCopies(t *testing.T) {
	const a, b, code = "https://site.test/a", "https://site.test/b", "missing_h1"
	run := func(id int64, hash string, failing ...string) RunSnapshot {
		r := sampledRun(id, a, b)
		for i := range r.Pages {
			r.Pages[i].TextHash = strings.Repeat(hash, 64)
		}
		for _, u := range failing {
			r.Issues = append(r.Issues, finding(u, code))
		}
		return r
	}
	for name, tc := range map[string]struct {
		before, after RunSnapshot
		want          string
	}{
		"one copy repaired":         {run(1, "a", a, b), run(2, "a", b), "still_failing"},
		"one copy broke":            {run(1, "a", b), run(2, "a", a, b), "still_failing"},
		"one repaired, text edited": {run(1, "a", a, b), run(2, "b", b), "still_failing"},
		"both repaired":             {run(1, "a", a, b), run(2, "a"), "fixed"},
	} {
		if d := Compare(tc.before, tc.after); len(d.FindingChanges) != 1 || d.FindingCounts[tc.want] != 1 {
			t.Error(name, d.FindingChanges)
		}
	}
	// A single page whose text changes is still the same address.
	one, two := run(1, "a", a), run(2, "b", a)
	one.Pages, two.Pages = one.Pages[:1], two.Pages[:1]
	if d := Compare(one, two); d.FindingCounts["still_failing"] != 1 || len(d.FindingChanges) != 1 {
		t.Error(d.FindingChanges)
	}
}

// Copies are left out of the examples, so their elements must not appear either.
func TestElementBelongsToAShownExample(t *testing.T) {
	g := IssueGroupSummary{Code: "unnamed_button", Severity: seo.IssueWarning, Count: 2, EligibleCount: 2, Examples: []IssueExample{
		{URL: "/a"}, {URL: "/a/print", SamePage: true, Elements: []string{"<button> hidden copy"}}, {URL: "/a/plain", SamePage: true}, {URL: "/b", Elements: []string{"<button> shown"}},
	}}
	row := plainFindings(ReportData{IssueGroups: []IssueGroupSummary{g}, Coverage: CoverageSummary{SavedHTMLPages: 2}})[0]
	if row.Element != "<button> shown" {
		t.Error(row)
	}
}

func TestForwardingIsNoRepair(t *testing.T) {
	const home, a, b = "https://site.test/", "https://site.test/a", "https://site.test/b"
	base := sampledRun(1, home)
	base.Attempts = append(base.Attempts, AttemptFact{URL: a, StatusCode: new(404)})
	base.Links = []LinkFact{{SourceURL: home, TargetURL: a, IsInternal: true}}
	base.Issues = []seo.DetectedIssue{finding(home, "broken_internal_link")}
	for name, want := range map[string]int{"back": 0, "gone": 0, "page": 1} {
		target := sampledRun(2, home)
		target.Links = base.Links
		target.Pages = append(target.Pages, PageFact{URL: a, ContentType: "text/html", StatusCode: 200, RefreshURL: b})
		target.Attempts = append(target.Attempts, AttemptFact{URL: a, StatusCode: new(200)}, AttemptFact{URL: b, StatusCode: new(200)})
		end := PageFact{URL: b, ContentType: "text/html", StatusCode: 200}
		switch name {
		case "back":
			end.RefreshURL = a
			target.Pages = append(target.Pages, end)
		case "gone":
			target.Attempts[len(target.Attempts)-1].StatusCode = new(404)
		case "page":
			target.Pages = append(target.Pages, end)
		}
		if d := Compare(base, target); d.URLCounts.FixedBroken != want || d.FindingCounts["fixed"] != want {
			t.Error(name, d.URLCounts, d.FindingCounts)
		}
	}
}

func TestCopiesInSummaries(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b")
	r.Pages[0].WordCount = 5
	for i := 1; i < 3; i++ {
		r.Pages[i].TextHash, r.Pages[i].WordCount, r.Pages[i].TextUnits = strings.Repeat("a", 64), 23, 23
		r.Pages[i].Accessible.Controls = &seo.ControlNames{Buttons: i - 1, UnnamedButtons: i - 1, Fields: 1, UnlabelledFields: i - 1}
	}
	d := Build(r, BuildOptions{})
	if *d.Coverage.MedianWordCount != 14 {
		t.Error(*d.Coverage.MedianWordCount)
	}
	if d.Accessibility.UnnamedButtons == nil || *d.Accessibility.UnnamedButtons != 1 || *d.Accessibility.UnlabelledFields != 1 {
		t.Error("the defect at one copy is missing")
	}
	// A closed page gets no row, so it costs no points either.
	r.Pages[2].NoIndex = true
	note := finding("https://site.test/b", "noindex_robots_meta")
	note.Severity = seo.IssueInfo
	r.Issues = []seo.DetectedIssue{note}
	if d := Build(r, BuildOptions{}); *d.Health.SEO != 100 || len(plainFindings(d)) != 0 {
		t.Error(*d.Health.SEO)
	}
}

func TestPagesWithoutContentGetNoScore(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b")
	for i := range r.Pages[:2] {
		r.Pages[i].ScriptOnly, r.Pages[i].EmptyBody, r.Pages[i].TextHash, r.Pages[i].WordCount = true, true, "", 0
		r.Issues = append(r.Issues, finding(r.Pages[i].URL, "script_only_content"))
	}
	d := Build(r, BuildOptions{})
	html, err := RenderStakeholderHTML(d)
	if err != nil || d.Health.Overall != nil || d.SampleHealth.Overall != nil || !strings.Contains(string(html), "found too little content to review") || !strings.Contains(string(html), "does not run scripts") {
		t.Error(err, d.Health, d.SampleHealth)
	}
	if indexRun(r).denominator("missing_h1") != 1 {
		t.Error("a page without content was counted as checked")
	}
	r.Pages[0].ScriptOnly = false
	if d := Build(r, BuildOptions{}); d.Health.Overall == nil {
		t.Error("one empty page of three hides the score", d.Health)
	}
}

func TestClosedPagesAreNamed(t *testing.T) {
	r := sampledRun(1)
	for i := range 20 {
		url := fmt.Sprintf("https://site.test/%d", i)
		r.Pages = append(r.Pages, sampledRun(1, url).Pages...)
		if i < 7 {
			r.Pages[i].NoIndex = true
			note := finding(url, "noindex_robots_meta")
			note.Severity = seo.IssueInfo
			r.Issues = append(r.Issues, note)
		}
	}
	d := Build(r, BuildOptions{})
	got := closedPages(d)
	if len(got) < 2 || got[0] != "https://site.test/0" || !strings.HasSuffix(got[len(got)-1], " more") || len(plainFindings(d)) != 0 {
		t.Error(got, plainFindings(d))
	}
}

func TestRequestsFitTheElement(t *testing.T) {
	for _, tc := range []struct{ code, element, request, term, impact string }{
		{"unnamed_button", `<input type="submit"> no name`, "Give each button a name", "value", "button"},
		{"unlabelled_form_field", `<select name="v"> no name` + extract.LooseLabel, "Give each form field a readable label", "label", "code does not connect"},
		{"unnamed_button", `<button> no name`, "Give each button a name", "aria-label", "button"},
		{"unlabelled_form_field", `<input id="menu" type="checkbox"> no name`, "Give each form field a readable label", "label", "what it switches"},
		{"placeholder_only_field", `<input id="q"> Name “Search”. An earlier element has the same ID, so a label for this ID does not reach this field`, "Give each field its own ID and its own label", "id, label", "same ID"},
	} {
		r := sampledRun(1, "https://site.test/")
		r.Issues = []seo.DetectedIssue{finding("https://site.test/", tc.code)}
		r.Pages[0].Accessible.Elements = map[string][]string{tc.code: {tc.element}}
		row := plainFindings(Build(r, BuildOptions{}))[0]
		if row.Request != tc.request || row.Term != tc.term || !strings.Contains(row.Impact, tc.impact) {
			t.Errorf("%+v", row)
		}
	}
	r := sampledRun(1, "https://site.test/")
	r.Issues = []seo.DetectedIssue{finding("https://site.test/", "canonical_invalid")}
	r.Issues[0].Details = `source=html reason=outside_head target="https://site.test/"`
	d := Build(r, BuildOptions{})
	if row := plainFindings(d)[0]; !strings.Contains(row.Request, "into the head") || !slices.Contains(d.Health.Causes["seo"], row.Problem) {
		t.Errorf("%+v %v", row, d.Health.Causes)
	}
}

func TestShareSummaryUsesTheSeverityOfTheRun(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b")
	for _, p := range r.Pages {
		r.Issues = append(r.Issues, finding(p.URL, "main_landmark_missing"))
	}
	r.Issues[2].Severity = seo.IssueInfo
	note := finding("https://site.test/b", "noindex_robots_meta")
	note.Severity = seo.IssueInfo
	r.Issues = append(r.Issues, note)
	d := Build(r, BuildOptions{})
	for _, m := range shareView(d).Findings {
		if want := map[string]int{"error": 0, "warning": 2, "info": 2}[m.Key]; m.Count != want {
			t.Error(m, want)
		}
	}
}

// Forwarding pages were checked, wherever they lead.
func TestForwardingPagesKeepTheComparison(t *testing.T) {
	const home, partner, bridge, moved = "https://site.test/", "https://site.test/partner", "https://site.test/bridge", "https://site.test/moved"
	run := func(id int64) RunSnapshot {
		r := sampledRun(id, home, "https://site.test/end")
		r.Pages[0].CanonicalURL = partner
		r.Issues = []seo.DetectedIssue{finding(home, "canonical_target_redirect")}
		for from, to := range map[string]string{partner: "https://other.test/", bridge: moved, "https://site.test/x": "https://site.test/gone", "https://site.test/y": "https://site.test/y2", "https://site.test/y2": "https://site.test/y"} {
			r.Pages = append(r.Pages, PageFact{URL: from, ContentType: "text/html", StatusCode: 200, RefreshURL: to})
			r.Attempts = append(r.Attempts, AttemptFact{URL: from, StatusCode: new(200)})
		}
		r.Attempts = append(r.Attempts, AttemptFact{URL: moved, StatusCode: new(200), Redirected: true, FinalURL: "https://site.test/end"}, AttemptFact{URL: "https://site.test/gone", StatusCode: new(404)})
		return r
	}
	base, target := run(1), run(2)
	d := Compare(base, target)
	if d.OverallScoreDelta == nil || d.URLCounts.Unobserved != 0 || d.FindingCounts["fixed"]+d.FindingCounts["first_seen"]+d.FindingCounts["introduced"] != 0 {
		t.Error(d.ScoreUnavailableReason, d.UnobservedURLs, d.FindingCounts)
	}
	if indexRun(target).denominator("canonical_target_redirect") != 1 {
		t.Error("the page with the finding was not counted")
	}
	// A broken address that now leads to a saved page over both kinds of redirect is repaired.
	for i, p := range base.Pages {
		if p.URL == bridge {
			base.Pages = slices.Delete(base.Pages, i, i+1)
			break
		}
	}
	for i := range base.Attempts {
		if base.Attempts[i].URL == bridge {
			base.Attempts[i].StatusCode = new(404)
		}
	}
	if d := Compare(base, target); !slices.Equal(d.FixedBrokenURLs, []string{bridge}) {
		t.Error(d.FixedBrokenURLs, d.UnobservedBrokenURLs)
	}
}

func TestHintsAndCausesStayApart(t *testing.T) {
	const home, a = "https://site.test/", "https://site.test/a"
	closed := func(code string) ReportData {
		r := sampledRun(1, home, a, "https://site.test/b", "https://site.test/c", "https://site.test/d")
		r.BaseURL = home
		r.Pages[0].NoIndex, r.Pages[1].NoIndex = true, true
		note := finding(a, code)
		note.Severity = seo.IssueInfo
		r.Issues = []seo.DetectedIssue{finding(home, "noindex_robots_meta"), note}
		return Build(r, BuildOptions{})
	}
	meta, header := closed("noindex_robots_meta"), closed("x_robots_noindex")
	if *meta.Health.SEO != *header.Health.SEO || !strings.Contains(plainFindings(meta)[0].Scope, "Fix 1 of these pages and review the other 1.") {
		t.Error(*meta.Health.SEO, *header.Health.SEO, plainFindings(meta)[0].Scope)
	}

	r := sampledRun(1)
	for i := range 11 {
		url := fmt.Sprintf("https://site.test/%d", i)
		r.Pages = append(r.Pages, sampledRun(1, url).Pages...)
		issue := finding(url, "canonical_invalid")
		issue.Details = "source=html reason=outside_head"
		if i == 10 {
			issue.Details = "source=html reason=invalid_target"
		}
		r.Issues = append(r.Issues, issue)
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; row.Problem != explanations["canonical_invalid"].Problem {
		t.Error("two causes were given one repair", row.Problem)
	}

	r = sampledRun(1, home, a)
	r.BaseURL = home
	r.Pages = r.Pages[1:]
	r.Attempts[0].StatusCode = new(404)
	d := Build(r, BuildOptions{})
	if got := d.Health.Causes["technical"]; len(got) == 0 || got[0] != plainFindings(d)[0].Problem {
		t.Error(got, plainFindings(d))
	}

	r = sampledRun(1, home)
	// A loop beside a page that forwards well keeps its own row and weight.
	r = sampledRun(1, home, a)
	loop := finding(home, "meta_refresh_loop")
	loop.Severity = seo.IssueError
	r.Issues = []seo.DetectedIssue{finding(a, "meta_refresh_redirect"), loop}
	d = Build(r, BuildOptions{})
	rows := plainFindings(d)
	if len(rows) != 2 || rows[0].Priority != "P0" || rows[0].Examples[0] != home || strings.Contains(rows[0].Request, "301") || !strings.Contains(rows[1].Request, "301") || rows[1].Examples[0] != a {
		t.Error("a permanent loop was recommended", rows)
	}
	for _, m := range shareView(d).Findings {
		if want := map[string]int{"error": 1, "warning": 1}[m.Key]; m.Count != want {
			t.Error(m, want)
		}
	}

	r = sampledRun(1, home)
	r.Issues = []seo.DetectedIssue{finding(home, "unlabelled_form_field")}
	r.Pages[0].Accessible.Elements = map[string][]string{"unlabelled_form_field": {`<input id="all" type="CHECKBOX"> no name. An earlier element has the same ID, so a label for this ID does not reach this field`}}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Impact, "what it switches") || !strings.Contains(row.Impact, "same ID") {
		t.Error(row.Impact)
	}
}

func TestClosedPageTotals(t *testing.T) {
	group := func(code string, severity seo.IssueSeverity, n int) IssueGroupSummary {
		g := IssueGroupSummary{Code: code, Severity: severity, Count: n}
		for i := range min(n, maxIssueExamplesPerGroup) {
			g.Examples = append(g.Examples, IssueExample{URL: fmt.Sprintf("https://site.test/%s/%d", code, i)})
		}
		return g
	}
	d := ReportData{IssueGroups: []IssueGroupSummary{group("noindex_robots_meta", seo.IssueWarning, 1), group("x_robots_noindex", seo.IssueInfo, 12)}}
	if got := closedPages(d); len(got) != 6 || got[5] != "and 7 more" {
		t.Error(got)
	}
	// Six addresses of three pages stay three pages.
	d = ReportData{Coverage: CoverageSummary{NoindexPages: 6}, IssueGroups: []IssueGroupSummary{group("noindex_robots_meta", seo.IssueInfo, 3)}}
	if got := closedPages(d); len(got) != 3 {
		t.Error(got)
	}
}

func TestSampleLimitHidesNoFault(t *testing.T) {
	for reason, want := range map[string]bool{"": true, "http_error": false} {
		d := DiscoveryAudit{Partial: true, SampleLimit: 20, Manifests: []seo.Manifest{{PartialReason: reason}, {PartialReason: "sample_limit"}}}
		if d.SampleOnly() != want {
			t.Error(reason)
		}
	}
}

func TestChoicesAndForwardsAreNoFaults(t *testing.T) {
	const home, file = "https://site.test/", "https://site.test/plan.pdf"
	r := sampledRun(1, home, file, "https://site.test/gone")
	r.Pages = r.Pages[:1]
	r.Attempts[1].StatusCode, r.Attempts[1].ErrorType = nil, "out_of_scope"
	r.Attempts[1].Hops = []seo.ResponseHop{{StatusCode: 302, ResolvedURL: "https://files.test/plan.pdf"}}
	r.Attempts[2].StatusCode = new(404)
	r.FailedAttempts = 2
	clean := Build(r, BuildOptions{})
	if clean.Run.Failed != 1 || clean.Run.Elsewhere != 1 {
		t.Error(clean.Run)
	}
	html, err := RenderStakeholderHTML(clean)
	if err != nil || !strings.Contains(html, "Addresses that lead to another site</span><strong>1<") {
		t.Error("forward to another site is missing", err)
	}

	block := finding(home, "ai_search_crawler_blocked")
	block.Severity, block.Details = seo.IssueInfo, "robots_url=https://site.test/robots.txt blocked=OAI-SearchBot (/), PerplexityBot (/)"
	r.Issues = []seo.DetectedIssue{block}
	d := Build(r, BuildOptions{})
	if *d.Health.AIGEO != *clean.Health.AIGEO {
		t.Error("a choice costs points", *d.Health.AIGEO, *clean.Health.AIGEO)
	}
	for _, row := range plainFindings(d) {
		if strings.Contains(row.Problem, "AI search") && (row.Scope != "In robots.txt: OAI-SearchBot, PerplexityBot" || row.Priority != "P2") {
			t.Error(row)
		}
	}
}

func TestOwnerReportNamesOtherSitesAndSkipsOptionalFiles(t *testing.T) {
	const home = "https://site.test/"
	r := sampledRun(1, home)
	r.Discovery = &seo.Discovery{Declared: true, Manifests: []seo.Manifest{{URL: home + "map.xml", Kind: "urlset", HTTPStatus: 200, Count: 1}, {URL: "https://other.test/map.xml", PartialReason: "other_site"}}}
	r.Issues = []seo.DetectedIssue{finding(home, "llms_txt_missing"), finding(home, "multiple_titles")}
	d := Build(r, BuildOptions{})
	html, err := RenderStakeholderHTML(d)
	if err != nil || !strings.Contains(html, "also lists 1 sitemap of other websites.") || strings.Contains(html, "full list of pages") || strings.Contains(html, "llms.txt") {
		t.Error("wrong owner report", err)
	}
	if rows := plainFindings(d); len(rows) != 1 || rows[0].Problem != "The page has more than one title." {
		t.Error(rows)
	}
	// The menu makes the second page long. It is no candidate for the finding.
	r = sampledRun(1, home, home+"menu")
	r.Pages[0].WordCount, r.Pages[0].ContentWords = 900, new(800)
	r.Pages[1].WordCount, r.Pages[1].ContentWords = 900, new(100)
	r.Issues = []seo.DetectedIssue{finding(home, "answer_readiness_weak")}
	if g := Build(r, BuildOptions{}).IssueGroups; len(g) != 1 || g[0].EligibleCount != 1 {
		t.Error(g)
	}
}

func TestMoveToPlainHTTPIsAFault(t *testing.T) {
	for next, want := range map[string]bool{"http://blog.site.test/step": false, "https://other.test/step": true} {
		a := AttemptFact{URL: "https://site.test/go", ErrorType: "out_of_scope", Hops: []seo.ResponseHop{
			{RequestURL: "https://site.test/go", StatusCode: 302, ResolvedURL: "https://blog.site.test/step"},
			{RequestURL: "https://blog.site.test/step", StatusCode: 302, ResolvedURL: next}}}
		if seo.LeavesSite(seo.AttemptStatus(a.ErrorType), a.URL, a.Hops) != want {
			t.Error(next)
		}
	}
}

func TestMoveToHTTPSElsewhereLeavesTheSite(t *testing.T) {
	for next, want := range map[string]bool{"https://site.test:8443/x": true, "https://site.test/x": true, "http://site.test:3000/x": false} {
		hops := []seo.ResponseHop{{RequestURL: "http://site.test:3000/go", StatusCode: 302, ResolvedURL: next}}
		if seo.LeavesSite(seo.AttemptOutOfScope, "http://site.test:3000/go", hops) != want {
			t.Error(next)
		}
	}
}

// Two copies got different titles. Each one is judged by its own.
func TestEachCopyIsJudgedAlone(t *testing.T) {
	pages := []string{"https://site.test/a", "https://site.test/b"}
	for good, a := range pages {
		b := pages[1-good]
		before, after := sampledRun(1, pages...), sampledRun(2, pages...)
		for i := range before.Pages {
			before.Pages[i].TextHash, before.Pages[i].Title = strings.Repeat("a", 64), ""
			before.Issues = append(before.Issues, finding(before.Pages[i].URL, "missing_title"))
		}
		after.Pages[good].Title, after.Pages[1-good].Title = "Opening hours", "{{ title }}"
		after.Issues = []seo.DetectedIssue{finding(b, "template_variable_leak")}
		titles := func() map[string]string {
			got := map[string]string{}
			for _, c := range Compare(before, after).FindingChanges {
				if c.Code == "missing_title" {
					got[c.URL] = c.Change
				}
			}
			return got
		}
		if got := titles(); got[a] != "fixed" || got[b] != "still_failing" {
			t.Error(a, got)
		}
		// Forwarding a copy gives nobody a title.
		after.Pages = slices.Delete(after.Pages, good, good+1)
		after.Attempts = slices.DeleteFunc(after.Attempts, func(f AttemptFact) bool { return f.URL == a })
		after.Attempts = append(after.Attempts, AttemptFact{URL: a, StatusCode: new(200), Redirected: true, FinalURL: b})
		if got := titles(); got[a] == "fixed" || got[b] != "still_failing" {
			t.Error(a, got)
		}
	}
}

// A comparison that covers every page knows that both copies are repaired.
func TestRepairOfEveryCopyLeavesNothingOpen(t *testing.T) {
	const a, b, c = "https://site.test/a", "https://site.test/b", "https://site.test/c"
	for _, code := range []string{"duplicate_title", "duplicate_meta_description", "duplicate_content_normalized", "canonical_cycle"} {
		for _, open := range []string{"", a, b} {
			before, after := sampledRun(1, a, b, c), sampledRun(2, a, b, c)
			for i := range before.Pages[:2] {
				before.Pages[i].TextHash = strings.Repeat("a", 64)
				before.Issues = append(before.Issues, finding(before.Pages[i].URL, code))
			}
			for i := range after.Pages {
				p, digit := &after.Pages[i], fmt.Sprint(i+1)
				p.Title, p.MetaDescription, p.WordCount = "Boats "+digit, "Boats for hire "+digit, 500
				p.NormalizedTokenHash, p.CanonicalURL, p.CanonicalCount = strings.Repeat(digit, 64), p.URL, 1
			}
			want := map[string]string{a: "fixed"}
			if open != "" && code == "canonical_cycle" {
				for i := range after.Pages {
					if after.Pages[i].URL == open {
						after.Pages[i].CanonicalURL, after.Pages[i].CanonicalCount = c, 1
						after.Issues = []seo.DetectedIssue{finding(open, "canonical_target_redirect")}
					}
				}
				want = map[string]string{a: "fixed", b: "fixed"}
				want[open] = "still_failing"
			}
			got := map[string]string{}
			for _, f := range Compare(before, after).FindingChanges {
				if f.Code == code {
					got[f.URL] = f.Change
				}
			}
			if !maps.Equal(got, want) {
				t.Error(code, open, got)
			}
		}
	}
}

func TestPreferredPageClosedToSearch(t *testing.T) {
	const a, b = "https://site.test/a", "https://site.test/b"
	before, after := sampledRun(1, a, b), sampledRun(2, a, b)
	before.Issues = []seo.DetectedIssue{finding(a, "canonical_missing")}
	after.Pages[0].CanonicalURL, after.Pages[0].CanonicalCount = b, 1
	for _, closed := range []bool{false, true} {
		after.Pages[1].NoIndex = closed
		want := map[bool]string{false: "fixed", true: "unobserved"}[closed]
		if d := Compare(before, after); d.FindingCounts[want] != 1 {
			t.Error(closed, d.FindingCounts)
		}
	}
}

func TestMenuSentenceFitsThePages(t *testing.T) {
	const home, about = "https://site.test/", "https://site.test/about"
	for _, tc := range []struct {
		skip       [2]string
		want, miss string
	}{
		{[2]string{"", ""}, "no long menu", "at the top"},
		{[2]string{" skip_link=true", " skip_link=true"}, "at the top", "no long menu"},
		{[2]string{"", " skip_link=true"}, "marked area.", "menu"},
	} {
		r := sampledRun(1, home, about)
		for i, u := range []string{home, about} {
			f := finding(u, "main_landmark_missing")
			f.Severity, f.Details = seo.IssueInfo, "main_landmark_count=0"+tc.skip[i]
			r.Issues = append(r.Issues, f)
		}
		row := plainFindings(Build(r, BuildOptions{}))[0]
		if !strings.Contains(row.Impact, tc.want) || strings.Contains(row.Impact, tc.miss) {
			t.Error(tc, row.Impact)
		}
	}
}

// The examples stop at ten pages. The sentence must fit the page after them.
func TestMenuSentenceCountsEveryPage(t *testing.T) {
	var urls []string
	for i := range 12 {
		urls = append(urls, fmt.Sprintf("https://site.test/%d", i))
	}
	r := sampledRun(1, urls...)
	for i, u := range urls {
		f := finding(u, "main_landmark_missing")
		f.Severity, f.Details = seo.IssueInfo, "main_landmark_count=0"
		if i == 11 {
			f.Details += " skip_link=true"
		}
		r.Issues = append(r.Issues, f)
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; strings.Contains(row.Impact, "menu") {
		t.Error(row.Impact)
	}
}

func TestPageListFaults(t *testing.T) {
	d := DiscoveryAudit{Manifests: []seo.Manifest{{URL: "a", PartialReason: "invalid_or_incomplete"}, {URL: "b", PartialReason: "sample_limit"}, {URL: "c", PartialReason: "scope"}, {URL: "d", PartialReason: "http_error"}, {PartialReason: "invalid_location"}}}
	if got := d.Faults(); len(got) != 2 || got[0] != "The page list a could not be read to the end. Check its code." || got[1] != "The page list d did not open for us." {
		t.Error(got)
	}
}

// The site's own title is on every page. The extra heading is the fault.
func TestSurplusHeadingIsShown(t *testing.T) {
	var urls []string
	for i := range 6 {
		urls = append(urls, fmt.Sprintf("https://site.test/%d", i))
	}
	r := sampledRun(1, urls...)
	for i, u := range urls {
		page := `<h1 class="title">Shop</h1>`
		if i < 3 {
			page += fmt.Sprintf(`<h1 class="note">Offer %d</h1>`, i)
			r.Issues = append(r.Issues, finding(u, "multiple_h1"))
		}
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), u, []byte(page))
		if err != nil {
			t.Fatal(err)
		}
		r.Pages[i].Accessible, r.Pages[i].H1Count = doc.Accessibility, doc.H1Count
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Element, "note") || !strings.Contains(row.Scope, "The same element") {
		t.Error(row.Scope, row.Element)
	}
}

func TestHiddenCausesAreForReview(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b")
	for i, p := range r.Pages {
		f := finding(p.URL, "unlabelled_form_field")
		if i > 0 {
			f.Severity, f.Details = seo.IssueInfo, "unlabelled_fields=1 hidden_by_style=1"
		}
		r.Issues = append(r.Issues, f)
	}
	row := plainFindings(Build(r, BuildOptions{}))[0]
	if !strings.Contains(row.Scope, "Fix 1 of these pages and review the other 2.") || !strings.Contains(row.Impact, "On the pages for review, the page’s own styles hide it at first.") {
		t.Error(row)
	}
	// The hidden cause is on the page to fix. The other has a named twin.
	links := sampledRun(1, "https://site.test/", "https://site.test/a")
	warning, note := finding("https://site.test/", "unlabelled_link_element"), finding("https://site.test/a", "unlabelled_link_element")
	warning.Details, note.Severity = "unlabelled_links=2 hidden_by_style=1", seo.IssueInfo
	links.Issues = append(links.Issues, warning, note)
	if row := plainFindings(Build(links, BuildOptions{}))[0]; strings.Contains(row.Impact+row.Request, "hid") || !strings.Contains(row.Impact, "another link names each") {
		t.Error(row)
	}
	r.Issues = r.Issues[1:]
	if row = plainFindings(Build(r, BuildOptions{}))[0]; row.Priority != "P2" || !strings.Contains(row.Request, "Check whether visitors can open") {
		t.Error(row)
	}
}

func TestPreferredAddressWithWWW(t *testing.T) {
	for canonical, want := range map[string]string{"https://www.site.test/": "with or without www", "https://other.test/": "a different site address"} {
		r := sampledRun(1, "https://site.test/")
		r.Pages[0].CanonicalURL = canonical
		f := finding("https://site.test/", "canonical_host_differs")
		r.Issues = append(r.Issues, f)
		if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Problem, want) {
			t.Error(row.Problem)
		}
	}
	d := DiscoveryAudit{Manifests: []seo.Manifest{
		{URL: "https://www.site.test/sitemap.xml", Parent: "https://site.test/robots.txt", PartialReason: "scope"},
		{URL: "http://site.test/sitemap.xml", Parent: "https://site.test/list.xml", PartialReason: "scope"},
		{URL: "https://files.site.test/sitemap.xml", Parent: "https://site.test/robots.txt", PartialReason: "scope"},
	}}
	if f := d.Faults(); len(f) != 1 || !strings.Contains(f[0], "Start the review there") {
		t.Error(f)
	}
}

// Each statement must stay true when the review opened only a few addresses.
func TestReliabilityNamesWhatWasOpened(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a")
	html := renderOwner(t, Build(r, BuildOptions{}))
	for _, want := range []string{"Broken addresses: 0 of the 2 we opened", "We did not open every link", "share of pages it affects"} {
		if !strings.Contains(html, want) {
			t.Error(want)
		}
	}
}

func TestLinksToTheOtherFormOfTheAddress(t *testing.T) {
	r := sampledRun(1, "https://www.site.test/")
	for i := range 4 {
		r.Links = append(r.Links, LinkFact{SourceURL: "https://www.site.test/", TargetURL: fmt.Sprintf("https://site.test/%d", i%3)})
	}
	r.Links = append(r.Links, LinkFact{SourceURL: "https://www.site.test/", TargetURL: "https://other.test/"})
	d := Build(r, BuildOptions{})
	if d.Run.OtherForm != "site.test" || d.Run.OtherFormLinks != 3 || d.Health.Overall != nil || d.SampleHealth.Overall == nil {
		t.Error(d.Run, d.Health)
	}
	if html := renderOwner(t, d); !strings.Contains(html, "The pages link to 3 addresses at site.test") || !strings.Contains(html, "Score of the 1 page read.") {
		t.Error("the owner is not told")
	}
	// The site's own links are in the majority, or the site refused us.
	many := r
	for i := range 3 {
		many.Links = append(many.Links, LinkFact{SourceURL: "https://www.site.test/", TargetURL: fmt.Sprintf("https://www.site.test/%d", i), IsInternal: true})
	}
	if d := Build(many, BuildOptions{}); d.Health.Overall == nil || d.Run.OtherFormLinks != 0 {
		t.Error(d.Run, d.Health)
	}
	limited := r
	limited.Dispositions = map[string]string{"https://www.site.test/x": "rate_limited"}
	if d := Build(limited, BuildOptions{}); !strings.Contains(d.Health.UnavailableReason, "limited requests") {
		t.Error(d.Health.UnavailableReason)
	}
	r.Links = r.Links[:1] // One stray link does not make a sample.
	if d := Build(r, BuildOptions{}); d.Health.Overall == nil || d.Run.OtherFormLinks != 0 {
		t.Error(d.Run, d.Health)
	}
	// Two hosts of one crawl keep their own counts.
	r.Links = nil
	for i, host := range []string{"site.test", "blog.site.test", "blog.site.test"} {
		r.Links = append(r.Links, LinkFact{SourceURL: "https://www." + host + "/", TargetURL: fmt.Sprintf("https://%s/%d", host, i)})
	}
	if d := Build(r, BuildOptions{}); d.Run.OtherForm != "blog.site.test" || d.Run.OtherFormLinks != 2 {
		t.Error(d.Run.OtherForm, d.Run.OtherFormLinks)
	}
}

func TestExampleIsTheCommonCause(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b")
	for i, p := range r.Pages {
		body := `<footer><a href="/badge"><img></a></footer>`
		if i == 0 {
			body = `<a href="/rare"><img></a>` + body
		}
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Pages[i].Accessible = doc.Accessibility
		r.Issues = append(r.Issues, finding(p.URL, "unlabelled_link_element"))
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Element, "/badge") {
		t.Error(row.Element)
	}
}

func TestLongClassesLeaveTheExample(t *testing.T) {
	r := sampledRun(1, "https://site.test/")
	doc, err := extract.NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte(`<img class="`+strings.Repeat("c1-1 ", 40)+`" src="/team/people-at-work.jpg">`))
	if err != nil {
		t.Fatal(err)
	}
	r.Pages[0].Accessible = doc.Accessibility
	r.Issues = append(r.Issues, finding("https://site.test/", "missing_image_alt"))
	if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Element, "people-at-work.jpg") || strings.Contains(row.Element, "c1-1") {
		t.Error(row.Element)
	}
}

func TestSitemapThatIsAWebPage(t *testing.T) {
	d := DiscoveryAudit{Manifests: []seo.Manifest{{URL: "https://site.test//sitemap.xml", PartialReason: "web_page"}}}
	if f := d.Faults(); len(f) != 1 || !strings.Contains(f[0], "opens a web page, not a list") {
		t.Error(f)
	}
}

func renderOwner(t *testing.T, d ReportData) string {
	t.Helper()
	html, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	return html
}

// The page to fix has its own cause. The pages for review share another one.
func TestExampleBelongsToThePageToFix(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a", "https://site.test/b", "https://site.test/c")
	for i, p := range r.Pages {
		f := finding(p.URL, "unlabelled_link_element")
		f.Severity = seo.IssueInfo
		body := `<a href="/photos"></a><a href="/photos">Photos</a>`
		if i == 0 {
			f.Severity = seo.IssueWarning
			body = `<a href="/help"></a>` + body
		}
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Pages[i].Accessible = doc.Accessibility
		r.Issues = append(r.Issues, f)
	}
	if row := plainFindings(Build(r, BuildOptions{}))[0]; !strings.Contains(row.Element, "/help") {
		t.Error(row.Element)
	}
}

func TestCopiesHaveNoVote(t *testing.T) {
	g := IssueGroupSummary{Code: "unlabelled_link_element", Examples: []IssueExample{
		{URL: "a", Elements: []string{"own", "shared"}}, {URL: "a2", SamePage: true, Elements: []string{"own"}}, {URL: "a3", SamePage: true, Elements: []string{"own"}},
		{URL: "b", Elements: []string{"shared"}},
	}}
	if got := g.commonElement(g.Examples[0].Elements, []string{"a", "b"}); got != "shared" {
		t.Error(got)
	}
}

func TestMedianIsRoundedUp(t *testing.T) {
	r := sampledRun(1, "https://site.test/", "https://site.test/a")
	r.Pages[0].WordCount, r.Pages[1].WordCount = 5, 24
	if m := Build(r, BuildOptions{}).Coverage.MedianWordCount; m == nil || *m != 15 {
		t.Error(m)
	}
}

// The next preferred address must work, whatever was wrong with the last one.
func TestNextPreferredAddressMustWork(t *testing.T) {
	const a, b, c = "https://site.test/a", "https://site.test/b", "https://site.test/c"
	for name, tc := range map[string]struct {
		change func(*RunSnapshot)
		want   string
	}{
		"works":        {func(*RunSnapshot) {}, "fixed"},
		"closed":       {func(r *RunSnapshot) { r.Pages[1].NoIndex = true }, "unobserved"},
		"never read":   {func(r *RunSnapshot) { r.Pages[0].CanonicalURL = "https://site.test/far" }, "unobserved"},
		"in circles":   {func(r *RunSnapshot) { r.Issues = []seo.DetectedIssue{finding(a, "canonical_cycle")} }, "still_failing"},
		"redirects":    {func(r *RunSnapshot) { r.Issues = []seo.DetectedIssue{finding(a, "canonical_target_redirect")} }, "still_failing"},
		"names itself": {func(r *RunSnapshot) { r.Pages[0].CanonicalURL = a }, "fixed"},
		"a second one": {func(r *RunSnapshot) {
			r.Pages[0].CanonicalURL, r.Pages[0].CanonicalCount = a, 2
			r.Issues = []seo.DetectedIssue{finding(a, "canonical_invalid")}
		}, "still_failing"},
		"is gone": {func(r *RunSnapshot) { r.Pages[0].CanonicalURL, r.Pages[0].CanonicalCount = "", 0 }, "fixed"},
	} {
		before, after := sampledRun(1, a, b, c), sampledRun(2, a, b, c)
		before.Pages[0].CanonicalURL, before.Pages[0].CanonicalCount = c, 1
		before.Issues = []seo.DetectedIssue{finding(a, "canonical_target_broken")}
		after.Pages[0].CanonicalURL, after.Pages[0].CanonicalCount = b, 1
		tc.change(&after)
		for _, f := range Compare(before, after).FindingChanges {
			if f.Code == "canonical_target_broken" && f.Change != tc.want {
				t.Error(name, f.Change)
			}
		}
	}
}

func TestConflictingAddressNeedsOneThatWorks(t *testing.T) {
	const a, b, c = "https://site.test/a", "https://site.test/b", "https://site.test/c"
	for _, code := range []string{"canonical_conflict", "canonical_invalid"} {
		for closed, want := range map[bool]string{false: "fixed", true: "unobserved"} {
			before, after := sampledRun(1, a, b, c), sampledRun(2, a, b, c)
			before.Pages[0].CanonicalCount = 2
			before.Issues = []seo.DetectedIssue{finding(a, code)}
			after.Pages[0].CanonicalURL, after.Pages[0].CanonicalCount, after.Pages[1].NoIndex = b, 1, closed
			for _, f := range Compare(before, after).FindingChanges {
				if f.Code == code && f.Change != want {
					t.Error(code, closed, f.Change)
				}
			}
		}
	}
}

func TestHalfRepairedPicturesStayOpen(t *testing.T) {
	d := RunDiff{FindingChanges: []FindingChange{
		{URL: "https://site.test/a", Code: "missing_image_alt", Target: "https://site.test/1.png", Change: "fixed"},
		{URL: "https://site.test/a", Code: "missing_image_alt", Target: "https://site.test/2.png", Change: "unobserved"},
	}}
	if got := changeLines(d); len(got) != 0 {
		t.Error(got)
	}
}
