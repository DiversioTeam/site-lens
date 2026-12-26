package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestPreviewUnion(t *testing.T) {
	r := sampledRun(1, "/a", "/b")
	r.Issues = []seo.DetectedIssue{finding("/b", "twitter_card_missing")}
	clean := Build(r, BuildOptions{})
	if *clean.Health.SEO != 100 || len(plainFindings(clean)) != 0 || clean.Coverage.IncompletePreviews != 0 {
		t.Error(clean.Health, plainFindings(clean))
	}
	r.Issues = append(r.Issues, finding("/a", "og_image_missing"))
	d := Build(r, BuildOptions{})
	if got := plainFindings(d)[0]; got.Request != "Add a picture for shared links" || got.Affected != 1 || fmt.Sprint(got.Examples) != "[/a]" {
		t.Error(got)
	}
	before := r
	r.Issues = append(r.Issues, finding("/a", "og_description_missing"), finding("/b", "og_title_missing"))
	d = Build(r, BuildOptions{BaselineRun: &before})
	if *d.Health.SEO != 93 || *d.Diff.SEOScoreDelta != -4 || d.Coverage.IncompletePreviews != 2 {
		t.Error(*d.Health.SEO, d.Diff)
	}
}

func TestOwnerPriorities(t *testing.T) {
	r := sampledRun(1)
	for j := range 15 {
		u := fmt.Sprintf("/%d", j)
		r.Pages = append(r.Pages, PageFact{URL: u, StatusCode: 200, ContentType: "text/html"})
		i := finding(u, "unlabelled_link_element")
		if j < 11 {
			i.Severity = seo.IssueInfo
		}
		r.Issues = append(r.Issues, i, finding(u, "thin_content"), finding(u, "canonical_missing"))
		if j < 7 {
			r.Issues = append(r.Issues, finding(u, "missing_image_alt"))
		}
		if j == 0 {
			r.Issues = append(r.Issues, finding(u, "missing_title"), finding(u, "missing_h1"))
		}
	}
	d := Build(r, BuildOptions{})
	rows := plainFindings(d)
	if rows[0].Problem != explanations["missing_image_alt"].Problem || rows[1].Affected != 4 || rows[1].Examples[0] == "/0" || !strings.Contains(rows[1].Scope, "11") {
		t.Error(rows)
	}
	for _, key := range []string{"seo", "overall"} {
		for _, reason := range d.Health.Causes[key] {
			if reason == explanations["thin_content"].Problem || reason == explanations["canonical_missing"].Problem {
				t.Error(key, reason)
			}
		}
	}
	html, _ := RenderStakeholderHTML(d)
	for _, want := range []string{"The page has little text.", "Check that it answers what visitors come for.", "This matters only when the same page opens at more than one address."} {
		if !strings.Contains(html, want) {
			t.Error(want)
		}
	}
}
