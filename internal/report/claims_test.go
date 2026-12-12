package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestClaimRendersEscapeWitnessesAndKeepReasons(t *testing.T) {
	const untrusted = "<script>alert(123)</script>"
	a := &seo.ClaimAudit{RunID: 2, Claims: []seo.ClaimReview{{
		ApprovedClaim: seo.ApprovedClaim{ID: "pricing", Subject: untrusted, Owner: untrusted, Retest: "Check unit", Revisions: []seo.ClaimRevision{{Value: "8", Method: untrusted}}},
		Observations:  []seo.ClaimObservation{{RunID: 2, URL: "https://example.org/", State: "review", Reasons: []string{"missing_qualifier"}, Witness: &seo.ClaimWitness{Passage: 1, Text: untrusted, Hash: "text-digest"}, LinkEvidence: []seo.GraphAnchor{{Text: untrusted}}, Entity: &seo.ClaimEntityEvidence{State: "different", Observed: map[string][]string{"name": {untrusted}}}}},
	}}}
	for _, s := range []string{ClaimsMarkdown(a), string(ClaimsHTML(a))} {
		if strings.Contains(s, "<script>") || !strings.Contains(s, "alert(123)") || !strings.Contains(s, "missing_qualifier") || !strings.Contains(s, "text-digest") || !strings.Contains(s, "Check unit") {
			t.Fatal(s)
		}
	}
}
