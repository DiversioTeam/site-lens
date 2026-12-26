package report

import (
	"strings"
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

// The label says what the number counts: controls, and not pages.
func TestControlLabels(t *testing.T) {
	two := 2
	data := ReportData{Accessibility: AccessibilitySummary{UnnamedButtons: &two, UnlabelledFields: &two}}
	for _, line := range []string{"**2** unnamed buttons", "**2** fields without a label"} {
		if !strings.Contains(RenderMarkdown(data), line) {
			t.Errorf("missing %q", line)
		}
	}
}
