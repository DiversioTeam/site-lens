package report

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func sampledRun(id int64, urls ...string) RunSnapshot {
	run := RunSnapshot{SiteID: 1, RunID: id, State: "completed", RuleVersion: extract.DefaultIssueRuleVersion, NormalizationVersion: "url-v2", CompletionReason: "exhausted"}
	for i, url := range urls {
		run.Pages = append(run.Pages, PageFact{ID: id*100 + int64(i), URL: url, ContentType: "text/html", StatusCode: 200})
		run.Attempts = append(run.Attempts, AttemptFact{URL: url, StatusCode: new(200)})
	}
	return run
}

func finding(url, code string) seo.DetectedIssue {
	def, _ := extract.IssueRuleDefinition(code)
	return seo.DetectedIssue{URL: url, Code: code, Title: def.Title, Category: def.Category, Severity: def.Severity, RuleVersion: extract.DefaultIssueRuleVersion}
}

func TestCompareRequiresRetestForFix(t *testing.T) {
	base := sampledRun(1, "/guide", "/new")
	base.ConfigJSON = `{"max_urls":3,"accept_language":"en"}`
	base.Attempts = append(base.Attempts, AttemptFact{URL: "/bad", StatusCode: new(404)})
	base.Links = []LinkFact{{SourceURL: "/guide", TargetURL: "/bad", IsInternal: true}}
	base.Issues = []seo.DetectedIssue{finding("/guide", extract.IssueCodeBrokenInternalLink)}
	target := sampledRun(2, "/guide")
	target.ConfigJSON = `{"accept_language":"en","max_urls":1}`
	target.Links = base.Links
	target.CompletionReason = "budget"
	target.Dispositions = map[string]string{"/bad": "budget", "/new": "budget", "/guide": "evaluated"}
	report := Build(target, BuildOptions{BaselineRun: &base})
	diff := report.Diff
	if diff.OverallScoreDelta != nil || diff.ScoreUnavailableReason == "" || report.Health.Overall != nil || report.Coverage.DispositionCounts["budget"] != 2 {
		t.Fatalf("budget must suppress scores %+v, %+v", report.Health, diff)
	}
	if len(diff.FixedBrokenURLs) != 0 || len(diff.RemovedURLs) != 0 || !reflect.DeepEqual(diff.UnobservedBrokenURLs, []string{"/bad"}) || diff.FindingCounts["unobserved"] != 1 {
		t.Fatalf("budget hid evidence, got %+v", diff)
	}
	for _, test := range []struct {
		name, disposition, change string
		outcome                   AttemptFact
		want                      URLChangeCounts
	}{
		{"fixed", "evaluated", "fixed", AttemptFact{URL: "/bad", StatusCode: new(200)}, URLChangeCounts{FixedBroken: 1}},
		{"blocked", "blocked", "unobserved", AttemptFact{URL: "/bad", ErrorType: "robots_denied"}, URLChangeCounts{Unobserved: 1, UnobservedBroken: 1}},
		{"moved", "moved", "moved", AttemptFact{URL: "/bad", StatusCode: new(200), Redirected: true, FinalURL: "/new"}, URLChangeCounts{Moved: 1}},
		{"failed", "failed", "still_failing", AttemptFact{URL: "/bad", StatusCode: new(503)}, URLChangeCounts{StillBroken: 1}},
		{"withdrawn", "withdrawn", "unobserved", AttemptFact{URL: "/bad"}, URLChangeCounts{Withdrawn: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			retest := sampledRun(3, "/guide", "/new")
			retest.ConfigJSON = base.ConfigJSON
			retest.Links = base.Links
			retest.Attempts = append(retest.Attempts, test.outcome)
			retest.Dispositions = map[string]string{"/bad": test.disposition}
			if test.name == "failed" {
				retest.Issues = base.Issues
			}
			d := Compare(base, retest)
			if d.URLCounts != test.want || d.FindingCounts[test.change] != 1 {
				t.Fatalf("got %+v want %+v and finding %s", d, test.want, test.change)
			}
			if test.name == "moved" {
				if !reflect.DeepEqual(d.MovedURLs, []URLMove{{From: "/bad", To: "/new"}}) || Build(retest, BuildOptions{}).Coverage.RedirectURLCount != 1 {
					t.Fatalf("redirect not preserved: %+v", d)
				}
			}
		})
	}
}

func TestCompareFindingIdentitiesAtEqualCounts(t *testing.T) {
	before, after := sampledRun(1, "/a", "/b"), sampledRun(2, "/a", "/b")
	before.Issues = []seo.DetectedIssue{finding("/a", extract.IssueCodeMissingH1), finding("/a", extract.IssueCodeBrokenInternalLink)}
	after.Issues = []seo.DetectedIssue{finding("/b", extract.IssueCodeMissingH1), finding("/a", extract.IssueCodeBrokenInternalLink)}
	before.Links = []LinkFact{{SourceURL: "/a", TargetURL: "/x", IsInternal: true}, {SourceURL: "/a", TargetURL: "/y", IsInternal: true}}
	after.Links = before.Links
	before.Attempts = append(before.Attempts, AttemptFact{URL: "/x", StatusCode: new(404)}, AttemptFact{URL: "/y", StatusCode: new(200)})
	after.Attempts = append(after.Attempts, AttemptFact{URL: "/x", StatusCode: new(200)}, AttemptFact{URL: "/y", StatusCode: new(404)})
	diff := Compare(before, after)
	if diff.TotalIssuesDelta != 0 || len(diff.IssueCodeDeltas) != 0 || diff.FindingCounts["introduced"] != 2 || diff.FindingCounts["fixed"] != 2 || len(diff.FindingChanges) != 4 {
		t.Fatalf("expected both changed page and changed target, got %+v", diff)
	}
	if diff.FindingChanges[0].Target != "/x" || diff.FindingChanges[2].Target != "/y" {
		t.Fatalf("source link targets lost: %+v", diff)
	}
	if !reflect.DeepEqual(diff, Compare(before, after)) {
		t.Fatal("diff order not deterministic")
	}
}

func TestNoCoverageRendersAsUnavailable(t *testing.T) {
	before, empty, after := sampledRun(1, "/a"), sampledRun(2), sampledRun(3, "/a")
	empty.Attempts = []AttemptFact{{URL: "/none", StatusCode: new(204)}}
	empty.SiteAIReadiness = &seo.SiteAIReadiness{Crawlers: []seo.AICrawlerPolicy{{UserAgent: "Example", Unknown: true, Target: "/none"}}}
	r := Build(empty, BuildOptions{BaselineRun: &before, HistoryRuns: []RunSnapshot{before, empty, after}})
	if r.Health.UnavailableReason == "" || r.Health.Overall != nil || r.Diff.OverallScoreDelta != nil || r.Trend[1].Health.AIGEO != nil {
		t.Fatalf("missing coverage: %+v", r)
	}
	out, err := RenderJSON(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"overall": null`, `"seo": null`, `"technical": null`, `"ai_geo": null`, `"overall_score_delta": null`, `"score_model": "deterministic-v3"`, `"unavailable_reason":`} {
		if !strings.Contains(string(out), s) {
			t.Errorf("JSON is missing %s", s)
		}
	}
	var decoded ReportData
	if err := json.Unmarshal(out, &decoded); err != nil || decoded.Health.SEO != nil {
		t.Fatalf("roundtrip failure %v %+v", err, decoded.Health)
	}
	exec, err := RenderStakeholderHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	tech, err := RenderTechnicalHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{exec, tech, RenderMarkdown(r)} {
		if !(strings.Contains(s, "No eligible HTML pages") || strings.Contains(s, "There were no pages to check")) || strings.Contains(s, "ZgotmplZ") || strings.Contains(s, "<nil>") || strings.Contains(s, "%!") {
			t.Errorf("unavailable rendering: %s", s)
		}
	}
	if !strings.Contains(exec, "white-space: nowrap;") || !strings.Contains(tech, "#issues-table th, #issues-table td:nth-child(1)") {
		t.Fatal("missing nowrap guards for report badges and compact table columns")
	}
	if strings.Contains(exec, "44.0,18.0 940.0,18.0") || strings.Contains(exec, "N/A") || !strings.Contains(exec, "unknown") ||
		!strings.Contains(RenderMarkdown(r), "unknown on `/none`") {
		t.Fatal("trend bridged a gap or unknown crawler misreported")
	}
}

func TestCompareIncompatibleEvidence(t *testing.T) {
	base := sampledRun(1, "/a")
	base.ConfigJSON = `{"accept_language":"en"}`
	for _, mutate := range []func(*RunSnapshot){
		func(s *RunSnapshot) { s.RuleVersion = "other" },
		func(s *RunSnapshot) { s.RuleVersion = "partial (rules)" },
		func(s *RunSnapshot) { s.SiteID++ },
		func(s *RunSnapshot) { s.NormalizationVersion = "url-v1" },
		func(s *RunSnapshot) { s.ConfigJSON = `{"accept_language":"de","api_key":"private-value"}` },
		func(s *RunSnapshot) { s.ConfigJSON = "invalid" },
	} {
		other := base
		mutate(&other)
		d := Compare(base, other)
		if d.IncompatibleReason == "" || d.OverallScoreDelta != nil || len(d.FindingChanges) > 0 {
			t.Errorf("incompatible snapshots silently compared: %+v", d)
		}
		out, _ := RenderJSON(Build(other, BuildOptions{BaselineRun: &base}))
		if strings.Contains(string(out), "private-value") {
			t.Fatal("configuration leaked into exported report")
		}
	}
}

func TestGuideFallbackIsNotAConfirmedRepair(t *testing.T) {
	s := sampledRun(7, "https://example.org/")
	check := &seo.SiteAIReadiness{BaseURL: "https://example.org", LLMSTxtStatus: 200, LLMSTxtBytes: 128, RobotsHasHTML: true}
	s.SiteAIReadiness = check
	k := FindingChange{Scope: "site", Code: extract.IssueCodeLLMSTxtMissing, URL: check.BaseURL}
	for _, kind := range []string{"", "html", "non_text", "partial", "empty", "text"} {
		check.LLMSTxtKind = kind
		if state := (evidence{run: s}).missingFinding(k, true); (state == "fixed") != (kind == "text") {
			t.Errorf("kind %q yielded %q", kind, state)
		}
	}
	check.LLMSTxtKind = "html"
	data := Build(s, BuildOptions{})
	html, err := RenderTechnicalHTML(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{html, RenderMarkdown(data)} {
		for _, note := range check.DocumentNotes() {
			if !strings.Contains(output, note) {
				t.Errorf("report missing %q", note)
			}
		}
	}
}

func TestSiteAndPageDenominators(t *testing.T) {
	one := sampledRun(1, "/one")
	many := sampledRun(2, "/one", "/two", "/three")
	one.Issues = []seo.DetectedIssue{finding("/", extract.IssueCodeLLMSTxtMissing), finding("/", extract.IssueCodeAITrainingCrawlerBlocked)}
	if score := Build(one, BuildOptions{}).Health.AIGEO; score == nil || *score != 100 {
		t.Fatalf("optional policy choices changed health %s", FormatScore(score))
	}
	one.Issues = append(one.Issues, finding("/", extract.IssueCodeAISearchCrawlerBlocked))
	many.Issues = append(one.Issues, finding("/one", extract.IssueCodeMissingImageAlt))
	many.Pages[0].Images = []seo.ImageReference{{URL: "/hero.jpg", HasAlt: new(false)}}
	a, b := Build(one, BuildOptions{}), Build(many, BuildOptions{})
	if *a.Health.AIGEO != *b.Health.AIGEO || *b.Health.AIGEO >= 100 {
		t.Fatalf("site finding diluted: %+v %+v", a.Health, b.Health)
	}
	for _, g := range b.IssueGroups {
		if g.EligibleCount != 1 || g.AffectedPct != 100 {
			t.Errorf("wrong denominator %+v", g)
		}
	}
}

func TestDiffTotalsBeforeSamplingAndLegacyReader(t *testing.T) {
	before, after := sampledRun(1, "/home"), sampledRun(2, "/home")
	for n := 0; n < maxDiffURLExamples+9; n++ {
		after.Pages = append(after.Pages, PageFact{URL: fmt.Sprintf("/%03d", n), StatusCode: 200, ContentType: "text/html"})
	}
	d := Compare(before, after)
	if d.URLCounts.Added != maxDiffURLExamples+9 || len(d.AddedURLs) != maxDiffURLExamples || !strings.Contains(RenderDiffMarkdown(d), "59 added") {
		t.Fatalf("sample obscured totals %+v", d)
	}
	var legacy ReportData
	if err := json.Unmarshal([]byte(`{"provenance":{"generator_version":"site-lens-report-v1","score_model":"deterministic-v1"},"health":{"overall":0,"seo":42},"trend":[{"health":{"overall":25}}],"diff":{"overall_score_delta":-1,"added_urls":["/a"]}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if FormatScore(legacy.Health.Overall) != "0" || FormatScore(legacy.Trend[0].Health.Overall) != "25" || scoreDelta(legacy.Diff.OverallScoreDelta) != "-1" || legacy.Diff.URLCounts.Added != 1 {
		t.Fatalf("v1 reader failed %+v", legacy)
	}
}

func TestDirectiveCoverageAndChangeOfSource(t *testing.T) {
	before, after := sampledRun(1, "/guide", "/page"), sampledRun(2, "/guide", "/page")
	before.Pages[0].DirectivesObserved = true
	before.Pages[0].RobotsMeta = "none, max-snippet:0"
	before.Pages[1].RobotsMeta = "max-image-preview: none"
	before.Issues = []seo.DetectedIssue{finding("/guide", extract.IssueCodeNoindexRobotsMeta), finding("/guide", extract.IssueCodeNoSnippet)}
	after.Pages[0].DirectivesObserved = true
	after.Pages[0].NoIndex, after.Pages[0].NoSnippet = true, true
	after.Issues = []seo.DetectedIssue{finding("/guide", extract.IssueCodeXRobotsNoindex), finding("/guide", extract.IssueCodeNoSnippet)}
	for _, url := range []string{"/document.pdf", "/old.pdf"} {
		after.Attempts = append(after.Attempts, AttemptFact{URL: url, FinalURL: "/document.pdf", ContentType: "application/pdf", StatusCode: new(200), DirectivesObserved: true, NoIndex: true, NoSnippet: true})
	}
	beforeCov := Build(before, BuildOptions{}).Coverage
	if beforeCov.NoindexPages != 1 || beforeCov.NoSnippetPages != 1 {
		t.Fatalf("misparsed legacy robots meta: %+v", beforeCov)
	}
	data := Build(after, BuildOptions{BaselineRun: &before})
	c := data.Coverage
	if c.SavedHTMLPages != 2 || c.NoindexPages != 1 || c.NoSnippetPages != 1 || c.NoindexNonHTML != 1 || c.NoSnippetNonHTML != 1 || c.HTMLWithHeaderEvidence != 1 || c.NonHTMLWithHeaderEvidence != 1 {
		t.Fatalf("wrong directive counts: %+v", c)
	}
	if data.Diff.FindingCounts["still_failing"] != 2 || data.Diff.FindingCounts["fixed"] != 0 {
		t.Fatalf("restriction changed source, got %+v", data.Diff)
	}
	if !strings.Contains(RenderMarkdown(data), "Non-HTML restrictions · 1 noindex, 1 nosnippet") {
		t.Fatal("non-HTML observations missing from markdown")
	}
	after.Pages[0].DirectivesObserved = false
	after.Pages[0].NoIndex = false
	after.Pages[0].NoSnippet = false
	after.Issues = nil
	if d := Compare(before, after); d.FindingCounts["unobserved"] != 2 {
		t.Fatalf("lost evidence marked as a fix, got %+v", d)
	}
}

func TestDeferredRequestsAreNotBrokenOrVerifiedFixes(t *testing.T) {
	before, after := sampledRun(1, "/home"), sampledRun(2, "/home")
	for _, reason := range []seo.AttemptStatus{seo.AttemptRobotsDenied, seo.AttemptRobotsUnavailable, seo.AttemptBudgetExceeded, seo.AttemptOutOfScope, seo.AttemptFilteredOut} {
		u := "/" + string(reason)
		before.Attempts = append(before.Attempts, AttemptFact{URL: u, StatusCode: new(404)})
		after.Attempts = append(after.Attempts, AttemptFact{URL: u, ErrorType: string(reason)})
	}
	r := Build(after, BuildOptions{BaselineRun: &before})
	if r.Coverage.ObservedURLs != 1 || r.Coverage.BrokenURLCount != 0 || r.Diff.URLCounts.UnobservedBroken != 5 || r.Diff.URLCounts.FixedBroken != 0 {
		t.Fatalf("deferred requests should remain unobserved %+v %+v", r.Coverage, r.Diff)
	}
	after.Dispositions = map[string]string{"/a": "robots_unavailable", "/b": "extraction_failed", "/c": "budget"}
	for range 20 {
		if reason := Build(after, BuildOptions{}).Health.UnavailableReason; reason != "Crawl ended with untested URLs" {
			t.Fatalf("unexpected reason %q", reason)
		}
	}
}

func TestSensitiveImageFindingAndTrendProfile(t *testing.T) {
	base, target := sampledRun(1, "/guide"), sampledRun(2, "/guide")
	base.Pages[0].Images = []seo.ImageReference{{URL: "/img?sig=never-print", HasAlt: new(false)}}
	target.Pages[0].Images = []seo.ImageReference{{URL: "/img?sig=never-print", HasAlt: new(true)}}
	base.Issues = []seo.DetectedIssue{finding("/guide", extract.IssueCodeMissingImageAlt)}
	diff := Compare(base, target)
	b, err := RenderDiffJSON(diff)
	if err != nil || strings.Contains(string(b), "never-print") || diff.FindingCounts["fixed"] != 1 {
		t.Fatalf("image finding should compare by redacted key: %s (%v)", b, err)
	}
	target.ConfigJSON = `{"accept_language":"ar"}`
	trend := BuildTrend([]RunSnapshot{base, target})
	if trend[1].BreakReason == "" {
		t.Fatal("trend must show changed profile")
	}
}

func TestRedirectFailureRetainsStatusAndBrokenTarget(t *testing.T) {
	for _, failure := range []seo.AttemptStatus{seo.AttemptRedirectLoop, seo.AttemptRedirectLimit, seo.AttemptInvalidRedirect} {
		t.Run(string(failure), func(t *testing.T) {
			base := sampledRun(1, "/source")
			base.Links = []LinkFact{
				{SourceURL: "/source", TargetURL: "/redirect", IsInternal: true},
				{SourceURL: "/source", TargetURL: "/unfollowed", IsInternal: true},
			}
			base.Attempts = append(base.Attempts,
				AttemptFact{URL: "/redirect", StatusCode: new(301), ErrorType: string(failure)},
				AttemptFact{URL: "/unfollowed", StatusCode: new(302), ErrorType: string(seo.AttemptRedirect)},
			)
			base.Issues = []seo.DetectedIssue{finding("/source", extract.IssueCodeBrokenInternalLink)}
			r := Build(base, BuildOptions{})
			if r.Coverage.StatusBuckets["3xx"] != 2 || r.Coverage.RedirectURLCount != 2 || len(r.BrokenURLs) != 1 ||
				r.BrokenURLs[0].URL != "/redirect" || r.BrokenURLs[0].ErrorType != string(failure) || r.BrokenURLs[0].ReferringCount != 1 {
				t.Fatalf("redirect outcomes: %+v %+v", r.Coverage, r.BrokenURLs)
			}
			fixed := sampledRun(2, "/source")
			fixed.Links = base.Links
			fixed.Attempts = append(fixed.Attempts, AttemptFact{URL: "/redirect", StatusCode: new(200)}, base.Attempts[2])
			d := Compare(base, fixed)
			if d.URLCounts.FixedBroken != 1 || len(d.FindingChanges) != 1 || d.FindingChanges[0].Target != "/redirect" || d.FindingChanges[0].Change != "fixed" {
				t.Fatalf("repaired redirect lost its link target: %+v", d)
			}
		})
	}
}

func TestIncompleteBodyWithholdsScoresAndCannotResolveFindings(t *testing.T) {
	for _, tc := range []struct{ name, disposition, errType string }{
		{"disposition", "incomplete_body", ""},
		{"legacy", "", "file_too_large"},
		{"oversize disposition", "file_too_large", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := sampledRun(1, "/home")
			before.Attempts = append(before.Attempts, AttemptFact{URL: "/large", StatusCode: new(404)})
			before.Links = []LinkFact{{SourceURL: "/home", TargetURL: "/large", IsInternal: true}}
			before.Issues = []seo.DetectedIssue{finding("/home", extract.IssueCodeBrokenInternalLink)}
			after := sampledRun(2, "/home", "/large")
			after.Links = before.Links
			after.Attempts[1].ErrorType = tc.errType
			if tc.disposition != "" {
				after.Dispositions = map[string]string{"/large": tc.disposition}
			}
			r := Build(after, BuildOptions{BaselineRun: &before})
			if r.Coverage.SavedHTMLPages != 1 || r.Coverage.StatusBuckets["2xx"] != 2 || r.Health.Overall != nil || r.Health.UnavailableReason != "Incomplete response body" ||
				r.Diff.OverallScoreDelta != nil || r.Diff.URLCounts.FixedBroken != 0 || r.Diff.URLCounts.UnobservedBroken != 1 || r.Diff.FindingCounts["unobserved"] != 1 {
				t.Fatalf("an incomplete page was treated as a successful retest: %+v %+v %+v", r.Coverage, r.Health, r.Diff)
			}
		})
	}
}

func TestComparisonOpening(t *testing.T) {
	before := sampledRun(1, "/a", "/b")
	before.Issues = []seo.DetectedIssue{finding("/a", extract.IssueCodeBrokenInternalLink), finding("/b", extract.IssueCodeMissingTitle)}
	for _, u := range []string{"/x", "/y"} {
		before.Links = append(before.Links, LinkFact{SourceURL: "/a", TargetURL: u, IsInternal: true})
		before.Attempts = append(before.Attempts, AttemptFact{URL: u, StatusCode: new(404)})
	}
	after := before
	after.RunID = 2
	after.Pages = after.Pages[:1]
	after.Issues = after.Issues[:1]
	out := RenderDiffMarkdown(Compare(before, after))
	t.Log(out)
	for _, want := range []string{"Pages 2 → 1", "Issues 2 → 1", "change -1", "New 0", "Fixed 0", "Still there 2", "Not looked at again 1", "individual links"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestPriorityMeansUrgency(t *testing.T) {
	run := sampledRun(1, "/home")
	run.Issues = []seo.DetectedIssue{finding("/home", extract.IssueCodeMissingH1), finding("/home", extract.IssueCodeTemplateVariableLeak), finding("/home", extract.IssueCodeStaleYearInTitle)}
	run.Attempts = append(run.Attempts, AttemptFact{URL: "/old", StatusCode: new(404)})
	r := Build(run, BuildOptions{})
	for _, f := range r.PriorityFixes {
		want := map[string]string{"broken_urls": "P1", "missing_h1": "P1", "template_variable_leak": "P0", "stale_year_in_title": "P2"}[f.Code]
		if f.Priority != want {
			t.Errorf("%s %s want %s", f.Code, f.Priority, want)
		}
	}
	html, err := RenderStakeholderHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	for code, label := range map[string]string{"P0": "Fix first", "P1": "Plan a fix", "P2": "Review"} {
		if !strings.Contains(html, ">"+label+"</span>") || strings.Contains(html, code) || !strings.Contains(RenderMarkdown(r), code+" · "+label) {
			t.Error(label)
		}
	}
	run.Discovery = &seo.Discovery{Inventory: []seo.RouteIntent{{URL: "/old", Priority: 1}}}
	if got := Build(run, BuildOptions{}).PriorityFixes[0]; got.Code != "broken_key_urls" || got.Priority != "P0" {
		t.Errorf("broken key page: %+v", got)
	}
}

func TestIncrementalTrend(t *testing.T) {
	runs := []RunSnapshot{{RunID: 1, RuleVersion: "a", ConfigJSON: "{}"}, {RunID: 2, RuleVersion: "b", ConfigJSON: "{}"}}
	var trend TrendBuilder
	for _, r := range runs {
		trend.Add(r)
	}
	if !reflect.DeepEqual(trend.Points, BuildTrend(runs)) || trend.Points[1].BreakReason == "" {
		t.Fatal(trend.Points)
	}
}

func TestStaticAccessibilityScope(t *testing.T) {
	r := sampledRun(1, "/form")
	r.Pages[0].Accessible.Controls = &seo.ControlNames{Buttons: 1, UnnamedButtons: 1, Fields: 1, UnlabelledFields: 1}
	r.Issues = []seo.DetectedIssue{finding("/form", extract.IssueCodeUnnamedButton), finding("/form", extract.IssueCodeUnlabelledFormField)}
	data := Build(r, BuildOptions{})
	if data.Health.Accessibility == nil || *data.Health.Accessibility >= 100 {
		t.Fatal(data.Health)
	}
	html, err := RenderTechnicalHTML(data)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(data)
	for _, out := range []string{RenderMarkdown(data), html, string(raw)} {
		for _, want := range []string{"static checks", "WCAG conformance", "button names", "field labels"} {
			if !strings.Contains(out, want) {
				t.Error("missing", want)
			}
		}
	}
	if strings.Contains(RenderMarkdown(Build(sampledRun(2, "/old"), BuildOptions{})), "button names") {
		t.Error("legacy page claims control evidence")
	}
}

func TestComparisonNamesTheSetting(t *testing.T) {
	base := sampledRun(1, "/a")
	target := sampledRun(2, "/a")
	for raw, want := range map[string]string{
		`{"seed_url":"https://example.test/private-value"}`: "starting address",
		`{"growth":{"max_query_variants":2}}`:               "max_query_variants",
		`{"user_agent":"private-value"}`:                    "user_agent",
		`{"follow_redirects":true}`:                         "follow_redirects",
	} {
		target.ConfigJSON = raw
		d := Compare(base, target)
		t.Log(d.IncompatibleReason)
		if !strings.Contains(d.IncompatibleReason, want) || strings.Contains(d.IncompatibleReason, "private-value") {
			t.Error(want)
		}
	}
}
