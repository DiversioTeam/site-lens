package adapter

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// testStaleExtractionIssueRuleVersion gives the runner test a readable old-rule
// identity without repeating the production family prefix string inline.
const testStaleExtractionIssueRuleVersion = extractionIssueRuleVersionPrefix + "3"

func TestIssueRunnerRunReplacesVersionedIssues(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	runner := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{
		RuleVersion:              "test-rules-v1",
		ThinContentWordThreshold: 100,
	})

	result, err := runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result.RuleVersion != "test-rules-v1" {
		t.Fatalf("RuleVersion = %q, want test-rules-v1", result.RuleVersion)
	}
	if result.SavedPagesScanned != 2 {
		t.Fatalf("SavedPagesScanned = %d, want 2", result.SavedPagesScanned)
	}
	if result.IssuesFound != 3 || result.IssuesInserted != 3 {
		t.Fatalf("issues found/inserted = %d/%d, want 3/3", result.IssuesFound, result.IssuesInserted)
	}
	if result.SeverityCounts[seo.IssueWarning] != 3 {
		t.Errorf("warning count = %d, want 3", result.SeverityCounts[seo.IssueWarning])
	}
	if result.CategoryCounts[seo.IssueCategorySEO] != 3 || result.CategoryCounts[seo.IssueCategoryContent] != 0 {
		t.Errorf("category counts = %#v, want SEO=3 Content=0", result.CategoryCounts)
	}
	if result.CodeCounts[extract.IssueCodeMissingTitle] != 1 || result.CodeCounts[extract.IssueCodeThinContent] != 0 {
		t.Errorf("code counts = %#v", result.CodeCounts)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 3 {
		t.Fatalf("stored issues = %d, want 3", len(storedIssues))
	}

	result, err = runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if result.IssuesInserted != 3 {
		t.Fatalf("second IssuesInserted = %d, want 3", result.IssuesInserted)
	}
	storedIssues, err = db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues after rerun: %v", err)
	}
	if len(storedIssues) != 3 {
		t.Fatalf("stored issues after rerun = %d, want 3 (replace, not append)", len(storedIssues))
	}
}

// TestIssueRunnerRemovesStaleExtractionIssueVersions proves the high-level
// operator-facing behavior:
//
//	older extraction issue family rows exist
//	current runner executes
//	=> one current extraction issue family remains for the run
//
// This is intentionally an adapter-level test because the behavior is not just
// storage or just rules; it is the boundary policy IssueRunner applies when it
// chooses family replace for extraction-issues-v*.
func TestIssueRunnerRemovesStaleExtractionIssueVersions(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	_, err := db.ReplaceIssuesForRunVersion(runID, testStaleExtractionIssueRuleVersion, []seo.DetectedIssue{{
		RunID:       runID,
		URL:         "https://example.com/stale",
		Severity:    seo.IssueWarning,
		Category:    seo.IssueCategorySEO,
		Code:        extract.IssueCodeMissingTitle,
		Title:       "Missing title tag",
		RuleVersion: testStaleExtractionIssueRuleVersion,
	}})
	if err != nil {
		t.Fatalf("seed stale issues: %v", err)
	}

	result, err := NewIssueRunner(db).Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.RuleVersion != extract.DefaultIssueRuleVersion {
		t.Fatalf("RuleVersion = %q, want %q", result.RuleVersion, extract.DefaultIssueRuleVersion)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	for _, issue := range storedIssues {
		if issue.RuleVersion == testStaleExtractionIssueRuleVersion {
			t.Fatalf("stale issue version should be removed: %#v", storedIssues)
		}
	}
}

func TestIssueRunnerMapsStoredContentSignalsForDuplicateContentRule(t *testing.T) {
	db, runID := setupContentSignalIssueRunnerDB(t)
	defer db.Close()

	runner := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{
		RuleVersion:                  "test-rules-v1",
		ThinContentWordThreshold:     10,
		DuplicateContentMinWordCount: 50,
	})
	result, err := runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.IssuesFound != 2 || result.IssuesInserted != 2 {
		t.Fatalf("issues found/inserted = %d/%d, want 2/2", result.IssuesFound, result.IssuesInserted)
	}
	if result.CodeCounts[extract.IssueCodeDuplicateContentNormalized] != 2 {
		t.Fatalf("code counts = %#v, want two duplicate_content_normalized", result.CodeCounts)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 2 {
		t.Fatalf("stored issues = %#v, want two", storedIssues)
	}
	if storedIssues[0].URL != "https://example.com/b" || storedIssues[1].URL != "https://example.com/a" {
		t.Fatalf("stored duplicate content issues should follow saved-page order: %#v", storedIssues)
	}
}

// TestIssueRunnerMapsStoredMetadataAndSocialFactsForIssueRules covers the new
// Wave-1 metadata/social mapping path:
//
//	saved_pages scalar facts + typed social payloads
//	        -> extract.IssuePage metadata/social facts
//	        -> html_lang_missing / charset_missing / viewport_missing / og_* / twitter_card_missing
//
// This test exists because the extractor/storage layers already had these
// facts, but the issue runner must still map them explicitly before the rule
// engine can evaluate them deterministically from stored evidence.
func TestIssueRunnerMapsStoredMetadataAndSocialFactsForIssueRules(t *testing.T) {
	db, runID := setupMetadataIssueRunnerDB(t)
	defer db.Close()

	result, err := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{RuleVersion: "test-rules-v1", ThinContentWordThreshold: 10}).Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// The saved page fixture intentionally omits both scalar metadata facts and
	// typed social payloads. That should yield one finding per missing control,
	// proving the adapter mapped those stored facts into the rule engine.
	wantCodes := []string{
		extract.IssueCodeHTMLLangMissing,
		extract.IssueCodeViewportMissing,
		extract.IssueCodeCharsetMissing,
		extract.IssueCodeOGTitleMissing,
		extract.IssueCodeOGDescriptionMissing,
		extract.IssueCodeOGImageMissing,
		extract.IssueCodeTwitterCardMissing,
	}
	if result.IssuesFound != len(wantCodes) || result.IssuesInserted != len(wantCodes) {
		t.Fatalf("issues found/inserted = %d/%d, want %d/%d", result.IssuesFound, result.IssuesInserted, len(wantCodes), len(wantCodes))
	}
	for _, code := range wantCodes {
		if result.CodeCounts[code] != 1 {
			t.Fatalf("code counts = %#v, want one %s", result.CodeCounts, code)
		}
	}
}

// TestIssueRunnerMapsStoredImagesForMissingImageAltRule covers the image-alt
// happy path for the adapter boundary.
//
// The rule is only correct when the storage-to-rules mapping preserves the
// alt-presence fact (`has_alt`), not just the alt string.
func TestIssueRunnerMapsStoredLinkFactsForWave2ALinkHealthRules(t *testing.T) {
	db, runID := setupLinkHealthIssueRunnerDB(t)
	defer db.Close()

	result, err := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{RuleVersion: extract.DefaultIssueRuleVersion, ThinContentWordThreshold: 10}).RunWithOptions(context.Background(), runID, IssueRunOptions{PageURLs: []string{"https://example.com/source"}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	wantCodes := []string{
		extract.IssueCodeBrokenInternalLink,
		extract.IssueCodeInternalLinkToRedirect,
		extract.IssueCodeEmptyAnchorText,
	}
	if result.IssuesFound != len(wantCodes) || result.IssuesInserted != len(wantCodes) {
		t.Fatalf("issues found/inserted = %d/%d, want %d/%d", result.IssuesFound, result.IssuesInserted, len(wantCodes), len(wantCodes))
	}
	for _, code := range wantCodes {
		if result.CodeCounts[code] != 1 {
			t.Fatalf("code counts = %#v, want one %s", result.CodeCounts, code)
		}
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != len(wantCodes) {
		t.Fatalf("stored issues = %#v, want %d issues", storedIssues, len(wantCodes))
	}
}

func TestIssueRunnerMapsStoredImagesForMissingImageAltRule(t *testing.T) {
	db, runID := setupImageAltIssueRunnerDB(t)
	defer db.Close()

	result, err := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{RuleVersion: "test-rules-v1", ThinContentWordThreshold: 10}).Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.IssuesFound != 1 || result.IssuesInserted != 1 {
		t.Fatalf("issues found/inserted = %d/%d, want 1/1", result.IssuesFound, result.IssuesInserted)
	}
	if result.CodeCounts[extract.IssueCodeMissingImageAlt] != 1 {
		t.Fatalf("code counts = %#v, want one missing_image_alt", result.CodeCounts)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 1 || storedIssues[0].Code != extract.IssueCodeMissingImageAlt {
		t.Fatalf("stored issues = %#v, want one missing_image_alt", storedIssues)
	}
}

// TestIssueRunnerSkipsLegacyImagesWithoutAltPresenceFact protects the fail-
// closed behavior for older local DB rows.
//
// Older payloads may contain:
//
//	{"url":"...","alt":""}
//
// without the newer `has_alt` fact. In that case the issue runner should not
// guess whether alt was intentionally empty or missing entirely. The correct
// behavior is to skip the rule for that image until the page is re-crawled with
// the newer extractor payload shape.
func TestIssueRunnerSkipsLegacyImagesWithoutAltPresenceFact(t *testing.T) {
	db, runID := setupLegacyImageAltIssueRunnerDB(t)
	defer db.Close()

	result, err := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{RuleVersion: "test-rules-v1", ThinContentWordThreshold: 10}).Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.IssuesFound != 0 || result.IssuesInserted != 0 {
		t.Fatalf("issues found/inserted = %d/%d, want 0/0 for legacy unknown image payload", result.IssuesFound, result.IssuesInserted)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 0 {
		t.Fatalf("stored issues = %#v, want none for legacy unknown image payload", storedIssues)
	}
}

// TestIssueRunnerRunWithOptionsScopesRuleReplacement proves the core retest
// safety model:
//
//	full family rerun          -> replace the whole extraction-issues-v* output
//	scoped rule/page rerun     -> replace only that targeted evidence
//
// Here we seed two stale findings for the same page, rerun only one control,
// and verify the untouched control still remains in storage. That keeps the
// rule/page retest workflow explainable for future UI/report actions.
func TestIssueRunnerRunWithOptionsScopesRuleReplacement(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	_, err := db.ReplaceIssuesForRunVersion(runID, testStaleExtractionIssueRuleVersion, []seo.DetectedIssue{
		{
			RunID:       runID,
			URL:         "https://example.com/missing",
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        extract.IssueCodeMissingTitle,
			Title:       "Missing title tag",
			RuleVersion: testStaleExtractionIssueRuleVersion,
		},
		{
			RunID:       runID,
			URL:         "https://example.com/missing",
			Severity:    seo.IssueWarning,
			Category:    seo.IssueCategorySEO,
			Code:        extract.IssueCodeMissingH1,
			Title:       "Missing H1",
			RuleVersion: testStaleExtractionIssueRuleVersion,
		},
	})
	if err != nil {
		t.Fatalf("seed stale issues: %v", err)
	}

	result, err := NewIssueRunner(db).RunWithOptions(context.Background(), runID, IssueRunOptions{
		RuleCodes: []string{extract.IssueCodeMissingTitle},
		PageURLs:  []string{"https://example.com/missing"},
	})
	if err != nil {
		t.Fatalf("RunWithOptions: %v", err)
	}
	if result.IssuesFound != 1 || result.CodeCounts[extract.IssueCodeMissingTitle] != 1 {
		t.Fatalf("result = %+v, want one scoped missing_title issue", result)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	foundCurrentMissingTitle := false
	foundStaleMissingH1 := false
	for _, issue := range storedIssues {
		if issue.Code == extract.IssueCodeMissingTitle && issue.URL == "https://example.com/missing" {
			if issue.RuleVersion != extract.DefaultIssueRuleVersion {
				t.Fatalf("scoped issue version = %q, want current", issue.RuleVersion)
			}
			foundCurrentMissingTitle = true
		}
		if issue.Code == extract.IssueCodeMissingH1 && issue.RuleVersion == testStaleExtractionIssueRuleVersion {
			foundStaleMissingH1 = true
		}
	}
	if !foundCurrentMissingTitle || !foundStaleMissingH1 {
		t.Fatalf("stored issues = %#v, want current missing_title and untouched stale missing_h1", storedIssues)
	}
}

func TestIssueRunnerRunWithOptionsRejectsUnknownRule(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	_, err := NewIssueRunner(db).RunWithOptions(context.Background(), runID, IssueRunOptions{RuleCodes: []string{"not_a_rule"}})
	if err == nil || !strings.Contains(err.Error(), "unknown issue rule") {
		t.Fatalf("RunWithOptions error = %v, want unknown rule", err)
	}
}

// TestIssueRunnerRunWithOptionsRejectsUnknownPageURLWithoutDeletingEvidence
// covers the operator-typo safety case.
//
// If a caller scopes a rerun to a URL that is not one of the run's saved pages,
// the runner must fail before any delete step happens. Otherwise a mistyped URL
// could silently remove real stored evidence.
func TestIssueRunnerRunWithOptionsRejectsUnknownPageURLWithoutDeletingEvidence(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	_, err := db.ReplaceIssuesForRunVersion(runID, testStaleExtractionIssueRuleVersion, []seo.DetectedIssue{{
		RunID:       runID,
		URL:         "https://example.com/typo",
		Severity:    seo.IssueWarning,
		Category:    seo.IssueCategorySEO,
		Code:        extract.IssueCodeMissingTitle,
		Title:       "Missing title tag",
		RuleVersion: testStaleExtractionIssueRuleVersion,
	}})
	if err != nil {
		t.Fatalf("seed stale typo issue: %v", err)
	}

	_, err = NewIssueRunner(db).RunWithOptions(context.Background(), runID, IssueRunOptions{
		RuleCodes: []string{extract.IssueCodeMissingTitle},
		PageURLs:  []string{"https://example.com/typo"},
	})
	if err == nil || !strings.Contains(err.Error(), "not a saved page") {
		t.Fatalf("RunWithOptions error = %v, want unknown page URL", err)
	}

	storedIssues, err := db.ListIssues(runID)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(storedIssues) != 1 || storedIssues[0].URL != "https://example.com/typo" {
		t.Fatalf("scoped typo rerun should not delete evidence: %#v", storedIssues)
	}
}

func TestIssueRunnerRequiresStorage(t *testing.T) {
	_, err := (*IssueRunner)(nil).Run(context.Background(), 1)
	if err == nil {
		t.Fatal("Run returned nil error for nil runner")
	}

	_, err = NewIssueRunner(nil).Run(context.Background(), 1)
	if err == nil {
		t.Fatal("Run returned nil error for nil storage")
	}
}

func TestIssueRunnerDefaultsBlankRuleVersion(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	runner := NewIssueRunnerWithEngine(db, extract.IssueRuleEngine{
		RuleVersion:              "   ",
		ThinContentWordThreshold: 100,
	})

	result, err := runner.Run(context.Background(), runID)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.RuleVersion != extract.DefaultIssueRuleVersion {
		t.Fatalf("RuleVersion = %q, want default", result.RuleVersion)
	}
}

func TestIssueRunnerHonorsContextCancellation(t *testing.T) {
	db, runID := setupIssueRunnerDB(t)
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewIssueRunner(db).Run(ctx, runID)
	if err != context.Canceled {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

func setupIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, runID := setupIssueRunnerRun(t, "issues")
	inserted, err := db.InsertPages([]storage.SavedPage{
		{
			RunID:           runID,
			RawURL:          "https://example.com/missing",
			NormalizedURL:   "https://example.com/missing",
			StatusCode:      200,
			ContentType:     "text/html",
			Lang:            "en",
			Charset:         "utf-8",
			Viewport:        "width=device-width, initial-scale=1",
			OGTagsJSON:      `{"og:title":["Missing Page"],"og:description":["Description for missing page"],"og:image":["https://example.com/hero.jpg"]}`,
			TwitterTagsJSON: `{"twitter:card":["summary"]}`,
			JSONLDJSON:      `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebPage\"}","valid":true}]`,
			RobotsMeta:      "noindex,nofollow",
			WordCount:       42,
			TextHash:        "hash",
			IsInternal:      true,
		},
		{
			RunID:           runID,
			RawURL:          "https://example.com/file.pdf",
			NormalizedURL:   "https://example.com/file.pdf",
			StatusCode:      200,
			ContentType:     "application/pdf",
			Title:           "PDF",
			MetaDescription: "PDF",
			H1:              "PDF",
			H1Count:         1,
			CanonicalURL:    "https://example.com/file.pdf",
			WordCount:       500,
			TextHash:        "hash",
			IsInternal:      true,
		},
	})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("InsertPages inserted = %d, want 2", inserted)
	}

	return db, runID
}

func setupContentSignalIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	sharedHash := testSHA256Hex("a")
	db, runID := setupIssueRunnerRun(t, "content-signals")
	inserted, err := db.InsertPages([]storage.SavedPage{
		contentSignalSavedPage(runID, "https://example.com/b", "Stored Content Page B", "Meta description for stored content page B", sharedHash, 120, "exact-b"),
		contentSignalSavedPage(runID, "https://example.com/unique", "Unique Stored Content Page", "Meta description for unique stored content page", testSHA256Hex("b"), 120, "exact-unique"),
		contentSignalSavedPage(runID, "https://example.com/a", "Stored Content Page A", "Meta description for stored content page A", sharedHash, 120, "exact-a"),
	})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 3 {
		t.Fatalf("InsertPages inserted = %d, want 3", inserted)
	}
	return db, runID
}

func setupMetadataIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, runID := setupIssueRunnerRun(t, "metadata")
	inserted, err := db.InsertPages([]storage.SavedPage{{
		RunID:           runID,
		RawURL:          "https://example.com/meta",
		NormalizedURL:   "https://example.com/meta",
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "Metadata Page",
		MetaDescription: "Description for metadata page",
		H1:              "Heading",
		H1Count:         1,
		CanonicalURL:    "https://example.com/meta",
		JSONLDJSON:      `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebPage\"}","valid":true}]`,
		WordCount:       500,
		TextHash:        "hash",
		IsInternal:      true,
	}})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("InsertPages inserted = %d, want 1", inserted)
	}
	return db, runID
}

func setupLinkHealthIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, runID := setupIssueRunnerRun(t, "link-health")
	inserted, err := db.InsertPages([]storage.SavedPage{
		contentSignalSavedPage(runID, "https://example.com/source", "Source Landing Page", "Meta description for source page", testSHA256Hex("s"), 120, "source-hash"),
		contentSignalSavedPage(runID, "https://example.com/noncanonical", "Variant Landing Page", "Meta description for variant page", testSHA256Hex("n"), 120, "variant-hash"),
	})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("InsertPages inserted = %d, want 2", inserted)
	}
	_, err = db.Conn().Exec(`UPDATE saved_pages SET canonical_url = ? WHERE run_id = ? AND normalized_url = ?`, "https://example.com/preferred", runID, "https://example.com/noncanonical")
	if err != nil {
		t.Fatalf("update canonical url: %v", err)
	}
	if err := db.InsertAttempts([]storage.URLAttempt{
		{RunID: runID, RawURL: "https://example.com/redirect", NormalizedURL: "https://example.com/redirect", AttemptNumber: 1, StatusCode: intPtr(301), ContentType: "text/html", RedirectChainJSON: `["https://example.com/redirect","https://example.com/final"]`},
		{RunID: runID, RawURL: "https://example.com/missing", NormalizedURL: "https://example.com/missing", AttemptNumber: 1, StatusCode: intPtr(404), ContentType: "text/html"},
	}); err != nil {
		t.Fatalf("InsertAttempts: %v", err)
	}
	_, err = db.InsertLinks([]storage.Link{
		{RunID: runID, SourceURL: "https://example.com/source", TargetURL: "https://example.com/redirect", AnchorText: "Redirect target", IsInternal: true, TargetDomain: "example.com", Placement: "body"},
		{RunID: runID, SourceURL: "https://example.com/source", TargetURL: "https://example.com/missing", AnchorText: "Broken target", IsInternal: true, TargetDomain: "example.com", Placement: "body"},
		{RunID: runID, SourceURL: "https://example.com/source", TargetURL: "https://example.com/empty-anchor", AnchorText: "   ", IsInternal: true, TargetDomain: "example.com", Placement: "navigation"},
		{RunID: runID, SourceURL: "https://example.com/source", TargetURL: "https://example.com/noncanonical", AnchorText: "Variant page", IsInternal: true, TargetDomain: "example.com", Placement: "body"},
		{RunID: runID, SourceURL: "https://example.com/source", TargetURL: "https://example.com/image-link", AnchorText: "", IsInternal: true, TargetDomain: "example.com", Placement: "image"},
	})
	if err != nil {
		t.Fatalf("InsertLinks: %v", err)
	}
	return db, runID
}

func setupImageAltIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, runID := setupIssueRunnerRun(t, "image-alt")
	inserted, err := db.InsertPages([]storage.SavedPage{imageAltSavedPage(runID, "https://example.com/images")})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("InsertPages inserted = %d, want 1", inserted)
	}
	return db, runID
}

// setupLegacyImageAltIssueRunnerDB seeds a page row that mimics an older
// saved_images payload from before `has_alt` existed. Keeping this separate
// from the current fixture makes the test intent obvious: we are verifying a
// compatibility edge, not the normal modern extractor output.
func setupLegacyImageAltIssueRunnerDB(t *testing.T) (*storage.DB, int64) {
	t.Helper()

	db, runID := setupIssueRunnerRun(t, "legacy-image-alt")
	inserted, err := db.InsertPages([]storage.SavedPage{legacyImageAltSavedPage(runID, "https://example.com/legacy-images")})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}
	if inserted != 1 {
		t.Fatalf("InsertPages inserted = %d, want 1", inserted)
	}
	return db, runID
}

func setupIssueRunnerRun(t *testing.T, slug string) (*storage.DB, int64) {
	t.Helper()

	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatalf("OpenTemp: %v", err)
	}

	project, err := db.CreateProject(slug, slug, "")
	if err != nil {
		db.Close()
		t.Fatalf("CreateProject: %v", err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com", "example.com", "")
	if err != nil {
		db.Close()
		t.Fatalf("CreateSite: %v", err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		db.Close()
		t.Fatalf("CreateRun: %v", err)
	}
	return db, run.ID
}

func testSHA256Hex(fill string) string {
	return strings.Repeat(fill, sha256.Size*2)
}

func intPtr(v int) *int {
	return &v
}

func contentSignalSavedPage(runID int64, pageURL, title, description, normalizedTokenHash string, wordCount int, textHash string) storage.SavedPage {
	return storage.SavedPage{
		RunID:              runID,
		RawURL:             pageURL,
		NormalizedURL:      pageURL,
		StatusCode:         200,
		ContentType:        "text/html",
		Title:              title,
		MetaDescription:    description,
		H1:                 "Heading",
		H1Count:            1,
		CanonicalURL:       pageURL,
		Lang:               "en",
		Charset:            "utf-8",
		Viewport:           "width=device-width, initial-scale=1",
		OGTagsJSON:         `{"og:title":["` + title + `"],"og:description":["` + description + `"],"og:image":["https://example.com/hero.jpg"]}`,
		TwitterTagsJSON:    `{"twitter:card":["summary"]}`,
		JSONLDJSON:         `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebPage\"}","valid":true}]`,
		WordCount:          wordCount,
		TextHash:           textHash,
		ContentSignalsJSON: `{"normalized_token_hash":"` + normalizedTokenHash + `"}`,
		IsInternal:         true,
	}
}

func imageAltSavedPage(runID int64, pageURL string) storage.SavedPage {
	return storage.SavedPage{
		RunID:           runID,
		RawURL:          pageURL,
		NormalizedURL:   pageURL,
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "Image Accessibility Page",
		MetaDescription: "Description for image accessibility page",
		H1:              "Heading",
		H1Count:         1,
		CanonicalURL:    pageURL,
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTagsJSON:      `{"og:title":["Image Accessibility Page"],"og:description":["Description for image accessibility page"],"og:image":["https://example.com/hero.jpg"]}`,
		TwitterTagsJSON: `{"twitter:card":["summary"]}`,
		JSONLDJSON:      `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebPage\"}","valid":true}]`,
		WordCount:       500,
		TextHash:        "hash",
		ImagesJSON:      `[{"url":"https://example.com/hero.jpg","alt":"Company hero","has_alt":true},{"url":"https://example.com/logo.jpg","has_alt":false}]`,
		IsInternal:      true,
	}
}

// legacyImageAltSavedPage intentionally omits `has_alt` to simulate a local DB
// row produced by older code. That gives the adapter/rule tests a concrete,
// readable fixture for the fail-closed legacy path.
func legacyImageAltSavedPage(runID int64, pageURL string) storage.SavedPage {
	return storage.SavedPage{
		RunID:           runID,
		RawURL:          pageURL,
		NormalizedURL:   pageURL,
		StatusCode:      200,
		ContentType:     "text/html",
		Title:           "Legacy Image Accessibility Page",
		MetaDescription: "Description for legacy image accessibility page",
		H1:              "Heading",
		H1Count:         1,
		CanonicalURL:    pageURL,
		Lang:            "en",
		Charset:         "utf-8",
		Viewport:        "width=device-width, initial-scale=1",
		OGTagsJSON:      `{"og:title":["Legacy Image Accessibility Page"],"og:description":["Description for legacy image accessibility page"],"og:image":["https://example.com/hero.jpg"]}`,
		TwitterTagsJSON: `{"twitter:card":["summary"]}`,
		JSONLDJSON:      `[{"raw":"{\"@context\":\"https://schema.org\",\"@type\":\"WebPage\"}","valid":true}]`,
		WordCount:       500,
		TextHash:        "hash",
		ImagesJSON:      `[{"url":"https://example.com/legacy.jpg","alt":""}]`,
		IsInternal:      true,
	}
}

func TestOnlyVerifiedCanonicalGetsLinkAdvice(t *testing.T) {
	const source = "https://site.test/source"
	const variant = "https://site.test/variant"
	const target = "https://site.test/target"
	for _, tc := range []struct {
		status                        int
		final, chain, preferred, want string
	}{
		{200, target, "", target, extract.IssueCodeInternalLinkToNoncanonical},
		{200, target, "", "", extract.IssueCodeInternalLinkToNoncanonical},
		{200, variant, "", "", "canonical_target_return"},
		{200, source, "", "", "canonical_target_redirect"},
		{200, "", `["https://site.test/target","https://site.test/variant"]`, "", "canonical_target_return"},
		{404, target, "", "", "canonical_target_broken"},
		{200, target, "", source, "canonical_target_chain"},
		{0, "", "", "", ""},
	} {
		var pages []storage.SavedPage
		for _, u := range []string{source, variant, target} {
			if u == target && (tc.status != 200 || tc.final != target && tc.chain == "") {
				continue
			}
			pages = append(pages, contentSignalSavedPage(1, u, "Title", "Description", "", 120, ""))
		}
		var attempts []storage.URLAttempt
		if tc.status > 0 {
			attempts = []storage.URLAttempt{{NormalizedURL: target, FinalURL: tc.final, RedirectChainJSON: tc.chain, StatusCode: &tc.status}}
		}
		inputs, err := issuePagesFromRunData(pages, []storage.Link{{SourceURL: source, TargetURL: variant, IsInternal: true}}, attempts, map[string]pageControls{variant: {preferred: target}, target: {preferred: tc.preferred}}, false)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, i := range extract.NewIssueRuleEngine().AnalyzePages(inputs) {
			if i.Code == extract.IssueCodeInternalLinkToNoncanonical || strings.HasPrefix(i.Code, "canonical_target_") {
				got += i.Code
			}
		}
		if got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}

func TestDistinctIssueSummaryKeepsEachAddress(t *testing.T) {
	db, id := setupIssueRunnerRun(t, "aliases")
	defer db.Close()
	p := contentSignalSavedPage(id, "https://site.test/a", "", "", testSHA256Hex("b"), 100, testSHA256Hex("a"))
	q := p
	q.RawURL = "https://site.test/b"
	q.NormalizedURL = q.RawURL
	q.CanonicalURL = ""
	if _, err := db.InsertPages([]storage.SavedPage{p, q}); err != nil {
		t.Fatal(err)
	}
	if access, err := PageAccessURLs(db, id, p.RawURL); err != nil || len(access.Pages) != 1 {
		t.Error("aliases in access counts", access.Pages, err)
	}
	result, err := NewIssueRunner(db).RunWithOptions(t.Context(), id, IssueRunOptions{RuleCodes: []string{"missing_title"}})
	if err != nil || result.IssuesFound != 1 || result.CodeCounts["missing_title"] != 1 || result.IssuesInserted != 2 {
		t.Error(result, err)
	}
}
