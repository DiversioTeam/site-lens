package report

import (
	"strings"
	"testing"
)

func TestIncompleteMarkdown(t *testing.T) {
	for _, reason := range []string{"rate_limited", "incomplete_body"} {
		snap := releaseEvidenceRun(t, 1)
		snap.Dispositions["other"] = reason
		text := RenderMarkdown(Build(snap, BuildOptions{}))
		if !strings.Contains(text, "No confirmed broken URLs") || !strings.Contains(text, "--status all") || strings.Contains(text, "later..") {
			t.Error(reason)
		}
	}
}
