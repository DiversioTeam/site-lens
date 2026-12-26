package report

import "testing"

func TestStillGone(t *testing.T) {
	snap := releaseEvidenceRun(t, 1)
	snap.Attempts = append(snap.Attempts, AttemptFact{URL: "gone", StatusCode: new(410)})
	if d := Compare(snap, snap); len(d.StillBrokenURLs) != 1 || len(d.WithdrawnURLs) != 1 {
		t.Fatal(d.StillBrokenURLs, d.WithdrawnURLs)
	}
}
