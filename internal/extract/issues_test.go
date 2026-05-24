package extract

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIssueRuleDefinitionsExposeRemediationMetadata(t *testing.T) {
	definitions := IssueRuleDefinitions()
	if len(definitions) == 0 {
		t.Fatal("IssueRuleDefinitions returned no rules")
	}
	seenCodes := make(map[string]bool)
	for _, definition := range definitions {
		if seenCodes[definition.Code] {
			t.Fatalf("duplicate issue rule definition for code %q", definition.Code)
		}
		seenCodes[definition.Code] = true
		if definition.Code == "" || definition.Title == "" || definition.Summary == "" || definition.WhyItMatters == "" {
			t.Fatalf("definition has missing required metadata: %#v", definition)
		}
		if len(definition.HowToFix) == 0 {
			t.Fatalf("definition %q has no remediation steps", definition.Code)
		}
		if len(definition.EvidenceFields) == 0 {
			t.Fatalf("definition %q has no evidence fields", definition.Code)
		}
	}

	definition, ok := IssueRuleDefinition(IssueCodeMultipleH1)
	if !ok {
		t.Fatalf("IssueRuleDefinition(%q) not found", IssueCodeMultipleH1)
	}
	if definition.Title != "Multiple H1 headings" || len(definition.HowToFix) == 0 {
		t.Fatalf("multiple_h1 definition = %#v", definition)
	}
	definition.HowToFix[0] = "mutated by caller"
	definitionAgain, ok := IssueRuleDefinition(IssueCodeMultipleH1)
	if !ok {
		t.Fatalf("IssueRuleDefinition(%q) second lookup not found", IssueCodeMultipleH1)
	}
	if definitionAgain.HowToFix[0] == "mutated by caller" {
		t.Fatal("IssueRuleDefinition should return a defensive copy")
	}
}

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
		IssueCodeMissingTitle,
		IssueCodeMissingMetaDescription,
		IssueCodeMissingH1,
		IssueCodeNoindexRobotsMeta,
		IssueCodeCanonicalMissing,
		IssueCodeThinContent,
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

func TestIssueRuleEngine_DefaultsAndTrimsRuleVersion(t *testing.T) {
	page := IssuePage{
		RunID:           1,
		URL:             "https://example.com/page",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "",
		MetaDescription: "Long enough description",
		H1:              "Heading",
		CanonicalURL:    "https://example.com/page",
		WordCount:       500,
		TextHash:        "hash",
	}

	issues := IssueRuleEngine{RuleVersion: "   ", ThinContentWordThreshold: 10}.AnalyzePages([]IssuePage{page})
	if len(issues) == 0 || issues[0].RuleVersion != DefaultIssueRuleVersion {
		t.Fatalf("blank RuleVersion produced issues %#v, want default %q", issues, DefaultIssueRuleVersion)
	}

	issues = IssueRuleEngine{RuleVersion: " custom-rules ", ThinContentWordThreshold: 10}.AnalyzePages([]IssuePage{page})
	if len(issues) == 0 || issues[0].RuleVersion != "custom-rules" {
		t.Fatalf("custom RuleVersion produced issues %#v, want trimmed custom-rules", issues)
	}
}

func TestIssueRuleEngine_CanonicalInvalid(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{
		RunID:           1,
		URL:             "https://example.com/page",
		StatusCode:      200,
		ContentType:     "application/xhtml+xml",
		Title:           strings.Repeat("A", DefaultTitleTooShortMin),
		MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin),
		H1:              "Heading",
		CanonicalURL:    "javascript:alert(1)",
		WordCount:       500,
		TextHash:        "hash",
	}})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{IssueCodeCanonicalInvalid}) {
		t.Fatalf("issue codes = %#v, want canonical_invalid", got)
	}
}

func TestIssueRuleEngine_CanonicalPointsToDifferentURL(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{
		RunID:           1,
		URL:             "https://example.com/page",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           strings.Repeat("A", DefaultTitleTooShortMin),
		MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin),
		H1:              "Heading",
		CanonicalURL:    "https://example.com/other-page",
		WordCount:       500,
		TextHash:        "hash",
	}})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{IssueCodeCanonicalDiffers}) {
		t.Fatalf("issue codes = %#v, want canonical_points_to_different_url", got)
	}
	if issues[0].Severity != seo.IssueInfo {
		t.Fatalf("Severity = %q, want info", issues[0].Severity)
	}
}

func TestIssueRuleEngine_CanonicalHostDiffers(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{
		RunID:           1,
		URL:             "https://example.com/page",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           strings.Repeat("A", DefaultTitleTooShortMin),
		MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin),
		H1:              "Heading",
		CanonicalURL:    "https://docs.example.com/other-page",
		WordCount:       500,
		TextHash:        "hash",
	}})

	wantCodes := []string{IssueCodeCanonicalDiffers, IssueCodeCanonicalHostDiffers}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
	}
}

func TestIssueRuleEngine_CanonicalDifferenceNormalizationIgnoresEquivalentURLs(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{{
		RunID:           1,
		URL:             "https://example.com/page?a=1&b=2",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           strings.Repeat("A", DefaultTitleTooShortMin),
		MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin),
		H1:              "Heading",
		CanonicalURL:    "https://WWW.EXAMPLE.com/page?b=2&a=1#fragment",
		WordCount:       500,
		TextHash:        "hash",
	}})

	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none for normalized-equivalent canonical", issues)
	}
}

func TestIssueRuleEngine_MultipleH1(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/multiple-h1", "Multiple Heading Page", "Description for multiple heading page")
	page.H1Count = 2

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{IssueCodeMultipleH1}) {
		t.Fatalf("issue codes = %#v, want multiple_h1", got)
	}
	if !strings.Contains(issues[0].Details, "h1_count=2") {
		t.Fatalf("Details = %q, want h1_count", issues[0].Details)
	}
}

func TestIssueRuleEngine_MissingImageAlt(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/images", "Image Gallery Page", "Description for image gallery page")
	page.Images = []seo.ImageReference{
		{URL: "https://example.com/hero.jpg", HasAlt: boolPtr(true), Alt: "Hero banner"},
		{URL: "https://example.com/logo.jpg", HasAlt: boolPtr(false)},
		{URL: "https://example.com/chart.jpg", HasAlt: boolPtr(false)},
	}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{IssueCodeMissingImageAlt}) {
		t.Fatalf("issue codes = %#v, want missing_image_alt", got)
	}
	if !strings.Contains(issues[0].Details, "images_missing_alt_attribute=2") || !strings.Contains(issues[0].Details, "logo.jpg") || !strings.Contains(issues[0].Details, "chart.jpg") {
		t.Fatalf("Details = %q, want missing-alt count and examples", issues[0].Details)
	}
}

func TestIssueRuleEngine_MissingImageAltSkipsImagesWithAltAndLegacyUnknownState(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/images-ok", "Accessible Image Page", "Description for accessible image page")
	page.Images = []seo.ImageReference{
		{URL: "https://example.com/hero.jpg", HasAlt: boolPtr(true), Alt: "Hero banner"},
		{URL: "https://example.com/legacy.jpg"},
		{URL: "https://example.com/decorative.jpg", HasAlt: boolPtr(true), Alt: ""},
	}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none", issues)
	}
}

func TestIssueRuleEngine_MetadataLengthRules(t *testing.T) {
	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{
		{
			RunID:           1,
			URL:             "https://example.com/title-short",
			StatusCode:      200,
			ContentType:     "text/html",
			Title:           strings.Repeat("A", DefaultTitleTooShortMin-1),
			MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin) + " one",
			H1:              "Heading",
			CanonicalURL:    "https://example.com/title-short",
			WordCount:       500,
			TextHash:        "hash",
		},
		{
			RunID:           1,
			URL:             "https://example.com/title-long",
			StatusCode:      200,
			ContentType:     "text/html",
			Title:           strings.Repeat("B", DefaultTitleTooLongMax+1),
			MetaDescription: strings.Repeat("D", DefaultMetaDescriptionTooShortMin) + " two",
			H1:              "Heading",
			CanonicalURL:    "https://example.com/title-long",
			WordCount:       500,
			TextHash:        "hash",
		},
		{
			RunID:           1,
			URL:             "https://example.com/meta-short",
			StatusCode:      200,
			ContentType:     "text/html",
			Title:           strings.Repeat("C", DefaultTitleTooShortMin),
			MetaDescription: strings.Repeat("E", DefaultMetaDescriptionTooShortMin-1),
			H1:              "Heading",
			CanonicalURL:    "https://example.com/meta-short",
			WordCount:       500,
			TextHash:        "hash",
		},
		{
			RunID:           1,
			URL:             "https://example.com/meta-long",
			StatusCode:      200,
			ContentType:     "text/html",
			Title:           strings.Repeat("F", DefaultTitleTooShortMin),
			MetaDescription: strings.Repeat("G", DefaultMetaDescriptionTooLongMax+1),
			H1:              "Heading",
			CanonicalURL:    "https://example.com/meta-long",
			WordCount:       500,
			TextHash:        "hash",
		},
	})

	wantCodes := []string{
		IssueCodeTitleTooShort,
		IssueCodeTitleTooLong,
		IssueCodeMetaDescriptionTooShort,
		IssueCodeMetaDescriptionTooLong,
	}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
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
			Title:           "Long enough page title",
			MetaDescription: "Long enough description",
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
			name:  fixtureMissingTitle,
			url:   "https://example.com/missing-title",
			codes: []string{IssueCodeMissingTitle},
		},
		{
			name:  fixtureNoindex,
			url:   "https://example.com/noindex",
			codes: []string{IssueCodeNoindexRobotsMeta},
		},
		{
			// The extractor intentionally refuses to persist unsafe canonical URLs.
			// Issue rules therefore see this fixture as a missing canonical fact,
			// not as a stored invalid canonical URL.
			name: fixtureCanonicalInvalid, url: "https://example.com/canonical-invalid",
			codes: []string{IssueCodeCanonicalMissing},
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
		completeIssuePage(1, "https://example.com/a", " Shared Title ", "Shared description long enough"),
		completeIssuePage(2, "https://example.com/b", "shared   title", " shared description long enough "),
		completeIssuePage(3, "https://example.com/c", "Unique Title", "Unique description long enough"),
		completeIssuePage(4, "https://example.com/d", "", "Shared description long enough"),
	})

	wantCodes := []string{
		IssueCodeDuplicateTitle,
		IssueCodeDuplicateMetaDescription,
		IssueCodeDuplicateTitle,
		IssueCodeDuplicateMetaDescription,
		IssueCodeMissingTitle,
		IssueCodeDuplicateMetaDescription,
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

func TestIssueRuleEngine_DuplicateNormalizedContent(t *testing.T) {
	sharedHash := strings.Repeat("a", contentSignalHashHexLength)
	engine := IssueRuleEngine{
		RuleVersion:                  "test-rules",
		ThinContentWordThreshold:     10,
		DuplicateContentMinWordCount: 100,
	}
	issues := engine.AnalyzePages([]IssuePage{
		contentSignalIssuePage(1, "https://example.com/unique", "Unique Page Title", "Unique page meta description", strings.Repeat("b", contentSignalHashHexLength), 250, "exact-unique"),
		contentSignalIssuePage(2, "https://example.com/b", "Shared Content B", "Description for shared content page B", " "+strings.ToUpper(sharedHash)+" ", 250, "exact-b"),
		contentSignalIssuePage(3, "https://example.com/other", "Other Page Title", "Other page meta description", strings.Repeat("c", contentSignalHashHexLength), 250, "exact-other"),
		contentSignalIssuePage(4, "https://example.com/a", "Shared Content A", "Description for shared content page A", sharedHash, 250, "exact-a"),
	})

	wantCodes := []string{IssueCodeDuplicateContentNormalized, IssueCodeDuplicateContentNormalized}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
	}
	if issues[0].URL != "https://example.com/b" || issues[1].URL != "https://example.com/a" {
		t.Fatalf("duplicate normalized content issues should follow page order: %#v", issues)
	}
	for _, issue := range issues {
		if !strings.Contains(issue.Details, "normalized_token_hash="+sharedHash) {
			t.Errorf("Details = %q, want normalized hash", issue.Details)
		}
	}
}

func TestIssueRuleEngine_DuplicateNormalizedContentRequiresTextSignalAndMinimumWords(t *testing.T) {
	engine := IssueRuleEngine{
		RuleVersion:                  "test-rules",
		ThinContentWordThreshold:     10,
		DuplicateContentMinWordCount: DefaultDuplicateContentMinWordCount,
	}
	issues := engine.AnalyzePages([]IssuePage{
		contentSignalIssuePage(1, "https://example.com/empty-a", "Empty Content Page A", "Description for empty content page A", strings.Repeat("a", contentSignalHashHexLength), 0, ""),
		contentSignalIssuePage(2, "https://example.com/empty-b", "Empty Content Page B", "Description for empty content page B", strings.Repeat("a", contentSignalHashHexLength), 0, ""),
		contentSignalIssuePage(3, "https://example.com/tiny-a", "Tiny Content Page A", "Description for tiny content page A", strings.Repeat("b", contentSignalHashHexLength), DefaultDuplicateContentMinWordCount-1, "tiny-a"),
		contentSignalIssuePage(4, "https://example.com/tiny-b", "Tiny Content Page B", "Description for tiny content page B", strings.Repeat("b", contentSignalHashHexLength), DefaultDuplicateContentMinWordCount-1, "tiny-b"),
		contentSignalIssuePage(5, "https://example.com/bad-hash-a", "Bad Hash Content Page A", "Description for invalid hash content page A", "not-a-sha256-hex-hash", 250, "bad-a"),
		contentSignalIssuePage(6, "https://example.com/bad-hash-b", "Bad Hash Content Page B", "Description for invalid hash content page B", "not-a-sha256-hex-hash", 250, "bad-b"),
	})

	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none", issues)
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
		H1Count:         extraction.H1Count,
		CanonicalURL:    extraction.CanonicalURL,
		RobotsMeta:      extraction.RobotsMeta,
		WordCount:       extraction.WordCount,
		TextHash:        extraction.TextHash,
		ContentSignals:  extraction.ContentSignals,
		Images:          extraction.Images,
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
		H1Count:         1,
		CanonicalURL:    pageURL,
		WordCount:       500,
		TextHash:        "hash",
	}
}

func contentSignalIssuePage(id int64, pageURL, title, description, normalizedTokenHash string, wordCount int, textHash string) IssuePage {
	page := completeIssuePage(id, pageURL, title, description)
	page.WordCount = wordCount
	page.TextHash = textHash
	page.ContentSignals = seo.ContentSignals{NormalizedTokenHash: normalizedTokenHash}
	return page
}

func issueCodes(issues []seo.DetectedIssue) []string {
	codes := make([]string, 0, len(issues))
	for _, issue := range issues {
		codes = append(codes, issue.Code)
	}
	return codes
}
