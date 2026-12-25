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
