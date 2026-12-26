package report

import (
	"github.com/DiversioTeam/site-lens/pkg/seo"
	"strings"
	"testing"
)

func TestForwardingOnly(t *testing.T) {
	r := sampledRun(1, "/old")
	r.Pages[0].RefreshURL = "/new"
	r.Pages[0].WordCount = 400
	r.Issues = []seo.DetectedIssue{finding("/old", "meta_refresh_redirect")}
	d := Build(r, BuildOptions{})
	html, _ := RenderStakeholderHTML(d)
	if d.Health.Overall != nil || d.SampleHealth.Overall != nil || d.Coverage.MedianWordCount != nil || !strings.Contains(html, "The page forwards with an old method.") {
		t.Error(d.Health, d.Coverage)
	}
	r.Pages = append(r.Pages, sampledRun(2, "/new").Pages...)
	r.Pages[1].WordCount = 30
	if d = Build(r, BuildOptions{}); *d.Coverage.MedianWordCount != 30 || indexRun(r).denominator("missing_h1") != 1 {
		t.Error(d.Coverage)
	}
}
