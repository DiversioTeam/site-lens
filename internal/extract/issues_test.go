package extract

import (
	"context"
	"reflect"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIssueRuleEngine_PageLocalRules(t *testing.T) {
	engine := NewIssueRuleEngine()
	issues := engine.AnalyzePages([]IssuePage{{
		ID:           10,
		RunID:        1,
		URL:          "https://example.com/thin",
		StatusCode:   200,
		ContentType:  "text/html; charset=utf-8",
		RobotsMeta:   "noindex,nofollow",
		WordCount:    42,
		TextHash:     "hash",
		CanonicalURL: "",
	}})

	wantCodes := []string{
		"missing_title",
		"missing_meta_description",
		"missing_h1",
		"noindex_robots_meta",
		"canonical_missing",
		"thin_content",
	}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
	}
	for _, issue := range issues {
		if issue.RunID != 1 || issue.URL != "https://example.com/thin" {
			t.Errorf("issue has wrong page identity: %+v", issue)
		}
		if issue.PageID == nil || *issue.PageID != 10 {
			t.Errorf("PageID = %#v, want 10", issue.PageID)
		}
		if issue.RuleVersion != DefaultIssueRuleVersion {
			t.Errorf("RuleVersion = %q", issue.RuleVersion)
		}
		if issue.Severity != seo.IssueWarning {
			t.Errorf("Severity = %q, want warning", issue.Severity)
		}
	}
}

func TestIssueRuleEngine_CanonicalInvalid(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{
		RunID:           1,
		URL:             "https://example.com/page",
		StatusCode:      200,
		ContentType:     "application/xhtml+xml",
		Title:           "Page",
		MetaDescription: "Description",
		H1:              "Heading",
		CanonicalURL:    "javascript:alert(1)",
		WordCount:       500,
		TextHash:        "hash",
	}})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{"canonical_invalid"}) {
		t.Fatalf("issue codes = %#v, want canonical_invalid", got)
	}
}

func TestIssueRuleEngine_EligibilitySkipsFailedAndNonHTMLPages(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{
		{
			RunID:       1,
			URL:         "https://example.com/missing",
			StatusCode:  404,
			ContentType: "text/html",
		},
		{
			RunID:       1,
			URL:         "https://example.com/file.pdf",
			StatusCode:  200,
			ContentType: "application/pdf",
		},
		{
			RunID:           1,
			URL:             "https://example.com/empty-text",
			StatusCode:      200,
			ContentType:     "text/html",
			Title:           "Page",
			MetaDescription: "Description",
			H1:              "Heading",
			CanonicalURL:    "https://example.com/empty-text",
			WordCount:       0,
			TextHash:        "",
		},
	})

	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none", issues)
	}
}

func TestIssueRuleEngine_HTMLFixtures(t *testing.T) {
	engine := IssueRuleEngine{RuleVersion: "fixture-rules", ThinContentWordThreshold: 10}
	tests := []struct {
		name  string
		url   string
		codes []string
	}{
		{
			name:  "missing-title.html",
			url:   "https://example.com/missing-title",
			codes: []string{"missing_title"},
		},
		{
			name:  "noindex.html",
			url:   "https://example.com/noindex",
			codes: []string{"noindex_robots_meta"},
		},
		{
			// The extractor intentionally refuses to persist unsafe canonical URLs.
			// Issue rules therefore see this fixture as a missing canonical fact,
			// not as a stored invalid canonical URL.
			name:  "canonical-invalid.html",
			url:   "https://example.com/canonical-invalid",
			codes: []string{"canonical_missing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page := issuePageFromHTMLFixture(t, tt.name, tt.url)
			issues := engine.AnalyzePages([]IssuePage{page})
			if got := issueCodes(issues); !reflect.DeepEqual(got, tt.codes) {
				t.Fatalf("issue codes = %#v, want %#v", got, tt.codes)
			}
		})
	}
}

func TestIssueRuleEngine_DuplicateTitleAndMetaDescription(t *testing.T) {
	engine := IssueRuleEngine{RuleVersion: "test-rules", ThinContentWordThreshold: 10}
	issues := engine.AnalyzePages([]IssuePage{
		completeIssuePage(1, "https://example.com/a", " Shared Title ", "Shared description"),
		completeIssuePage(2, "https://example.com/b", "shared   title", " shared description "),
		completeIssuePage(3, "https://example.com/c", "Unique Title", "Unique description"),
		completeIssuePage(4, "https://example.com/d", "", "Shared description"),
	})

	wantCodes := []string{
		"duplicate_title",
		"duplicate_meta_description",
		"duplicate_title",
		"duplicate_meta_description",
		"missing_title",
		"duplicate_meta_description",
	}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
	}

	if issues[0].URL != "https://example.com/a" || issues[2].URL != "https://example.com/b" {
		t.Fatalf("duplicate issues should follow page order: %#v", issues)
	}
	for _, issue := range issues {
		if issue.RuleVersion != "test-rules" {
			t.Errorf("RuleVersion = %q, want test-rules", issue.RuleVersion)
		}
	}
}

func issuePageFromHTMLFixture(t *testing.T, fixtureName, pageURL string) IssuePage {
	t.Helper()
	ext := NewHTMLExtractor()
	extraction, err := ext.Extract(context.Background(), pageURL, readHTMLFixture(t, fixtureName))
	if err != nil {
		t.Fatalf("Extract fixture %s: %v", fixtureName, err)
	}
	return IssuePage{
		ID:              1,
		RunID:           1,
		URL:             pageURL,
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           extraction.Title,
		MetaDescription: extraction.MetaDescription,
		H1:              extraction.H1,
		CanonicalURL:    extraction.CanonicalURL,
		RobotsMeta:      extraction.RobotsMeta,
		WordCount:       extraction.WordCount,
		TextHash:        extraction.TextHash,
	}
}

func completeIssuePage(id int64, pageURL, title, description string) IssuePage {
	return IssuePage{
		ID:              id,
		RunID:           1,
		URL:             pageURL,
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           title,
		MetaDescription: description,
		H1:              "Heading",
		CanonicalURL:    pageURL,
		WordCount:       500,
		TextHash:        "hash",
	}
}

func issueCodes(issues []seo.DetectedIssue) []string {
	codes := make([]string, 0, len(issues))
	for _, issue := range issues {
		codes = append(codes, issue.Code)
	}
	return codes
}
