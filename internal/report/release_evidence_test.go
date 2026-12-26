package report

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	releaseEvidenceOrigin = "https://example.org"
	releaseEvidenceURL    = releaseEvidenceOrigin + "/guide/"
)

func releaseEvidenceRun(t *testing.T, id int64) RunSnapshot {
	t.Helper()
	cfg, err := json.Marshal(seo.RuntimeConfig{
		SeedURL: releaseEvidenceURL, MaxURLs: 2, MaxDepth: 1, RespectRobots: true,
		FollowRedirects: true, UserAgent: "SiteLens/1.0 (Site Lens)", AcceptLanguage: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := seo.IndexingDecision{URL: releaseEvidenceURL, Crawl: "fetched", Index: "unrestricted", Preview: "unrestricted", AsOf: "2026-12-11T12:00:00Z",
		Canonicals: []seo.CanonicalDeclaration{{Source: "html", Raw: "/guide/", URL: releaseEvidenceURL}},
		Products: []seo.ProductDecision{
			{Product: "googlebot", Index: "unrestricted", Preview: "unrestricted"},
			{Product: "bingbot", Index: "unrestricted", Preview: "unrestricted"},
		},
	}
	return RunSnapshot{
		RunID: id, SiteID: 1, BaseURL: releaseEvidenceURL, BaseDomain: "example.org",
		CreatedAt: "2026-12-11 12:00:00", State: string(seo.RunCompleted), ConfigJSON: string(cfg),
		NormalizationVersion: normalize.Version, RuleVersion: extract.DefaultIssueRuleVersion,
		Attempted: 1, Scheduled: 1, Discovered: 1, SavedPagesCount: 1, CompletionReason: "exhausted",
		Dispositions: map[string]string{releaseEvidenceURL: "evaluated"},
		Indexing:     []seo.IndexingDecision{decision},
		Attempts:     []AttemptFact{{URL: releaseEvidenceURL, FinalURL: releaseEvidenceURL, StatusCode: new(200), ContentType: "text/html", DirectivesObserved: true}},
		Pages:        []PageFact{{ID: id, URL: releaseEvidenceURL, StatusCode: 200, ContentType: "text/html", Title: "Example guide", DirectivesObserved: true, CanonicalCount: 1, CanonicalURL: releaseEvidenceURL}},
	}
}

func checkEvidenceVerdict(t *testing.T, before, after RunSnapshot, want string) ReleaseDecision {
	t.Helper()
	contract := config.ReleaseContract{
		Version: 1, BaseOrigin: releaseEvidenceOrigin, TargetOrigin: releaseEvidenceOrigin,
		Environment: "production", MinimumCoverage: 100,
		Routes: []config.ReleaseRoute{{Path: "/guide/", Visibility: "public", Family: "article", Owner: "editorial"}},
	}
	result, err := CheckRelease(before, after, contract, time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	if err != nil || result.Verdict != want || len(result.Routes) != 1 || result.Routes[0].Verdict != want {
		t.Fatalf("want release and route verdict %q, got %+v (%v)", want, result, err)
	}
	if want == ReleaseIncomplete && (result.UnknownCritical != 1 || result.Observed != 0 || len(result.Routes[0].Unknown) == 0) {
		t.Fatalf("critical evidence gap was not reported: %+v", result)
	}
	return result.Routes[0]
}

func TestReleaseEvidenceSnippetRestrictions(t *testing.T) {
	for _, scope := range []string{"limited", "partial", "googlebot", "bingbot"} {
		t.Run(scope, func(t *testing.T) {
			base, target := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
			checkEvidenceVerdict(t, base, target, ReleasePass)
			b, a := &base.Indexing[0], &target.Indexing[0]
			switch scope {
			case "limited", "partial":
				b.Preview = scope
				if scope == "limited" {
					b.MaxSnippet = new(80)
				} else {
					b.Exclusions = []seo.PassageExclusion{{Element: "span", Ordinal: 1, Start: 0, End: 10}}
				}
				a.Preview = "restricted"
				a.MaxSnippet = new(0)
				target.Pages[0].NoSnippet = true
				for i := range a.Products {
					b.Products[i].Preview = scope
					a.Products[i].Preview = "restricted"
				}
			default:
				for i := range a.Products {
					if a.Products[i].Product == scope {
						a.Products[i].Preview = "restricted"
						a.Products[i].MaxSnippet = new(0)
					}
				}
			}
			route := checkEvidenceVerdict(t, base, target, ReleaseRegression)
			if len(route.Findings) != 1 || route.Findings[0].Code != "snippet_restricted" {
				t.Fatalf("expected one snippet regression, got %+v", route.Findings)
			}
		})
	}
}

func TestReleaseEvidenceMissingProviderIntent(t *testing.T) {
	base, target := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
	intent := seo.ProviderDecision{URL: releaseEvidenceURL, Product: "chatgpt", Purpose: "search", Token: "OAI-SearchBot", Intent: "wanted", State: "allowed", Verdict: "matches"}
	base.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{intent}}
	target.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{intent}}
	checkEvidenceVerdict(t, base, target, ReleasePass)
	target.ProviderPolicy = nil
	checkEvidenceVerdict(t, base, target, ReleaseIncomplete)
	target.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{{URL: releaseEvidenceURL, Product: "chatgpt", Purpose: "search", Token: "OAI-SearchBot", Intent: "unspecified", State: "allowed", Verdict: "review"}}}
	checkEvidenceVerdict(t, base, target, ReleaseIncomplete)
}

func TestReleaseEvidencePreviouslyBrokenLinkRequiresRetest(t *testing.T) {
	base, target := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
	const old = releaseEvidenceOrigin + "/old/"
	link := LinkFact{SourceURL: releaseEvidenceURL, TargetURL: old, IsInternal: true, Placement: "body", AnchorText: "Earlier guide"}
	base.Links = []LinkFact{link}
	target.Links = []LinkFact{link}
	base.Attempts = append(base.Attempts, AttemptFact{URL: old, FinalURL: old, StatusCode: new(404), ErrorType: string(seo.AttemptClientError)})
	base.Attempted, base.Scheduled, base.Discovered, base.FailedAttempts = 2, 2, 2, 1
	base.Dispositions[old] = "failed"
	base.Issues = []seo.DetectedIssue{{RunID: 1, PageID: new(int64(1)), URL: releaseEvidenceURL, Code: extract.IssueCodeBrokenInternalLink, RuleVersion: extract.DefaultIssueRuleVersion}}
	target.Scheduled, target.Discovered = 2, 2
	target.CompletionReason = "budget"
	target.Dispositions[old] = "budget"
	checkEvidenceVerdict(t, base, target, ReleaseIncomplete)
	target.Attempted = 2
	target.Attempts = append(target.Attempts, AttemptFact{URL: old, FinalURL: old, StatusCode: new(200), ContentType: "application/pdf", DirectivesObserved: true})
	target.CompletionReason = "exhausted"
	target.Dispositions[old] = "fetched"
	checkEvidenceVerdict(t, base, target, ReleasePass)
	a := &target.Attempts[1]
	a.URL = releaseEvidenceOrigin + "/alias"
	a.Redirected = true
	a.Hops = []seo.ResponseHop{{RequestURL: a.URL, StatusCode: 301}, {RequestURL: old, StatusCode: 200}}
	checkEvidenceVerdict(t, base, target, ReleasePass)
	if diff := Compare(base, target); diff.FindingCounts["fixed"] != 1 {
		t.Fatal(diff.FindingChanges)
	}
}

// Saved page, attempt and indexing records share the crawler's comparison key.
func releasePathRun(t *testing.T, id int64, path string) RunSnapshot {
	t.Helper()
	run := releaseEvidenceRun(t, id)
	key := releaseEvidenceOrigin + path
	run.Pages[0].URL, run.Pages[0].CanonicalURL = key, key
	run.Attempts[0].URL, run.Attempts[0].FinalURL = key, key
	run.Indexing[0].URL = key
	run.Indexing[0].Canonicals[0] = seo.CanonicalDeclaration{Source: "html", Raw: path, URL: key}
	run.Dispositions = map[string]string{key: "evaluated"}
	return run
}

func TestReleaseEscapedPathEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, path, saved, want string
	}{
		{"equivalent", "/docs/a%2fb", "/docs/a%2Fb", ReleasePass},
		{"new self-canonical", "/docs/a%2fb", "/docs/a%2Fb", ReleasePass},
		{"distinct separator", "/docs/a%2fb", "/docs/a/b", ReleaseIncomplete},
		{"distinct case", "/docs/a%2fb", "/docs/A%2Fb", ReleaseIncomplete},
		{"distinct query order", "/docs/a%2fb?q=x&q=y", "/docs/a%2Fb?q=y&q=x", ReleaseIncomplete},
		{"equivalent query escapes", "/docs/a%2fb?q=%2f", "/docs/a%2Fb?q=%2F", ReleasePass},
		{"missing attempt", "/docs/a%2fb", "/docs/a%2Fb", ReleaseIncomplete},
		{"new finding", "/docs/a%2fb", "/docs/a%2Fb", ReleaseRegression},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := singleContract()
			c.Routes[0].Path = tc.path
			base := releasePathRun(t, 1, normalize.MustNormalize(tc.path))
			target := releasePathRun(t, 2, tc.saved)
			switch tc.name {
			case "new self-canonical":
				base.Pages[0].CanonicalURL = ""
				base.Pages[0].CanonicalCount = 0
				base.Indexing[0].Canonicals = nil
			case "missing attempt":
				target.Attempts = nil
			case "new finding":
				target.Issues = []seo.DetectedIssue{{RunID: 2, URL: target.Pages[0].URL, Code: extract.IssueCodeMissingTitle}}
			}
			got, err := CheckRelease(base, target, c, time.Time{})
			if err != nil || got.Verdict != tc.want || len(got.Routes) != 1 {
				t.Fatalf("want %s, got %+v (%v)", tc.want, got, err)
			}
			d := got.Routes[0]
			raw := releaseEvidenceOrigin + tc.path
			if d.Path != tc.path || d.Base.URL != raw || d.Target.URL != raw || d.Base.Disposition != "evaluated" {
				t.Fatalf("wrong route identity or base evidence: %+v", d)
			}
			if tc.want == ReleaseIncomplete && (got.Observed != 0 || len(d.Unknown) != 1 || d.Unknown[0] != "target_unobserved") {
				t.Fatalf("unrelated or missing evidence: %+v", d)
			}
			if tc.want == ReleasePass && (got.Observed != 1 || d.Target.Status != 200 || d.Target.Disposition != "evaluated") {
				t.Fatalf("missing matching target: %+v", d)
			}
			if tc.want == ReleaseRegression && (len(d.Findings) != 1 || d.Findings[0].Code != extract.IssueCodeMissingTitle) {
				t.Fatalf("new page finding missed: %+v", d)
			}
			if tc.want != ReleasePass && (len(d.Retest) < 4 || d.Retest[3] != raw) {
				t.Fatalf("retest changed the request: %q", d.Retest)
			}
		})
	}
}

func TestReleaseEscapedPathMigration(t *testing.T) {
	c := singleContract()
	c.Routes[0].Visibility = "redirect"
	c.Routes[0].MigrationTarget = "/docs/a%2fb"
	before, after := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
	a := &after.Attempts[0]
	a.Redirected = true
	a.Hops = []seo.ResponseHop{{Try: 1, StatusCode: 301}, {Try: 1, StatusCode: 200}}
	for _, tc := range []struct{ destination, want string }{
		{"/docs/a%2Fb", ReleasePass}, {"/docs/a/b", ReleaseRegression},
	} {
		a.FinalURL = releaseEvidenceOrigin + tc.destination
		got, err := CheckRelease(before, after, c, time.Time{})
		if err != nil || got.Verdict != tc.want || got.Routes[0].MigrationTarget != "/docs/a%2fb" {
			t.Fatalf("destination %s: %+v (%v)", tc.destination, got, err)
		}
	}
}

func TestReleaseEscapedPathProviderRetest(t *testing.T) {
	if policyKey(releaseEvidenceURL+"?") == policyKey(releaseEvidenceURL) {
		t.Fatal("empty query must retain its provider digest")
	}
	c := singleContract()
	c.Routes[0].Path = "/docs/a%2fb?q=x&q=y"
	const saved = "/docs/a%2Fb?q=x&q=y"
	before, after := releasePathRun(t, 1, saved), releasePathRun(t, 2, saved)
	p := seo.ProviderDecision{URL: policyKey(releaseEvidenceOrigin + saved), Product: "chatgpt", Purpose: "search", Intent: "wanted", Verdict: "unexpected_block", State: "restricted"}
	after.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{p}}
	prior, err := CheckRelease(before, after, c, time.Time{})
	if err != nil || prior.Verdict != ReleaseRegression || len(prior.Routes[0].Findings) != 1 {
		t.Fatalf("missing provider regression: %+v (%v)", prior, err)
	}
	p.State, p.Verdict = "allowed", "matches"
	retest := releasePathRun(t, 3, saved)
	// The provider snapshot can retain the original request path spelling.
	p.URL = policyKey(releaseEvidenceOrigin + c.Routes[0].Path)
	retest.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{p}}
	current, err := CheckRelease(after, retest, c, time.Time{})
	if err != nil || current.Verdict != ReleasePass {
		t.Fatalf("expected a verified provider retest: %+v (%v)", current, err)
	}
	VerifyRetestSubjects(&current, retest, []ReleaseResult{prior})
	resolved := current.Routes[0].ResolvedSubjects["provider_policy_mismatch"]
	if len(resolved) != 1 || resolved[0] != "chatgpt/search/wanted" {
		t.Fatalf("provider resolution for escaped URL: %q", resolved)
	}
}

func TestReleaseUnobservedBaselineSkipsDifferentialControls(t *testing.T) {
	for _, scenario := range []string{"missing", "incomplete body", "redirect"} {
		t.Run(scenario, func(t *testing.T) {
			base, target := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
			target.Pages[0].Title = ""
			target.Pages[0].CanonicalURL = releaseEvidenceOrigin + "/other/"
			target.Indexing[0].Preview = "restricted"
			const broken = releaseEvidenceOrigin + "/missing/"
			target.Links = []LinkFact{{SourceURL: releaseEvidenceURL, TargetURL: broken, IsInternal: true}}
			target.Attempts = append(target.Attempts, AttemptFact{URL: broken, StatusCode: new(404)})
			for _, code := range []string{extract.IssueCodeMissingTitle, extract.IssueCodeTemplateVariableLeak, extract.IssueCodeCanonicalInvalid, extract.IssueCodeCanonicalConflict, extract.IssueCodeBrokenInternalLink} {
				target.Issues = append(target.Issues, seo.DetectedIssue{RunID: 2, URL: releaseEvidenceURL, Code: code})
			}
			wantEligible := []string{"http_failure", "public_noindex"}
			if scenario == "redirect" {
				target.Attempts[0].Redirected = true
				target.Attempts[0].FinalURL = releaseEvidenceOrigin + "/new/"
				wantEligible = []string{"http_failure"}
			}
			// First prove that the same target is a regression with a known baseline.
			checkEvidenceVerdict(t, base, target, ReleaseRegression)
			if scenario == "incomplete body" {
				// Stale indexing fields alone cannot establish prior snippet policy.
				base.Dispositions[releaseEvidenceURL] = "incomplete_body"
			} else {
				base = releasePathRun(t, 1, "/unrelated/")
			}
			d := checkEvidenceVerdict(t, base, target, ReleaseIncomplete)
			if len(d.Findings) != 0 || !slices.Equal(d.Unknown, []string{"base_unobserved"}) || !slices.Equal(d.Eligible, wantEligible) {
				t.Fatalf("differential checks require baseline evidence: %+v", d)
			}
		})
	}
}

func TestReleaseUnobservedBaselinePreservesTargetControls(t *testing.T) {
	for _, code := range []string{"http_failure", "public_noindex", "missing_exclusion", "migration_redirect", "provider_policy_mismatch"} {
		t.Run(code, func(t *testing.T) {
			c := singleContract()
			base, target := releasePathRun(t, 1, "/unrelated/"), releaseEvidenceRun(t, 2)
			wantEligible := []string{"http_failure"}
			switch code {
			case "http_failure":
				target.Attempts[0].StatusCode = new(503)
			case "public_noindex":
				target.Indexing[0].Index = "restricted"
			case "missing_exclusion":
				c.Routes[0].Visibility = "excluded"
			case "migration_redirect":
				c.Routes[0].Visibility, c.Routes[0].MigrationTarget = "redirect", "/new/"
				target.Attempts[0].Hops = []seo.ResponseHop{{Try: 1, StatusCode: 200}}
			case "provider_policy_mismatch":
				target.ProviderPolicy = &seo.ProviderPolicySnapshot{Decisions: []seo.ProviderDecision{{
					URL: releaseEvidenceURL, Product: "chatgpt", Purpose: "search", Intent: "wanted", State: "restricted", Verdict: "unexpected_block",
				}}}
				wantEligible = append(wantEligible, "public_noindex")
			}
			if code != "http_failure" {
				wantEligible = append(wantEligible, code)
			}
			got, err := CheckRelease(base, target, c, time.Time{})
			if err != nil || got.Verdict != ReleaseRegression || got.Failing != 1 || got.Observed != 0 || got.UnknownCritical != 1 {
				t.Fatalf("confirmed violation must take precedence over missing coverage: %+v (%v)", got, err)
			}
			d := got.Routes[0]
			if d.Verdict != ReleaseRegression || len(d.Findings) != 1 || d.Findings[0].Code != code ||
				!slices.Equal(d.Unknown, []string{"base_unobserved"}) || !slices.Equal(d.Eligible, wantEligible) {
				t.Fatalf("incorrect target control: %+v", d)
			}
			c.Waivers = []config.ReleaseWaiver{{Path: d.Path, Code: code, Owner: "web", Reason: "pending repair", Expires: "2027-01-01"}}
			waived, err := CheckRelease(base, target, c, time.Time{})
			if err != nil || waived.Verdict != ReleaseIncomplete || waived.Waived != 1 || waived.Failing != 0 || waived.UnknownCritical != 1 {
				t.Fatalf("a waiver must not grant missing coverage: %+v (%v)", waived, err)
			}
		})
	}
}

// One placeholder that was there before must not cover a new one elsewhere.
func TestReleaseSeesATemplateMove(t *testing.T) {
	leak := func(fields string) []seo.DetectedIssue {
		i := finding(releaseEvidenceURL, extract.IssueCodeTemplateVariableLeak)
		i.Details = "fields=" + fields + " tokens={{ page.title }}"
		return []seo.DetectedIssue{i}
	}
	for _, tc := range []struct{ before, after, want string }{{"h1", "h1", ReleasePass}, {"h1", "h1,heading", ReleaseRegression}, {"heading", "h1", ReleaseRegression}, {"h1,heading", "h1", ReleasePass}} {
		before, after := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
		before.Issues, after.Issues = leak(tc.before), leak(tc.after)
		checkEvidenceVerdict(t, before, after, tc.want)
	}
}
