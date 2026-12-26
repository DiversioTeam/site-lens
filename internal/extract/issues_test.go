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
		IssueCodeHTMLLangMissing,
		IssueCodeViewportMissing,
		IssueCodeCharsetMissing,
		IssueCodeOGTitleMissing,
		IssueCodeOGDescriptionMissing,
		IssueCodeOGImageMissing,
		IssueCodeTwitterCardMissing,
		IssueCodeNoindexRobotsMeta,
		IssueCodeCanonicalMissing,
		IssueCodeThinContent,
		IssueCodeStructuredDataMissing,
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
		definition, ok := IssueRuleDefinition(issue.Code)
		if !ok {
			t.Fatalf("IssueRuleDefinition(%q) not found", issue.Code)
		}
		if issue.Severity != definition.Severity {
			t.Errorf("Severity for %q = %q, want %q", issue.Code, issue.Severity, definition.Severity)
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
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTags:          defaultTestOGTags(),
		TwitterTags:     defaultTestTwitterTags(),
		JSONLD:          defaultTestJSONLD(),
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
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTags:          defaultTestOGTags(),
		TwitterTags:     defaultTestTwitterTags(),
		JSONLD:          defaultTestJSONLD(),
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
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTags:          defaultTestOGTags(),
		TwitterTags:     defaultTestTwitterTags(),
		JSONLD:          defaultTestJSONLD(),
		WordCount:       500,
		TextHash:        "hash",
	}})

	if got := issueCodes(issues); !reflect.DeepEqual(got, []string{IssueCodeCanonicalHostDiffers}) {
		t.Fatalf("issue codes = %#v, want canonical_host_differs only", got)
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
		CanonicalURL:    "https://EXAMPLE.com:443/page?a=1&b=2#fragment",
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTags:          defaultTestOGTags(),
		TwitterTags:     defaultTestTwitterTags(),
		JSONLD:          defaultTestJSONLD(),
		WordCount:       500,
		TextHash:        "hash",
	}})

	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none for normalized-equivalent canonical", issues)
	}
}

// TestIssueRuleEngine_MetadataAndSocialPresenceRules covers the clean happy
// path for the new Wave-1 page-local controls.
//
// The page fixture includes all scalar metadata facts plus one meaningful value
// for each social key. The rule engine should therefore emit nothing.
func TestIssueRuleEngine_MetadataAndSocialPresenceRules(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/meta", "Metadata Ready Page", "Description for metadata ready page")
	page.Lang = "en"
	page.Charset = "utf-8"
	page.Viewport = "width=device-width, initial-scale=1"
	page.OGTags = map[string][]string{
		"og:title":       {"Open Graph Title"},
		"og:description": {"Open Graph Description"},
		"og:image":       {"https://example.com/hero.jpg"},
	}
	page.TwitterTags = map[string][]string{"twitter:card": {"summary"}}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none when metadata/social facts are present", issues)
	}
}

// TestIssueRuleEngine_MetadataAndSocialPresenceRulesIgnoreKeyCase protects the
// typed-social-payload read path from case-only drift.
//
// First principle: if the stored fact is semantically present, a deterministic
// presence rule should not fail just because one payload producer wrote
// `OG:TITLE` and another wrote `og:title`.
func TestIssueRuleEngine_MetadataAndSocialPresenceRulesIgnoreKeyCase(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/meta-case", "Metadata Ready Page", "Description for metadata ready page")
	page.OGTags = map[string][]string{
		"OG:TITLE":       {"Open Graph Title"},
		"OG:DESCRIPTION": {"Open Graph Description"},
		"OG:IMAGE":       {"https://example.com/hero.jpg"},
	}
	page.TwitterTags = map[string][]string{"TWITTER:CARD": {"summary"}}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none when metadata/social keys differ only by case", issues)
	}
}

func TestIssueRuleEngine_Wave2ALinkHealthRules(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/links", "Link Health Page", "Description for link health page")
	status301 := 301
	status404 := 404
	page.OutboundLinks = []IssueLink{
		{TargetURL: "https://example.com/redirect", AnchorText: "Redirect target", Placement: "body", IsInternal: true, TargetStatusCode: &status301},
		{TargetURL: "https://example.com/missing", AnchorText: "Broken target", Placement: "body", IsInternal: true, TargetStatusCode: &status404},
		{TargetURL: "https://example.com/empty-anchor", AnchorText: "   ", Placement: "navigation", IsInternal: true},
		{TargetURL: "https://example.com/noncanonical", AnchorText: "Variant page", Placement: "body", IsInternal: true, TargetCanonicalURL: "https://example.com/preferred"},
		{TargetURL: "https://example.com/image-link", AnchorText: "", Placement: "image", IsInternal: true},
		{TargetURL: "https://external.example/", AnchorText: "", Placement: "body", IsInternal: false, TargetStatusCode: &status404},
	}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	wantCodes := []string{
		IssueCodeBrokenInternalLink,
		IssueCodeInternalLinkToRedirect,
		IssueCodeEmptyAnchorText,
		IssueCodeInternalLinkToNoncanonical,
	}
	if got := issueCodes(issues); !reflect.DeepEqual(got, wantCodes) {
		t.Fatalf("issue codes = %#v, want %#v", got, wantCodes)
	}
	if !strings.Contains(issues[0].Details, "missing") || !strings.Contains(issues[0].Details, "404") {
		t.Fatalf("broken link details = %q, want target url and status", issues[0].Details)
	}
	if !strings.Contains(issues[1].Details, "redirect") || !strings.Contains(issues[1].Details, "301") {
		t.Fatalf("redirect link details = %q, want target url and status", issues[1].Details)
	}
	if !strings.Contains(issues[2].Details, "empty-anchor") || !strings.Contains(issues[2].Details, "navigation") {
		t.Fatalf("empty anchor details = %q, want target url and placement", issues[2].Details)
	}
	if !strings.Contains(issues[3].Details, "noncanonical") || !strings.Contains(issues[3].Details, "preferred") {
		t.Fatalf("noncanonical link details = %q, want target and canonical urls", issues[3].Details)
	}
}

func TestIssueRuleEngine_Wave2ALinkHealthRulesSkipUnknownAndEquivalentTargets(t *testing.T) {
	page := completeIssuePage(1, "https://example.com/links-safe", "Link Safe Page", "Description for link safe page")
	status200 := 200
	page.OutboundLinks = []IssueLink{
		{TargetURL: "https://example.com/unknown", AnchorText: "Unknown target", Placement: "body", IsInternal: true},
		{TargetURL: "https://example.com/canonical-ok?a=1&b=2", AnchorText: "Canonicalized", Placement: "body", IsInternal: true, TargetCanonicalURL: "https://EXAMPLE.com/canonical-ok?a=1&b=2#fragment"},
		{TargetURL: "https://example.com/image-link", AnchorText: "", Placement: "image", IsInternal: true, TargetStatusCode: &status200},
	}

	issues := NewIssueRuleEngine().AnalyzePages([]IssuePage{page})
	if len(issues) != 0 {
		t.Fatalf("issues = %#v, want none for unknown, normalized-equivalent, and image-placement links", issues)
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
		completeMetadataReadyPage("https://example.com/title-short", strings.Repeat("A", DefaultTitleTooShortMin-1), strings.Repeat("D", DefaultMetaDescriptionTooShortMin)+" one"),
		completeMetadataReadyPage("https://example.com/title-long", strings.Repeat("B", DefaultTitleTooLongMax+1), strings.Repeat("D", DefaultMetaDescriptionTooShortMin)+" two"),
		completeMetadataReadyPage("https://example.com/meta-short", strings.Repeat("C", DefaultTitleTooShortMin), strings.Repeat("E", DefaultMetaDescriptionTooShortMin-1)),
		completeMetadataReadyPage("https://example.com/meta-long", strings.Repeat("F", DefaultTitleTooShortMin), strings.Repeat("G", DefaultMetaDescriptionTooLongMax+1)),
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
	pages := []IssuePage{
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
		completeMetadataReadyPage("https://example.com/empty-text", "Long enough page title", "Long enough description"),
	}
	pages[2].WordCount = 0
	pages[2].TextHash = ""

	issues := NewIssueRuleEngine().AnalyzePages(pages)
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
			name: fixtureMissingTitle,
			url:  "https://example.com/missing-title",
			codes: []string{
				IssueCodeMissingTitle,
				IssueCodeViewportMissing,
				IssueCodeOGTitleMissing,
				IssueCodeOGDescriptionMissing,
				IssueCodeOGImageMissing,
				IssueCodeTwitterCardMissing,
				IssueCodeStructuredDataMissing,
				IssueCodeAnswerReadinessWeak,
				IssueCodeMainLandmarkMissing,
			},
		},
		{
			name: fixtureNoindex,
			url:  "https://example.com/noindex",
			codes: []string{
				IssueCodeViewportMissing,
				IssueCodeOGTitleMissing,
				IssueCodeOGDescriptionMissing,
				IssueCodeOGImageMissing,
				IssueCodeTwitterCardMissing,
				IssueCodeNoindexRobotsMeta,
				IssueCodeStructuredDataMissing,
				IssueCodeMainLandmarkMissing,
			},
		},
		{
			// The raw declaration remains reviewable without becoming a destination.
			name: fixtureCanonicalInvalid, url: "https://example.com/canonical-invalid",
			codes: []string{
				IssueCodeViewportMissing,
				IssueCodeOGTitleMissing,
				IssueCodeOGDescriptionMissing,
				IssueCodeOGImageMissing,
				IssueCodeTwitterCardMissing,
				IssueCodeCanonicalInvalid,
				IssueCodeStructuredDataMissing,
				IssueCodeAnswerReadinessWeak,
				IssueCodeMainLandmarkMissing,
			},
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
		H2:              extraction.H2,
		H3:              extraction.H3,
		CanonicalURL:    extraction.CanonicalURL,
		Canonicals:      extraction.Indexing.Canonicals,
		RobotsMeta:      extraction.RobotsMeta,
		WordCount:       extraction.WordCount,
		TextHash:        extraction.TextHash,
		MainText:        extraction.MainText,
		Lang:            extraction.Lang,
		Charset:         extraction.Charset,
		Viewport:        extraction.Viewport,
		OGTags:          extraction.OGTags,
		TwitterTags:     extraction.TwitterTags,
		JSONLD:          extraction.JSONLD,
		ContentSignals:  extraction.ContentSignals,
		Accessibility:   extraction.Accessibility,
		Images:          extraction.Images,
	}
}

func completeIssuePage(id int64, pageURL, title, description string) IssuePage {
	page := completeMetadataReadyPage(pageURL, title, description)
	page.ID = id
	return page
}

func completeMetadataReadyPage(pageURL, title, description string) IssuePage {
	return IssuePage{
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
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTags:          defaultTestOGTags(),
		TwitterTags:     defaultTestTwitterTags(),
		JSONLD:          defaultTestJSONLD(),
	}
}

func defaultTestJSONLD() []seo.JSONLDRecord {
	return []seo.JSONLDRecord{
		{Raw: `{"@context":"https://schema.org","@type":"WebPage","name":"Example"}`, Valid: true},
	}
}

func defaultTestOGTags() map[string][]string {
	return map[string][]string{
		"og:title":       {"Open Graph Title"},
		"og:description": {"Open Graph Description"},
		"og:image":       {"https://example.com/hero.jpg"},
	}
}

func defaultTestTwitterTags() map[string][]string {
	return map[string][]string{"twitter:card": {"summary"}}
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

func TestRedirectFailuresAreBrokenEvenWithHTTPStatus(t *testing.T) {
	status := 302
	for _, kind := range []seo.AttemptStatus{seo.AttemptRedirectLoop, seo.AttemptRedirectLimit, seo.AttemptInvalidRedirect, seo.AttemptRedirect} {
		links := []IssueLink{{TargetURL: "https://example.org/old", TargetStatusCode: &status, TargetErrorType: string(kind), IsInternal: true}}
		got := brokenInternalLinks(links)
		if len(got) > 0 && !strings.Contains(brokenInternalLinkDetails(got), string(kind)) {
			t.Fatal("missing terminal reason")
		}
		if (len(got) > 0) != (kind != seo.AttemptRedirect) {
			t.Fatalf("classification %s: %+v", kind, got)
		}
	}
}

func TestRateLimitDeferred(t *testing.T) {
	code := 429
	// A link can also forward to a host that was put aside. Then there is no code.
	if len(brokenInternalLinks([]IssueLink{{IsInternal: true, TargetErrorType: "rate_limited"}})) > 0 {
		t.Error("a deferred redirect is no broken link")
	}
	if len(brokenInternalLinks([]IssueLink{{IsInternal: true, TargetStatusCode: &code}})) > 0 {
		t.Fatal("rate limit marked broken")
	}
}

func TestThinEmptySource(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"", true}, {"<div></div><script src='/app.js'></script>", true},
		{"<meta name='robots' content='noindex'>", false}, {strings.Repeat("word ", 350), false},
	} {
		p := completeIssuePage(1, "https://example.test/", "Empty source review", "Example page description for a test.")
		x, err := NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		p.TextHash, p.WordCount, p.ContentSignals, p.Locale, p.RobotsMeta = x.TextHash, x.WordCount, x.ContentSignals, x.Indexing.Locale, x.RobotsMeta
		found := false
		for _, i := range NewIssueRuleEngine().AnalyzePages([]IssuePage{p}) {
			if i.Code == IssueCodeThinContent {
				found = true
			}
		}
		if found != tc.want {
			t.Errorf("length %d: thin=%v", len(tc.body), found)
		}
	}
}
