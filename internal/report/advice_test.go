package report

import (
	"github.com/DiversioTeam/site-lens/pkg/seo"
	"strings"
	"testing"
)

func TestCanonicalLinkEvidenceIgnoresUncheckedTargets(t *testing.T) {
	run := sampledRun(1, "/", "/unchecked", "/verified", "/final")
	run.Pages[0].Accessible.LinkElements = map[string]string{"/unchecked": "bad", "/verified": "good"}
	run.Pages[1].CanonicalURL = "/unread"
	run.Pages[2].CanonicalURL = "/final"
	run.Links = []LinkFact{{SourceURL: "/", TargetURL: "/unchecked", IsInternal: true}, {SourceURL: "/", TargetURL: "/verified", IsInternal: true}}
	i := finding("/", "internal_link_to_noncanonical_url")
	if got := indexRun(run).elements(i); len(got) != 1 || got[0] != "good" {
		t.Error(got)
	}
}

func TestAliasCountsAndRealPeer(t *testing.T) {
	run := sampledRun(1, "/", "/index.html", "/other")
	for j := range run.Pages {
		run.Pages[j].Title = "A title"
		run.Pages[j].TextHash = strings.Repeat("a", 64)
	}
	run.Pages[2].TextHash = strings.Repeat("b", 64)
	run.Issues = []seo.DetectedIssue{finding("/", "duplicate_title"), finding("/other", "duplicate_title")}
	d := Build(run, BuildOptions{})
	if d.Coverage.SavedHTMLPages != 3 || d.IssueGroups[0].EligibleCount != 2 || d.IssueGroups[0].Count != 2 {
		t.Fatal(d.IssueGroups)
	}
}

func TestTemplateSkipsDoNotPromoteRareContentSkip(t *testing.T) {
	run := sampledRun(1)
	for j := range 15 {
		u := string(rune('a' + j))
		p := PageFact{URL: u, StatusCode: 200, ContentType: "text/html"}
		skip := finding(u, "heading_level_skip")
		if j < 13 {
			p.Accessible.Locators = map[string][]string{"heading_level_skip": {"h5#notice"}}
			skip.Severity = seo.IssueInfo
		}
		run.Pages = append(run.Pages, p)
		run.Issues = append(run.Issues, skip)
		if j < 10 {
			run.Issues = append(run.Issues, finding(u, "html_lang_missing"))
		}
	}
	d := Build(run, BuildOptions{})
	rows := FirstRequests(d, 2)
	technical, err := RenderTechnicalHTML(d)
	if err != nil || !strings.Contains(technical, "h5#notice") || rows[0].Request != "Set the page language" || rows[1].Scope != "15 of 15 pages. Fix 2 of these pages and review the other 13." {
		t.Error(rows, err)
	}
}

func TestScoresMultiplyBrokenAddressesAndRescoreBothRuns(t *testing.T) {
	before := sampledRun(1, "/a")
	before.Attempts = append(before.Attempts, AttemptFact{URL: "/bad", StatusCode: new(404)})
	before.Issues = []seo.DetectedIssue{finding("/a", "viewport_missing"), finding("/a", "missing_title")}
	after := sampledRun(2, "/a")
	after.Attempts = append(after.Attempts, AttemptFact{URL: "/bad", StatusCode: new(200)})
	old := Build(before, BuildOptions{})
	d := Build(after, BuildOptions{BaselineRun: &before})
	if *old.Health.Technical != 49 || *old.Health.SEO != 62 || *d.Diff.TechnicalScoreDelta != 51 || *d.Diff.SEOScoreDelta != 38 || d.Diff.ScoreModel != ScoreModel {
		t.Fatal(old.Health, d.Diff)
	}
	for _, text := range []string{"The page does not tell phones how to fit it on screen.", "Some addresses did not work."} {
		if !strings.Contains(RenderMarkdown(old), text) {
			t.Error(text)
		}
	}
}
