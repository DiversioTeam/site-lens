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
