package report

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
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

func TestForwardCopyAndMedian(t *testing.T) {
	r := sampledRun(1)
	r.CreatedAt = "2026-12-26T18:42:00Z"
	r.Attempted = 15
	r.Scheduled = 25
	r.SavedPagesCount = 15
	for j := range 15 {
		r.Pages = append(r.Pages, PageFact{URL: fmt.Sprint(j), StatusCode: 200, ContentType: "text/html", Lang: "ja"})
	}
	r.Pages[0].Lang = "en"
	r.Pages[0].WordCount = 191
	r.Pages[0].Accessible.Elements = map[string][]string{"unnamed_button": {"<button>" + strings.Repeat("本", 120), "SECOND"}}
	r.Issues = []seo.DetectedIssue{finding("0", "unnamed_button"), finding("0", "thin_content"), finding("0", "missing_title")}
	r.Issues[2].Severity = seo.IssueError
	d := Build(r, BuildOptions{})
	h, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"26 December 2026", "The site has at least 10 more addresses. This report covers the first 15 pages.", "speed, forms, payments", "&lt;button&gt;", "Fix first", "Plan a fix", "Review", "not counted for 14 of 15 pages"} {
		if !strings.Contains(h, s) {
			t.Error(s)
		}
	}
	for _, s := range []string{"technical.html", "Addresses checked", "P0", "P1", "P2", "SECOND", strings.Repeat("本", 113), "191", "<button>"} {
		if strings.Contains(h, s) {
			t.Error(s)
		}
	}
	if d.Coverage.MedianWordCount != nil || !strings.Contains(RenderMarkdown(d), "not counted for 14 of 15 pages") {
		t.Error("sparse median")
	}
	r.Pages = r.Pages[:2]
	if n := Build(r, BuildOptions{}).Coverage.MedianWordCount; n == nil || *n != 191 {
		t.Error("lost count at half")
	}
}

func TestStakeholderContrast(t *testing.T) {
	h, _ := RenderStakeholderHTML(ReportData{})
	roots := regexp.MustCompile(`:root\s*\{([^}]+)\}`).FindAllStringSubmatch(h, -1)
	if len(roots) != 2 || !strings.Contains(h, "@media screen and (prefers-color-scheme: dark)") || !strings.Contains(h, "@media print") {
		t.Fatal("need light, dark and print styles")
	}
	for j, root := range roots {
		colors := map[string]float64{}
		for _, pair := range regexp.MustCompile(`--([a-z]+):\s*#([0-9a-fA-F]{6})`).FindAllStringSubmatch(root[1], -1) {
			for i, weight := range []float64{0.2126, 0.7152, 0.0722} {
				v, _ := strconv.ParseUint(pair[2][2*i:2*i+2], 16, 8)
				f := float64(v) / 255
				if f <= 0.04045 {
					f /= 12.92
				} else {
					f = math.Pow((f+0.055)/1.055, 2.4)
				}
				colors[pair[1]] += weight * f
			}
		}
		for _, bg := range []string{"bg", "surface", "raised"} {
			for _, fg := range []string{"text", "muted", "link", "warn", "err", "ok"} {
				a, hasBG := colors[bg]
				b, hasFG := colors[fg]
				if !hasBG || !hasFG {
					t.Fatalf("missing theme colors %s/%s", fg, bg)
				}
				if j == 1 {
					a, b = b, a
				}
				if ratio := (a + .05) / (b + .05); ratio < 4.5 {
					t.Errorf("theme %d %s on %s %.2f", j, fg, bg, ratio)
				}
			}
		}
	}
}

// The loader can supply the original sample separately for scoring when
// one page is excluded from search. Keep the public count filtered.
func TestPreviewScoreKeepsSample(t *testing.T) {
	r := sampledRun(1, "/", "/private")
	r.Pages[1].NoIndex = true
	r.Issues = []seo.DetectedIssue{finding("/", "og_title_missing")}
	r.ScoreIssues = []seo.DetectedIssue{r.Issues[0], finding("/private", "og_image_missing")}
	d := Build(r, BuildOptions{})
	if *d.Health.SEO != 93 || d.Coverage.IncompletePreviews != 1 || plainFindings(d)[0].Request != "Add a title for shared links" {
		t.Error(*d.Health.SEO, d.Coverage.IncompletePreviews)
	}
}
