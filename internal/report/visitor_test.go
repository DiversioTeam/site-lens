package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestForwardingOnly(t *testing.T) {
	r := sampledRun(1, "/old")
	r.Pages[0].RefreshURL = "/new"
	r.Pages[0].WordCount = 400
	r.Issues = []seo.DetectedIssue{finding("/old", "meta_refresh_redirect")}
	d := Build(r, BuildOptions{})
	html, _ := RenderStakeholderHTML(d)
	if technical, err := RenderTechnicalHTML(d); err != nil || !strings.Contains(technical, "<span>Typed JSON-LD Coverage</span><strong>No pages read</strong>") || !strings.Contains(RenderMarkdown(d), "Typed JSON-LD coverage unavailable") {
		t.Error("a share of no pages", err)
	}
	if strings.Contains(html, "destinations..") {
		t.Error("duplicate punctuation in score explanation")
	}
	if d.Health.Overall != nil || d.SampleHealth.Overall != nil || d.Coverage.MedianWordCount != nil || !strings.Contains(html, "The page forwards with an old method.") {
		t.Error(d.Health, d.Coverage)
	}
	r.Pages = append(r.Pages, sampledRun(2, "/new").Pages...)
	r.Pages[1].WordCount = 30
	if d = Build(r, BuildOptions{}); *d.Coverage.MedianWordCount != 30 || indexRun(r).denominator("missing_h1") != 1 {
		t.Error(d.Coverage)
	}
}

func TestSmallExclusionIsNeverFirst(t *testing.T) {
	r := sampledRun(1, "/", "/archive")
	r.BaseURL = "/"
	r.Pages[1].NoIndex = true
	i := finding("/archive", "noindex_robots_meta")
	i.Severity = seo.IssueInfo
	r.Issues = []seo.DetectedIssue{i}
	d := Build(r, BuildOptions{})
	if len(FirstRequests(d, 1)) > 0 || len(d.IssueGroups) != 1 {
		t.Error(FirstRequests(d, 1))
	}
}

func TestDistinctFindings(t *testing.T) {
	r := sampledRun(1, "/a", "/b", "/c", "/d", "/different")
	other := sampledRun(2, "/c", "/different")
	for _, run := range []*RunSnapshot{&r, &other} {
		for i := range run.Pages {
			p := &run.Pages[i]
			p.Title = "Same"
			if p.URL == "/different" {
				continue
			}
			p.TextHash = strings.Repeat("a", 64)
			p.Accessible.Locators = map[string][]string{"missing_h1": {"h1#same"}}
			run.Issues = append(run.Issues, finding(p.URL, "missing_h1"))
		}
	}
	d := Build(r, BuildOptions{})
	g := d.IssueGroups[0]
	if len(FirstRequests(d, 1)[0].Examples) != 1 || len(d.PriorityFixes[0].SampleURLs) != 1 {
		t.Error("repeated samples", d.PriorityFixes[0].SampleURLs)
	}
	if g.Count != 1 || g.EligibleCount != 2 || g.TemplatePages != 0 || len(g.Examples) != 4 || d.PriorityFixes[0].Affected != 1 || d.SeverityCounts["warning"] != 1 || *d.Health.SEO != *Build(other, BuildOptions{}).Health.SEO {
		t.Error(g, d.Health)
	}
	for _, diff := range []RunDiff{Compare(r, other), Compare(other, r)} {
		if diff.FindingCounts["still_failing"] != 1 || len(diff.FindingChanges) != 1 || diff.TotalIssuesDelta != 0 || diff.OverallScoreDelta == nil || *diff.OverallScoreDelta != 0 {
			t.Error(diff.FindingCounts, diff.TotalIssuesDelta, diff.ScoreUnavailableReason)
		}
	}
	r.Issues = append(r.Issues, finding("/a", "page_alias"))
	d = Build(r, BuildOptions{})
	html, _ := RenderStakeholderHTML(d)
	if strings.Contains(html, "The same page has two addresses") || !strings.Contains(html, "The same page has 4 addresses") || !strings.Contains(html, "/d</li>") {
		t.Error(plainFindings(d))
	}
	if diff := Compare(r, other); diff.FindingCounts["fixed"] > 0 || diff.FindingCounts["unobserved"] != 1 {
		t.Error(diff.FindingCounts)
	}
}

func TestWhyFewerTitles(t *testing.T) {
	r := sampledRun(1, "/one", "/two", "/other")
	r.Issues = []seo.DetectedIssue{finding("/one", "title_too_short")}
	for j := range r.Pages {
		r.Pages[j].Title = "A"
	}
	r.Pages[0].TextHash = strings.Repeat("a", 64)
	r.Pages[1].TextHash = r.Pages[0].TextHash
	check := func(want string) {
		got := plainFindings(Build(r, BuildOptions{}))[0].Scope
		if got != want {
			t.Error(got, want)
		}
	}
	check("1 of 2 distinct pages")
	r.Pages[1].NoIndex = true
	check("1 of 2 pages open to search")
	r.Pages[2].Title = ""
	check("1 of 1 page with titles")
}

func TestAliasRetestDoesNotInventRepairs(t *testing.T) {
	a, b := sampledRun(1, "/a", "/b"), sampledRun(2, "/b")
	for _, p := range []*PageFact{&a.Pages[0], &a.Pages[1], &b.Pages[0]} {
		p.TextHash = strings.Repeat("d", 64)
		p.DirectivesObserved = true
	}
	a.Pages[0].NoIndex = true
	a.Issues = []seo.DetectedIssue{finding("/a", "noindex_robots_meta")}
	if diff := Compare(a, b); diff.FindingCounts["fixed"] != 0 {
		t.Error("missing restriction called fixed", diff.FindingChanges)
	}
	a.Pages[0].NoIndex = false
	a.Pages[0].CanonicalURL = "/old"
	a.Pages[1].CanonicalURL = "/different"
	a.Issues = []seo.DetectedIssue{finding("/a", "canonical_target_broken")}
	if diff := Compare(a, b); diff.FindingCounts["fixed"] != 0 {
		t.Error("changed preference called fixed", diff.FindingChanges)
	}
	a.Issues = []seo.DetectedIssue{finding("/a", "page_alias")}
	if diff := Compare(a, b); diff.OverallScoreDelta != nil && *diff.OverallScoreDelta != 0 {
		t.Error("unverified alias change affected score", *diff.OverallScoreDelta)
	}
}

func TestSeveralAliases(t *testing.T) {
	r := sampledRun(1, "/one", "/one-copy", "/two", "/two-copy")
	for j := range r.Pages {
		r.Pages[j].TextHash = strings.Repeat([]string{"a", "b"}[j/2], 64)
	}
	r.Issues = []seo.DetectedIssue{finding("/one", "page_alias"), finding("/two", "page_alias")}
	html, _ := RenderStakeholderHTML(Build(r, BuildOptions{}))
	for _, url := range []string{"/one-copy", "/two-copy"} {
		if !strings.Contains(html, url) {
			t.Error("missing", url)
		}
	}
}

// Copies of a page add no weight to hints, warnings, previews or uncounted words.
func TestCopiesAddNoWeight(t *testing.T) {
	r := sampledRun(1, "/a", "/b", "/c", "/d", "/warned")
	for i := range r.Pages {
		if r.Pages[i].URL != "/warned" {
			r.Pages[i].TextHash = strings.Repeat("a", 64)
		}
		r.Pages[i].Lang = map[bool]string{true: "ja", false: "en"}[r.Pages[i].URL != "/warned"]
	}
	for _, u := range []string{"/a", "/b", "/c", "/d"} {
		hint := finding(u, "unlabelled_link_element")
		hint.Severity = seo.IssueInfo
		r.Issues = append(r.Issues, hint, finding(u, "og_title_missing"))
	}
	r.Issues = append(r.Issues, finding("/warned", "unlabelled_link_element"))
	d := Build(r, BuildOptions{})
	if d.Coverage.IncompletePreviews != 1 || *d.Coverage.DistinctPages != 2 || uncountedWords(d.Coverage) != "not counted for 1 of 2 pages" {
		t.Error(d.Coverage.IncompletePreviews, *d.Coverage.DistinctPages, uncountedWords(d.Coverage))
	}
	for _, g := range d.IssueGroups {
		if g.Code == "unlabelled_link_element" && (g.Count != 2 || g.InfoPages != 1 || g.Examples[0].URL != "/warned") {
			t.Error(g)
		}
	}
	var scopes []string
	for _, f := range plainFindings(d) {
		scopes = append(scopes, f.Scope)
	}
	if got := strings.Join(scopes, "|"); !strings.Contains(got, "2 of 2 distinct pages. Fix 1 of these pages and review the other 1.") || !strings.Contains(got, "1 of 2 distinct pages") {
		t.Error(got)
	}
	single := r
	single.Pages = append(r.Pages[:1:1], r.Pages[4])
	single.Issues = append(r.Issues[:2:2], r.Issues[len(r.Issues)-1])
	if one := Build(single, BuildOptions{}); *one.Health.Overall != *d.Health.Overall {
		t.Error(*one.Health.Overall, *d.Health.Overall)
	}
}

// A main area can be missing as a hint on one page and as a warning on another.
func TestMixedMainLandmark(t *testing.T) {
	r := sampledRun(1, "/a", "/b", "/c")
	hint := finding("/a", "main_landmark_missing")
	hint.Severity = seo.IssueInfo
	r.Issues = []seo.DetectedIssue{hint, finding("/b", "main_landmark_missing")}
	d := Build(r, BuildOptions{})
	if row := plainFindings(d)[0]; !strings.HasSuffix(row.Scope, ". Fix 1 of these pages and review the other 1.") || row.Examples[0] != "/b" {
		t.Error(row.Scope, row.Examples)
	}
}
