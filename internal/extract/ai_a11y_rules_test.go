package extract

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIssueRuleEngine_AIGEODeterministicRules(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*IssuePage)
		wantCodes []string
		wantSub   string
	}{
		{
			name: "missing structured data",
			mutate: func(p *IssuePage) {
				p.JSONLD = nil
				p.H2 = []string{"Section Overview"}
			},
			wantCodes: []string{IssueCodeStructuredDataMissing},
			wantSub:   "json_ld=0",
		},
		{
			name: "invalid json-ld block",
			mutate: func(p *IssuePage) {
				p.JSONLD = []seo.JSONLDRecord{{Raw: `{"@type": broken}`, Valid: false}}
				p.H2 = []string{"Overview"}
			},
			wantCodes: []string{IssueCodeJSONLDInvalid},
			wantSub:   "invalid_jsonld_blocks=1",
		},
		{
			name: "raw cms shortcode pollution in main text",
			mutate: func(p *IssuePage) {
				p.MainText = "Welcome to our platform [vc_row][vc_column][vc_raw_html]JTNDZGl2IGNsYXNzPSJwb3B1cCIlM0U=[/vc_raw_html][/vc_column][/vc_row]"
			},
			wantCodes: []string{IssueCodeRawMarkupPollution},
			wantSub:   "[vc_row",
		},
		{
			name: "base64 encoded html leakage in visible text",
			mutate: func(p *IssuePage) {
				p.MainText = "Pricing details PGRpdiBjbGFzcz0iaGVybyI+SGVsbG88L2Rpdj4= available now"
			},
			wantCodes: []string{IssueCodeRawMarkupPollution},
			wantSub:   "PGRpdi",
		},
		{
			name: "weak answer readiness on long unstructured page",
			mutate: func(p *IssuePage) {
				p.JSONLD = nil
				p.H2 = nil
				p.H3 = nil
				p.WordCount = 650
			},
			wantCodes: []string{IssueCodeStructuredDataMissing, IssueCodeAnswerReadinessWeak},
			wantSub:   "valid_structured_data=false",
		},
		{
			name: "noindex page skips weak answer readiness",
			mutate: func(p *IssuePage) {
				p.JSONLD = nil
				p.H2 = nil
				p.H3 = nil
				p.WordCount = 650
				p.RobotsMeta = "noindex"
			},
			wantCodes: []string{IssueCodeNoindexRobotsMeta},
		},
	}

	engine := NewIssueRuleEngine()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := completeIssuePage(1, "https://example.com/page", "Example Product Overview", "Detailed product description for testing AI readiness controls.")
			tt.mutate(&page)
			issues := engine.AnalyzePages([]IssuePage{page})
			if got := issueCodes(issues); !reflect.DeepEqual(got, tt.wantCodes) {
				t.Fatalf("issue codes = %#v, want %#v", got, tt.wantCodes)
			}
			if tt.wantSub != "" {
				found := false
				for _, iss := range issues {
					if strings.Contains(iss.Details, tt.wantSub) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected details containing %q in %+v", tt.wantSub, issues)
				}
			}
		})
	}
}

func TestHTMLExtractorAndIssues_AccessibilityRules(t *testing.T) {
	tests := []struct {
		name      string
		html      string
		wantCodes []string
	}{
		{
			name: "accessible clean document produces zero a11y issues",
			html: `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Clean Accessible Example Page</title>
  <meta name="description" content="A complete and accessible example page with structured markup.">
  <meta property="og:title" content="Clean Accessible Page">
  <meta property="og:description" content="Accessible page preview.">
  <meta property="og:image" content="https://example.com/og.png">
  <meta name="twitter:card" content="summary_large_image">
  <link rel="canonical" href="https://example.com/clean">
  <script type="application/ld+json">{"@context":"https://schema.org","@type":"WebPage","name":"Clean"}</script>
</head>
<body>
  <header><nav><a href="/home" aria-label="Home"><svg><title>Home icon</title></svg></a></nav></header>
  <main>
    <h1>Primary Heading</h1>
    <h2>Section One</h2>
    <h3>Subsection One</h3>
    <p>` + strings.Repeat("clear informative body text ", 90) + `</p>
    <img src="https://example.com/hero.png" alt="Product screenshot">
  </main>
</body>
</html>`,
			wantCodes: []string{},
		},
		{
			name: "missing main landmark, heading level skip, and unlabelled link",
			html: `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Accessibility Defects Example Page</title>
  <meta name="description" content="A page exhibiting deterministic accessibility structure issues.">
  <meta property="og:title" content="Accessibility Defects">
  <meta property="og:description" content="Defects summary.">
  <meta property="og:image" content="https://example.com/og.png">
  <meta name="twitter:card" content="summary">
  <link rel="canonical" href="https://example.com/a11y-bad">
  <script type="application/ld+json">{"@context":"https://schema.org","@type":"WebPage"}</script>
</head>
<body>
  <h1>Main Heading</h1>
  <h3>Skipped H2 Heading</h3>
  <a href="/social-profile"><span class="icon"></span></a>
  <p>` + strings.Repeat("clear informative body text ", 90) + `</p>
</body>
</html>`,
			wantCodes: []string{
				IssueCodeMainLandmarkMissing,
				IssueCodeHeadingLevelSkip,
				IssueCodeUnlabelledLink,
			},
		},
		{
			name: "multiple main landmarks",
			html: `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Multiple Main Landmarks Page</title>
  <meta name="description" content="A page with duplicate main landmarks for testing.">
  <meta property="og:title" content="Multiple Main">
  <meta property="og:description" content="Multiple main summary.">
  <meta property="og:image" content="https://example.com/og.png">
  <meta name="twitter:card" content="summary">
  <link rel="canonical" href="https://example.com/multi-main">
  <script type="application/ld+json">{"@context":"https://schema.org","@type":"WebPage"}</script>
</head>
<body>
  <main><h1>Primary</h1><p>` + strings.Repeat("body content words ", 110) + `</p></main>
  <div role="main"><p>Duplicate landmark</p></div>
</body>
</html>`,
			wantCodes: []string{IssueCodeMultipleMainLandmarks},
		},
	}

	ext := NewHTMLExtractor()
	engine := NewIssueRuleEngine()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pageURL := "https://example.com/clean"
			if strings.Contains(tt.html, "/a11y-bad") {
				pageURL = "https://example.com/a11y-bad"
			} else if strings.Contains(tt.html, "/multi-main") {
				pageURL = "https://example.com/multi-main"
			}
			extracted, err := ext.Extract(context.Background(), pageURL, []byte(tt.html))
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			page := IssuePage{
				ID:              1,
				RunID:           1,
				URL:             pageURL,
				StatusCode:      200,
				ContentType:     "text/html",
				Title:           extracted.Title,
				MetaDescription: extracted.MetaDescription,
				H1:              extracted.H1,
				H1Count:         extracted.H1Count,
				H2:              extracted.H2,
				H3:              extracted.H3,
				CanonicalURL:    extracted.CanonicalURL,
				RobotsMeta:      extracted.RobotsMeta,
				WordCount:       extracted.WordCount,
				TextHash:        extracted.TextHash,
				MainText:        extracted.MainText,
				Lang:            extracted.Lang,
				Charset:         extracted.Charset,
				Viewport:        extracted.Viewport,
				OGTags:          extracted.OGTags,
				TwitterTags:     extracted.TwitterTags,
				JSONLD:          extracted.JSONLD,
				ContentSignals:  extracted.ContentSignals,
				Accessibility:   extracted.Accessibility,
				Images:          extracted.Images,
			}
			issues := engine.AnalyzePages([]IssuePage{page})
			if got := issueCodes(issues); !reflect.DeepEqual(got, tt.wantCodes) {
				t.Fatalf("issue codes = %#v, want %#v", got, tt.wantCodes)
			}
		})
	}
}

func TestEvaluateSiteAIReadiness(t *testing.T) {
	engine := NewIssueRuleEngine()
	issues := engine.EvaluateSiteAIReadiness(5, seo.SiteAIReadiness{
		BaseURL:       "https://example.com",
		RobotsURL:     "https://example.com/robots.txt",
		RobotsStatus:  200,
		LLMSTxtURL:    "https://example.com/llms.txt",
		LLMSTxtStatus: 404,
		LLMSTxtBytes:  0,
		Crawlers: []seo.AICrawlerPolicy{
			{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch, Allowed: false},
			{UserAgent: "PerplexityBot", Role: seo.AICrawlerRoleSearch, Allowed: true},
			{UserAgent: "GPTBot", Role: seo.AICrawlerRoleTraining, Allowed: false},
		},
	})
	want := []string{
		IssueCodeAISearchCrawlerBlocked,
		IssueCodeAITrainingCrawlerBlocked,
		IssueCodeLLMSTxtMissing,
	}
	if got := issueCodes(issues); !reflect.DeepEqual(got, want) {
		t.Fatalf("issue codes = %#v, want %#v", got, want)
	}
	if !strings.Contains(issues[0].Details, "OAI-SearchBot") {
		t.Fatalf("search crawler details = %q, want OAI-SearchBot", issues[0].Details)
	}
}

func TestAnalyzeRunRequiresRunBoundEvidence(t *testing.T) {
	engine := NewIssueRuleEngine()
	otherID := int64(2)
	if _, err := engine.AnalyzeRun(1, []IssuePage{{RunID: otherID}}, nil, IssueAnalysisOptions{}); err == nil {
		t.Fatal("accepted a page from another run")
	}
	for _, id := range []*int64{nil, &otherID} {
		check := &seo.SiteAIReadiness{RunID: id, BaseURL: "https://example.com"}
		if _, err := engine.AnalyzeRun(1, nil, check, IssueAnalysisOptions{}); err == nil {
			t.Fatal("accepted site evidence without a matching run")
		}
	}
}

func TestEvaluateSiteAIReadinessSkipsUnavailableEvidence(t *testing.T) {
	engine := NewIssueRuleEngine()
	for _, status := range []int{0, 301, 403, 429, 503} {
		got := engine.EvaluateSiteAIReadiness(1, seo.SiteAIReadiness{
			BaseURL: "https://example.com", LLMSTxtStatus: status,
			Crawlers: []seo.AICrawlerPolicy{
				{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch, Unknown: true},
				{UserAgent: "GPTBot", Role: seo.AICrawlerRoleTraining, Unknown: true},
			},
		})
		if len(got) != 0 {
			t.Errorf("status %d: unknown policy or file availability produced findings: %+v", status, got)
		}
	}
}
func TestWebSearchSeverity(t *testing.T) {
	for _, tc := range []struct {
		blocked int
		start   bool
		want    seo.IssueSeverity
	}{{0, false, ""}, {1, false, seo.IssueWarning}, {1, true, seo.IssueError}, {2, false, seo.IssueError}} {
		check := seo.SiteAIReadiness{BaseURL: "https://site.test", Crawlers: []seo.AICrawlerPolicy{{Role: seo.CrawlerRoleWeb, UserAgent: "bot", Pages: 3, BlockedPages: tc.blocked, StartBlocked: tc.start}}}
		got := NewIssueRuleEngine().EvaluateSiteAIReadiness(1, check)
		if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0].Severity != tc.want) {
			t.Error(tc, got)
		}
	}
}
