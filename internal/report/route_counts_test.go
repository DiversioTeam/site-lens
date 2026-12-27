package report

import (
	"strings"
	"testing"
)

func TestRouteCounts(t *testing.T) {
	for _, tc := range []struct {
		conflict, unknown, consistent int
		want                          string
	}{
		{0, 0, 0, "nothing to compare"},
		{0, 0, 7, "7 consistent"},
		{1, 0, 0, "1 conflict"},
		{2, 1, 3, "2 conflicts · 1 unknown · 3 consistent"},
	} {
		counts := map[string]int{"conflict": tc.conflict, "unknown": tc.unknown, "consistent": tc.consistent}
		if got := routeCounts(counts); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
		if md := discoveryMarkdown(&DiscoveryAudit{Counts: counts}, 5); !strings.Contains(md, "All routes · "+tc.want+"\n") {
			t.Errorf("summary: %s", md)
		}
	}
}
