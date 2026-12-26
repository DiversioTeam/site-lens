package adapter

import (
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// An address that was left out makes every later review partial, whatever the reason.
func TestLeftOutAddressesMakeReviewsPartial(t *testing.T) {
	for _, reason := range []string{"budget", "request_limit", "sign_in"} {
		snap := report.RunSnapshot{State: "completed", CompletionReason: "exhausted", Dispositions: map[string]string{"https://site.test/a": reason}}
		c := overlapCorpus{audit: &seo.OverlapAudit{}}
		c.context(snap)
		if !slices.Contains(c.audit.Limitations, "partial_sample") {
			t.Error("overlap", reason, c.audit.Limitations)
		}
		if !incompleteProfileEvidence(reason) {
			t.Error("profile", reason)
		}
	}
}
