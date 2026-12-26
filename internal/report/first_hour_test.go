package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestBoundUnread(t *testing.T) {
	d := &seo.Discovery{Version: 1, Manifests: []seo.Manifest{{Kind: "urlset", Count: 230}}}
	run := RunSnapshot{Discovery: d, Dispositions: map[string]string{}}
	for i := range 230 {
		u := fmt.Sprintf("https://site.test/%03d", i)
		d.Memberships = append(d.Memberships, seo.Membership{URL: u, Position: i + 1})
		run.Dispositions[u] = "budget"
	}
	// A late duplicate is stronger evidence than another unknown address.
	d.Memberships = append(d.Memberships, d.Memberships[229])
	data := Build(run, BuildOptions{})
	if data.Discovery.Rows[0].Disposition != "conflict" {
		t.Error("lost unread conflict")
	}
	if len(data.Discovery.Rows) != 200 || len(data.Coverage.Dispositions) != 200 || data.Coverage.DispositionCounts["budget"] != 230 || len(run.Dispositions) != 230 || !strings.Contains(RenderMarkdown(data), "30 unread") {
		t.Fatal(len(data.Discovery.Rows), len(data.Coverage.Dispositions))
	}
}

func TestScoreForSample(t *testing.T) {
	run := sampledRun(1, "/a", "/b")
	run.CompletionReason = "budget"
	run.Dispositions = map[string]string{"/c": "budget"}
	d := Build(run, BuildOptions{BaselineRun: &run})
	html, err := RenderStakeholderHTML(d)
	if err != nil || !strings.Contains(RenderMarkdown(d), "Sample score for the 2 pages read") || d.Health.Overall != nil || d.Diff.OverallScoreDelta != nil || strings.Contains(html, "N/A") || !strings.Contains(html, "Score of the 2 pages read. The site has more.") {
		t.Fatal(err, d.Health)
	}
}

func TestTruthfulChecks(t *testing.T) {
	r := sampledRun(1, "/")
	r.SiteAIReadiness = &seo.SiteAIReadiness{LLMSTxtStatus: 403}
	r.Issues = []seo.DetectedIssue{finding("/", "ai_training_crawler_blocked")}
	d := Build(r, BuildOptions{BaselineRun: &r})
	d.Entities = &seo.EntityAudit{Coverage: seo.EntityCoverage{Pages: 1, MarkupObserved: 1}}
	html, _ := RenderStakeholderHTML(d)
	md := RenderMarkdown(d)
	if strings.Contains(html, "403 (0 B)") || strings.Contains(md, "403 (0 bytes)") || !strings.Contains(md, "Alternate markup checked") || d.Diff.FindingCounts["still_failing"] != 0 {
		t.Error("misleading evidence")
	}
	one := RunDiff{IssueCodeDeltas: make([]IssueCodeDelta, 11)}
	if !strings.Contains(RenderDiffMarkdown(one), "and 1 more check |") {
		t.Error("one hidden change")
	}
	diff := RunDiff{IssueCodeDeltas: make([]IssueCodeDelta, 12)}
	diff.IssueCodeDeltas[11] = IssueCodeDelta{BaseCount: 1, TargetCount: 3, Delta: 2}
	if !strings.Contains(RenderDiffMarkdown(diff), "and 2 more checks | 1 | 3 | +2") {
		t.Error("hidden changes")
	}
}

func TestUncountedWords(t *testing.T) {
	run := sampledRun(1, "/a")
	run.Pages[0].Lang = "ja"
	data := Build(run, BuildOptions{})
	body, _ := json.Marshal(data.Coverage)
	if !strings.Contains(string(body), `"median_word_count":null`) || !strings.Contains(RenderMarkdown(data), "not counted") {
		t.Fatal(string(body))
	}
}
