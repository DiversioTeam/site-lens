package report

import (
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// A saved report keeps the links that its own rules judged.
func TestOldLinksFollowTheRulesOfTheRun(t *testing.T) {
	const page, dead, old = "https://site.test/", "https://site.test/dead", "https://site.test/old"
	for version, want := range map[string]int{"extraction-issues-v25": 1, "extraction-issues-v26": 1, "extraction-issues-v27": 2} {
		run := RunSnapshot{RunID: 1, RuleVersion: version, NormalizationVersion: "url-v6",
			Pages: []PageFact{{URL: page, StatusCode: 200, ContentType: "text/html", Accessible: seo.AccessibilitySignals{LinkElements: map[string]string{dead: "<a dead>", "http://site.test/old": "<a old>"}}}},
			Links: []LinkFact{{SourceURL: page, TargetURL: dead, IsInternal: true}, {SourceURL: page, TargetURL: "http://site.test/old"}, {SourceURL: page, TargetURL: "http://other.test/"}},
			Attempts: []AttemptFact{
				{URL: page, StatusCode: new(200)},
				{URL: dead, StatusCode: new(404), ErrorType: "client_error"},
				{URL: old, StatusCode: new(404), ErrorType: "client_error"},
			},
			Issues: []seo.DetectedIssue{{URL: page, Code: extract.IssueCodeBrokenInternalLink, RuleVersion: version}},
		}
		e := indexRun(run)
		if got := len(e.links[page]); got != want {
			t.Errorf("%s: %d links, want %d", version, got, want)
		}
		if got := e.elements(run.Issues[0]); len(got) != want || got[0] != "<a dead>" {
			t.Errorf("%s: elements %q", version, got)
		}
		if got := len(e.findingKeys()); got != want {
			t.Errorf("%s: %d findings, want %d", version, got, want)
		}
	}
}

func TestBothSpellingsOfOneLink(t *testing.T) {
	const page = "https://site.test/"
	e := indexRun(RunSnapshot{RuleVersion: extract.DefaultIssueRuleVersion, Links: []LinkFact{
		{SourceURL: page, TargetURL: "http://site.test/a"}, {SourceURL: page, TargetURL: "https://site.test/a", IsInternal: true}, {SourceURL: page, TargetURL: "http://site.test/a"},
	}})
	if got := e.links[page]["https://site.test/a"].written; !slices.Equal(got, []string{"http://site.test/a", "https://site.test/a"}) {
		t.Errorf("got %q", got)
	}
}
