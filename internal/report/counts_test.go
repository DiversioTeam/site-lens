package report

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestControlCounts(t *testing.T) {
	snap := releaseEvidenceRun(t, 1)
	snap.Pages[0].Accessible.Controls = &seo.ControlNames{Buttons: 2, UnnamedButtons: 2, Fields: 2, UnlabelledFields: 2}
	got := buildAccessibilitySummary(indexRun(snap), map[string]int{"unnamed_button": 1, "unlabelled_form_field": 1})
	if *got.UnnamedButtons != 2 || *got.UnlabelledFields != 2 {
		t.Fatal(*got.UnnamedButtons, *got.UnlabelledFields)
	}
}
