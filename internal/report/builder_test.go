package report

import "testing"

func TestOldLinkNameEvidence(t *testing.T) {
	e := evidence{pages: map[string]PageFact{"p": {}}}
	p := e.pages["p"]
	p.Accessible.UnlabelledLinksEvaluated = true
	e.pages["p"] = p
	if got := e.missingFinding(FindingChange{URL: "p", Code: "unlabelled_link_element", Target: "/x"}, true); got != "unobserved" {
		t.Fatal(got)
	}
}
func TestDistinctBrokenFixes(t *testing.T) {
	f := buildPriorityFixes([]BrokenURLEntry{{URL: "a"}, {URL: "b"}}, nil, 2, map[string]bool{"a": true})
	if len(f) != 2 || f[0].Code == f[1].Code || f[1].Severity != "warning" {
		t.Fatal(f)
	}
}
func TestComparisonHeader(t *testing.T) {
	d := RunDiff{FindingCounts: map[string]int{}, FindingChanges: []FindingChange{{Code: "canonical_points_to_different_url", Target: "x"}}}
	if d.CountsTargets() {
		t.Error("canonical")
	}
	text := RenderDiffMarkdown(d)
	d.FindingCounts = nil
	if text != RenderDiffMarkdown(d) {
		t.Error("empty counts")
	}
}

func TestLinkRemovalIsNotARepair(t *testing.T) {
	snap := releaseEvidenceRun(t, 1)
	p := &snap.Pages[0]
	p.Accessible.LinkNamesEvaluated = true
	p.Accessible.UnlabelledLinksEvaluated = true
	if got := indexRun(snap).missingFinding(FindingChange{URL: p.URL, Code: "unlabelled_link_element", Target: "/a"}, true); got == "fixed" {
		t.Error(got)
	}
}
