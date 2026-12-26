package report

import (
	"strings"
	"testing"
)

func TestLegacyExhaustedWithSkippedAddresses(t *testing.T) {
	for reason, setting := range map[string]string{"query_family_limit": "max_query_variants", "session_limit": "max_session_paths", "calendar_limit": "max_calendar_pages", "template_limit": "templates[].max_urls"} {
		snap := sampledRun(1, "/")
		snap.Dispositions = map[string]string{"/": "evaluated", "/omitted": reason}
		data := Build(snap, BuildOptions{})
		if snap.Exhausted() || data.Health.Overall != nil || data.Run.CompletionReason != "budget" || data.Run.Waiting != 0 || len(data.Run.Notices) != 1 || !strings.Contains(data.Run.Notices[0], "crawl.growth."+setting) {
			t.Error(reason, data.Run)
		}
	}
}
