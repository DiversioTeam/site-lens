package report

import (
	"encoding/json"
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
}
