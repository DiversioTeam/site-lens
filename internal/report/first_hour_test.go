package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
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
	if len(data.Discovery.Rows) != 200 || len(data.Coverage.Dispositions) != 200 || data.Coverage.DispositionCounts["budget"] != 230 || len(run.Dispositions) != 230 || !strings.Contains(RenderMarkdown(data), "**Unread addresses:** 30 left out") {
		t.Fatal(len(data.Discovery.Rows), len(data.Coverage.Dispositions))
	}
}

func TestScoreForSample(t *testing.T) {
	run := sampledRun(1, "/a", "/b")
	run.CompletionReason = "budget"
	run.Dispositions = map[string]string{"/c": "budget"}
	d := Build(run, BuildOptions{BaselineRun: &run})
	html, err := RenderStakeholderHTML(d)
	if err != nil || !strings.Contains(RenderMarkdown(d), "Sample score for the 2 pages read") || d.Health.Overall != nil || d.Diff.OverallScoreDelta != nil || strings.Contains(html, "N/A") || !strings.Contains(html, "Score of the 2 pages read. The site has more.") {
		t.Fatal(err, d.Health)
	}
}

func TestTruthfulChecks(t *testing.T) {
	r := sampledRun(1, "/")
	r.SiteAIReadiness = &seo.SiteAIReadiness{LLMSTxtStatus: 403}
	r.Issues = []seo.DetectedIssue{finding("/", "ai_training_crawler_blocked")}
	d := Build(r, BuildOptions{BaselineRun: &r})
	d.Entities = &seo.EntityAudit{Coverage: seo.EntityCoverage{Pages: 1, MarkupObserved: 1}}
	html, _ := RenderStakeholderHTML(d)
	md := RenderMarkdown(d)
	if strings.Contains(html, "403 (0 B)") || strings.Contains(md, "403 (0 bytes)") || !strings.Contains(md, "Alternate markup checked") || d.Diff.FindingCounts["still_failing"] != 0 {
		t.Error("misleading evidence")
	}
	one := RunDiff{IssueCodeDeltas: make([]IssueCodeDelta, 11)}
	if !strings.Contains(RenderDiffMarkdown(one), "and 1 more check |") {
		t.Error("one hidden change")
	}
	diff := RunDiff{IssueCodeDeltas: make([]IssueCodeDelta, 12)}
	diff.IssueCodeDeltas[11] = IssueCodeDelta{BaseCount: 1, TargetCount: 3, Delta: 2}
	if !strings.Contains(RenderDiffMarkdown(diff), "and 2 more checks | 1 | 3 | +2") {
		t.Error("hidden changes")
	}
}

func TestUncountedWords(t *testing.T) {
	run := sampledRun(1, "/a")
	run.Pages[0].Lang = "ja"
	data := Build(run, BuildOptions{})
	body, _ := json.Marshal(data.Coverage)
	if !strings.Contains(string(body), `"median_word_count":null`) || !strings.Contains(RenderMarkdown(data), "not counted") {
		t.Fatal(string(body))
	}
}

func TestPlainStakeholderReport(t *testing.T) {
	run := sampledRun(1, "/a", "/b", "/c", "/d", "/e")
	for _, url := range []string{"/a", "/b", "/c", "/d"} {
		run.Issues = append(run.Issues, finding(url, "missing_h1"))
	}
	d := Build(run, BuildOptions{})
	d.Graph = &seo.GraphAudit{Reachable: 1, Pages: 5}
	body, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"missing_h1", "Missing H1", "&lt;main", "deterministic-v", "extraction-issues", "header evidence", "Reachable from the starting page", "/d</li>"} {
		if strings.Contains(body, bad) {
			t.Error(bad)
		}
	}
	for _, want := range []string{"4 of 5 pages", "Add a main heading", "/a</li>", "/c</li>"} {
		if !strings.Contains(body, want) {
			t.Error(want)
		}
	}
}

func TestNavigationCountsStayTechnical(t *testing.T) {
	d := Build(sampledRun(1, "/a", "/b"), BuildOptions{})
	d.Graph = &seo.GraphAudit{Reachable: 2, Pages: 2}
	for depth := range 2 {
		d.Run.DepthReached = depth
		body, err := RenderStakeholderHTML(d)
		tech, techErr := RenderTechnicalHTML(d)
		if err != nil || techErr != nil || !strings.Contains(tech, "Addresses checked") || !strings.Contains(tech, "Reachable from the starting page") || strings.Contains(body, "Reachable from the starting page") {
			t.Error(depth, err)
		}
	}
}

func TestEveryFindingExplained(t *testing.T) {
	for _, rule := range extract.IssueRuleDefinitions() {
		entry := explanations[rule.Code]
		if entry.Problem == "" || entry.Impact == "" || actions[rule.Code] == "" {
			t.Error(rule.Code)
		}
	}
}

func TestLeftOutReasons(t *testing.T) {
	for _, d := range []map[string]string{{"a": "sign_in"}, {"b": "calendar_limit"}, {"a": "sign_in", "b": "calendar_limit"}} {
		r := sampledRun(1, "/")
		r.Dispositions = d
		html, _ := RenderStakeholderHTML(Build(r, BuildOptions{}))
		if strings.Contains(html, "sign-in") != (d["a"] != "") || strings.Contains(html, "similar pages") != (d["b"] != "") {
			t.Error(d)
		}
	}
}

func TestSearchDenominator(t *testing.T) {
	r := sampledRun(1, "/", "/cart")
	r.Pages[1].NoIndex = true
	r.Issues = []seo.DetectedIssue{finding("/", "canonical_missing")}
	data := Build(r, BuildOptions{})
	if data.IssueGroups[0].EligibleCount != 1 || plainFindings(data)[0].Scope != "1 of 1 page open to search" {
		t.Error(data.IssueGroups)
	}
	r.Issues = []seo.DetectedIssue{finding("/cart", "noindex_robots_meta"), finding("/", "noindex_robots_meta")}
	r.Pages[0].NoIndex = true
	data = Build(r, BuildOptions{})
	if data.Health.Overall != nil || data.Coverage.NoindexPages != 2 || data.IssueGroups[0].EligibleCount != 2 {
		t.Error(data.Health)
	}
}

func TestForwardReport(t *testing.T) {
	const a = "https://site.test/a"
	const b = "http://site.test/b"
	r := sampledRun(1, a, b)
	r.Attempted = 2
	r.Scheduled = 27
	r.SavedPagesCount = 2
	r.SiteAIReadiness = &seo.SiteAIReadiness{Crawlers: []seo.AICrawlerPolicy{{Role: seo.AICrawlerRoleUser, UserAgent: "FirstBot", Allowed: true}, {Role: seo.AICrawlerRoleSearch, UserAgent: "SecondBot", Allowed: true}, {Role: seo.AICrawlerRoleTraining, UserAgent: "CollectorBot"}}}
	r.Issues = []seo.DetectedIssue{finding(a, "og_title_missing"), finding(a, "og_description_missing"), finding(b, "twitter_card_missing"), finding(a, "og_image_missing"), finding(a, "unnamed_button"), finding(b, "unnamed_button"), finding(b, "missing_h1"), finding("javascript:alert(1)", "unlabelled_link_element")}
	d := Build(r, BuildOptions{})
	d.Coverage.UnreadOmitted = 12
	body, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(body, "</header>")
	if !strings.Contains(header, "We reviewed 2 pages.") || !strings.Contains(header, "Give each button a name") {
		t.Error(header[len(header)-min(380, len(header)):])
	}
	for _, v := range []string{"Assistants that answer questions", "Collectors of training text", "@media print", "Your choice, no fault.", `rel="noreferrer noopener"`, `href="https://site.test/a"`, `href="http://site.test/b"`, "The site names at least 25 more addresses", "Each score is out of 100.", "Link previews are incomplete.</strong><div>1 of 2 pages"} {
		if !strings.Contains(body, v) {
			t.Error(v)
		}
	}
	for _, v := range []string{"FirstBot", "SecondBot", "12 unread", "Shared links have no", `href="javascript:`, "#ZgotmplZ"} {
		if strings.Contains(body, v) {
			t.Error(v)
		}
	}
}
func TestNumberedRules(t *testing.T) {
	for _, v := range []int{9, 22, 23, 24, 100} {
		e := evidence{run: RunSnapshot{RuleVersion: fmt.Sprintf("extraction-issues-v%d", v)}}
		if e.eligible(PageFact{NoIndex: true}, "canonical_missing") != (v < 23) {
			t.Error(v)
		}
	}
}
func TestPausedAddressCounts(t *testing.T) {
	run := sampledRun(1, "/")
	run.State = "paused"
	run.Attempted = 4
	run.SavedPagesCount = 1
	run.FailedAttempts = 2
	run.Dispositions = map[string]string{"/private": "blocked"}
	run.Attempts = append(run.Attempts, AttemptFact{URL: "/file", StatusCode: new(200)}, AttemptFact{URL: "/bad", StatusCode: new(404)}, AttemptFact{URL: "/private", ErrorType: string(seo.AttemptRobotsDenied)})
	data := Build(run, BuildOptions{})
	raw, err := json.Marshal(data.Run)
	var counts map[string]any
	if err != nil || json.Unmarshal(raw, &counts) != nil || counts["failed_attempts"] != float64(2) || counts["failed"] != float64(1) || counts["not_allowed"] != float64(1) || data.Run.Attempted-data.Run.FailedAttempts != data.Run.Read {
		t.Errorf("unexpected attempt counts %s", raw)
	}
	page, _ := RenderStakeholderHTML(data)
	for _, s := range []string{"We reviewed 1 page.", "Addresses read</span><strong>2", "asked us to skip</span><strong>1", "failed</span><strong>1", "No score. The review is paused", "We have not checked access yet"} {
		if !strings.Contains(page, s) {
			t.Error(s)
		}
	}
}
func TestSearchExclusions(t *testing.T) {
	a, b := sampledRun(1, "/", "/two"), sampledRun(2, "/", "/two")
	a.BaseURL = "/"
	b.BaseURL = "/"
	a.Issues = []seo.DetectedIssue{finding("/", "canonical_missing"), finding("/", "thin_content")}
	b.Pages[0].NoIndex = true
	b.Issues = []seo.DetectedIssue{finding("/", "x_robots_noindex"), finding("/two", "unnamed_button")}
	for i := range 2 {
		if i == 1 {
			b.Pages[1].NoIndex = true
			b.Issues = append(b.Issues, finding("/two", "noindex_robots_meta"))
		}
		d := Build(b, BuildOptions{BaselineRun: &a})
		if d.Diff.AIGEOScoreDelta != nil || d.Diff.SEOScoreDelta != nil || d.Diff.OverallScoreDelta != nil || d.Diff.FindingCounts["excluded_from_search"] != 2 || d.Diff.ScoreUnavailableReason == "" {
			t.Error(d.Diff)
		}
		if i == 1 && (d.Health.SEO != nil || d.Health.Overall != nil || d.SampleHealth.Overall != nil) {
			t.Error(d.Health)
		}
		if !strings.Contains(plainFindings(d)[0].Request, "search") {
			t.Error(plainFindings(d)[0])
		}
	}
}
func TestSettledHistory(t *testing.T) {
	a, b := sampledRun(1, "/"), sampledRun(2, "/")
	a.ConfigJSON = `{"seed_url":"https://www.site.test/"}`
	b.ConfigJSON = `{"seed_url":"https://www.site.test/","original_seed_url":"http://site.test/","revalidate_run_id":1}`
	if d := Compare(a, b); d.IncompatibleReason != "" || d.OverallScoreDelta == nil {
		t.Error(d.IncompatibleReason)
	}
}

func TestMixedCrawlerAccess(t *testing.T) {
	r := sampledRun(1, "/")
	r.SiteAIReadiness = &seo.SiteAIReadiness{BaseURL: "https://site.test", Crawlers: []seo.AICrawlerPolicy{{UserAgent: "bot", Role: seo.CrawlerRoleWeb, Pages: 3, BlockedPages: 2, UnknownPages: 1}}}
	d := Build(r, BuildOptions{})
	tech, err := RenderTechnicalHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	stake, err := RenderStakeholderHTML(d)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"Markdown": RenderMarkdown(d), "technical": tech, "stakeholder": stake} {
		if !strings.Contains(body, "blocked on 2 of 3 pages (1 unknown)") {
			t.Error(name, "hid confirmed blocks")
		}
	}
	issues := extract.NewIssueRuleEngine().EvaluateSiteAIReadiness(1, *r.SiteAIReadiness)
	if len(issues) != 1 || issues[0].Details != "bot blocked on 2 of 3 pages (1 unknown)" {
		t.Error(issues)
	}
}

func TestSearchFixUsesObservedPages(t *testing.T) {
	p := seo.AICrawlerPolicy{Role: seo.CrawlerRoleWeb, UserAgent: "bot", Unknown: true, Pages: 2}
	sc := &seo.SiteAIReadiness{BaseURL: "https://site.test", Crawlers: []seo.AICrawlerPolicy{p}}
	e := evidence{run: RunSnapshot{SiteAIReadiness: sc}}
	k := FindingChange{Scope: "site", Code: "search_crawler_blocked", URL: sc.BaseURL, Target: "bot "}
	if got := e.missingFinding(k, false); got != "fixed" {
		t.Error(got)
	}
	sc.Crawlers[0].UnknownPages = 1
	if got := e.missingFinding(k, false); got != "unobserved" {
		t.Error(got)
	}
}

// Addresses dropped at a request limit leave a site without a full score.
// The reason must be the most exact one.
func TestReasonForMissingScore(t *testing.T) {
	for reason, want := range map[string]string{
		"budget":         "Crawl ended with untested URLs",
		"request_limit":  "Crawl ended with untested URLs",
		"sign_in":        "",
		"calendar_limit": "Crawl sampled a limited URL family",
	} {
		r := sampledRun(1, "/")
		r.Dispositions = map[string]string{"https://site.test/a": reason}
		if got := indexRun(r).unavailableReason(); got != want {
			t.Errorf("%s: %q", reason, got)
		}
	}
	r := sampledRun(1, "/")
	r.CompletionReason = "budget"
	r.Dispositions = map[string]string{"https://site.test/a": "calendar_limit"}
	if got := indexRun(r).unavailableReason(); got != "Crawl sampled a limited URL family" {
		t.Error(got)
	}
}
