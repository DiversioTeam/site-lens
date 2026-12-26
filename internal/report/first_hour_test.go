package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestBoundUnread(t *testing.T) {
	d := &seo.Discovery{Version: 1, Manifests: []seo.Manifest{{Kind: "urlset", Count: 230}}}
	run := RunSnapshot{Discovery: d, Dispositions: map[string]string{}}
	for i := range 230 {
		u := fmt.Sprintf("https://site.test/%03d", i)
		d.Memberships = append(d.Memberships, seo.Membership{URL: u, Position: i + 1})
		run.Dispositions[u] = "budget"
	}
	// A late duplicate is stronger evidence than another unknown address.
	d.Memberships = append(d.Memberships, d.Memberships[229])
	data := Build(run, BuildOptions{})
	if data.Discovery.Rows[0].Disposition != "conflict" {
		t.Error("lost unread conflict")
	}
	if len(data.Discovery.Rows) != 200 || len(data.Coverage.Dispositions) != 200 || data.Coverage.DispositionCounts["budget"] != 230 || len(run.Dispositions) != 230 || !strings.Contains(RenderMarkdown(data), "30 unread") {
		t.Fatal(len(data.Discovery.Rows), len(data.Coverage.Dispositions))
	}
}
