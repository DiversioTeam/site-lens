package storage

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestSavedPageExtractionPayloadsDecodesTypedJSON(t *testing.T) {
	page := SavedPage{
		MetaTagsJSON:       `[{"name":"description","content":"Description"}]`,
		OGTagsJSON:         `{"og:title":["Title"]}`,
		TwitterTagsJSON:    `{"twitter:card":["summary"]}`,
		JSONLDJSON:         `[{"raw":"{\"@type\":\"WebPage\"}","valid":true}]`,
		SchemaOrgJSON:      `[{"@type":"Organization","name":"Example"}]`,
		AnalyticsJSON:      `[{"provider":"google_analytics_4","id":"G-ABC1234"}]`,
		ImagesJSON:         `[{"url":"https://example.com/hero.png","alt":"Hero","has_alt":true}]`,
		HreflangJSON:       `[{"lang":"fr","url":"https://example.com/fr"}]`,
		ContentSignalsJSON: `{"normalized_token_hash":"abc123","top_terms":[{"text":"hero","count":2}],"top_bigrams":[{"text":"hero image","count":1}]}`,
	}

	payloads, err := page.ExtractionPayloads()
	if err != nil {
		t.Fatalf("ExtractionPayloads: %v", err)
	}

	if len(payloads.MetaTags) != 1 || payloads.MetaTags[0].Name != "description" {
		t.Errorf("MetaTags = %#v", payloads.MetaTags)
	}
	if got := payloads.OGTags["og:title"]; len(got) != 1 || got[0] != "Title" {
		t.Errorf("OGTags = %#v", payloads.OGTags)
	}
	if got := payloads.TwitterTags["twitter:card"]; len(got) != 1 || got[0] != "summary" {
		t.Errorf("TwitterTags = %#v", payloads.TwitterTags)
	}
	if len(payloads.JSONLD) != 1 || !payloads.JSONLD[0].Valid {
		t.Errorf("JSONLD = %#v", payloads.JSONLD)
	}
	if len(payloads.SchemaOrg) != 1 || !strings.Contains(string(payloads.SchemaOrg[0]), "Organization") {
		t.Errorf("SchemaOrg = %#v", payloads.SchemaOrg)
	}
	if len(payloads.Analytics) != 1 || payloads.Analytics[0].ID != "G-ABC1234" {
		t.Errorf("Analytics = %#v", payloads.Analytics)
	}
	if len(payloads.Images) != 1 || payloads.Images[0].Alt != "Hero" {
		t.Errorf("Images = %#v", payloads.Images)
	}
	if len(payloads.Images) == 1 && (payloads.Images[0].HasAlt == nil || !*payloads.Images[0].HasAlt) {
		t.Errorf("Images missing expected alt-presence fact: %#v", payloads.Images)
	}
	if len(payloads.Hreflang) != 1 || payloads.Hreflang[0].Lang != "fr" {
		t.Errorf("Hreflang = %#v", payloads.Hreflang)
	}
	if payloads.ContentSignals.NormalizedTokenHash != "abc123" {
		t.Errorf("ContentSignals.NormalizedTokenHash = %q", payloads.ContentSignals.NormalizedTokenHash)
	}
	if len(payloads.ContentSignals.TopTerms) != 1 || payloads.ContentSignals.TopTerms[0].Text != "hero" || payloads.ContentSignals.TopTerms[0].Count != 2 {
		t.Errorf("ContentSignals.TopTerms = %#v", payloads.ContentSignals.TopTerms)
	}
	if len(payloads.ContentSignals.TopBigrams) != 1 || payloads.ContentSignals.TopBigrams[0].Text != "hero image" {
		t.Errorf("ContentSignals.TopBigrams = %#v", payloads.ContentSignals.TopBigrams)
	}
}

func TestSavedPageExtractionPayloadsAllowsEmptyJSONFields(t *testing.T) {
	payloads, err := (SavedPage{}).ExtractionPayloads()
	if err != nil {
		t.Fatalf("ExtractionPayloads: %v", err)
	}
	if payloads.MetaTags != nil || payloads.OGTags != nil || payloads.Images != nil {
		t.Fatalf("payloads = %#v, want zero-value typed payloads", payloads)
	}
	if payloads.ContentSignals.NormalizedTokenHash != "" || payloads.ContentSignals.TopTerms != nil {
		t.Fatalf("ContentSignals = %#v, want zero value", payloads.ContentSignals)
	}
}

// TestSavedPageExtractionPayloadsRejectsMalformedJSON keeps the storage error
// shape human-debuggable.
//
// We do not just want "bad JSON"; we want an error that points directly at the
// drifting column so a developer can inspect the right saved_pages payload.
func TestSavedPageExtractionPayloadsRejectsMalformedJSON(t *testing.T) {
	page := SavedPage{ImagesJSON: `[{"url":"https://example.com/hero.png"}`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldImages) {
		t.Fatalf("ExtractionPayloads error = %v, want images field decode error", err)
	}
}

// TestSavedPageExtractionPayloadsAllowsLegacyImagesWithoutHasAlt documents the
// backward-compatibility contract for older local DB rows.
//
// First principle: additive payload evolution should not make old rows unreadable.
// A legacy image payload that only stored `alt` should still decode, but the
// newer `HasAlt` fact should come back as nil so downstream rules can fail
// closed instead of guessing.
func TestSavedPageExtractionPayloadsAllowsLegacyImagesWithoutHasAlt(t *testing.T) {
	page := SavedPage{ImagesJSON: `[{"url":"https://example.com/hero.png","alt":""}]`}

	payloads, err := page.ExtractionPayloads()
	if err != nil {
		t.Fatalf("ExtractionPayloads: %v", err)
	}
	if len(payloads.Images) != 1 {
		t.Fatalf("Images = %#v, want one legacy image", payloads.Images)
	}
	if payloads.Images[0].HasAlt != nil {
		t.Fatalf("HasAlt = %#v, want nil for legacy image payload", payloads.Images[0].HasAlt)
	}
}

// TestSavedPageExtractionPayloadsRejectsWrongJSONShape protects the typed
// storage boundary.
//
// Valid JSON is not enough. The stored payload must also match the expected Go
// shape so reports and issue rules can rely on stable typed facts.
func TestSavedPageExtractionPayloadsRejectsWrongJSONShape(t *testing.T) {
	page := SavedPage{OGTagsJSON: `{"og:title":"Title"}`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldOGTags) {
		t.Fatalf("ExtractionPayloads error = %v, want og field shape error", err)
	}
}

func TestSavedPageExtractionPayloadsRejectsUnknownStructFields(t *testing.T) {
	page := SavedPage{MetaTagsJSON: `[{"name":"description","unexpected":"drift"}]`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("ExtractionPayloads error = %v, want unknown field error", err)
	}
}

func TestSavedPageExtractionPayloadsRejectsWrongSchemaOrgShape(t *testing.T) {
	page := SavedPage{SchemaOrgJSON: `{"@type":"Organization"}`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldSchemaOrg) {
		t.Fatalf("ExtractionPayloads error = %v, want schema_org_json shape error", err)
	}
}

func TestSavedPageExtractionPayloadsRejectsUnknownContentSignalsField(t *testing.T) {
	page := SavedPage{ContentSignalsJSON: `{"unexpected":true}`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldContentSignals) {
		t.Fatalf("ExtractionPayloads error = %v, want content_signals_json validation error", err)
	}
}

func TestSavedPageExtractionPayloadsRejectsTrailingJSON(t *testing.T) {
	page := SavedPage{AnalyticsJSON: `[{"provider":"google_analytics_4","id":"G-ABC1234"}] []`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), "trailing JSON") {
		t.Fatalf("ExtractionPayloads error = %v, want trailing JSON error", err)
	}
}

func TestInsertPagesValidatesExtractionJSON(t *testing.T) {
	db, runID := setupExtractionJSONRun(t)
	defer db.Close()

	_, err := db.InsertPages([]SavedPage{{
		RunID:         runID,
		RawURL:        "https://example.com/invalid",
		NormalizedURL: "https://example.com/invalid",
		StatusCode:    200,
		ContentType:   "text/html",
		MetaTagsJSON:  `[{"unknown":"field"}]`,
		IsInternal:    true,
	}})
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldMetaTags) {
		t.Fatalf("InsertPages invalid JSON error = %v, want meta_tags_json validation error", err)
	}
}

func TestInsertPagesValidatesContentSignalsJSON(t *testing.T) {
	db, runID := setupExtractionJSONRun(t)
	defer db.Close()

	_, err := db.InsertPages([]SavedPage{{
		RunID:              runID,
		RawURL:             "https://example.com/invalid-signals",
		NormalizedURL:      "https://example.com/invalid-signals",
		StatusCode:         200,
		ContentType:        "text/html",
		ContentSignalsJSON: `{"unexpected":true}`,
		IsInternal:         true,
	}})
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldContentSignals) {
		t.Fatalf("InsertPages invalid content signals error = %v, want content_signals_json validation error", err)
	}
}

func TestListPagesValidatesExtractionJSON(t *testing.T) {
	db, runID := setupExtractionJSONRun(t)
	defer db.Close()

	_, err := db.InsertPages([]SavedPage{{
		RunID:              runID,
		RawURL:             "https://example.com",
		NormalizedURL:      "https://example.com",
		StatusCode:         200,
		ContentType:        "text/html",
		MetaTagsJSON:       `[{"name":"description","content":"Description"}]`,
		ContentSignalsJSON: `{"normalized_token_hash":"abc123","top_terms":[{"text":"hero","count":2}]}`,
		IsInternal:         true,
	}})
	if err != nil {
		t.Fatalf("InsertPages: %v", err)
	}

	pages, err := db.ListPages(runID)
	if err != nil {
		t.Fatalf("ListPages valid JSON: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("len(pages) = %d, want 1", len(pages))
	}
	payloads, err := pages[0].ExtractionPayloads()
	if err != nil {
		t.Fatalf("ExtractionPayloads from listed page: %v", err)
	}
	if len(payloads.MetaTags) != 1 {
		t.Fatalf("MetaTags = %#v, want one", payloads.MetaTags)
	}
	if payloads.ContentSignals.NormalizedTokenHash != "abc123" || len(payloads.ContentSignals.TopTerms) != 1 {
		t.Fatalf("ContentSignals = %#v, want persisted payload", payloads.ContentSignals)
	}

	_, err = db.Conn().Exec(`UPDATE saved_pages SET meta_tags_json = ? WHERE run_id = ?`, `[{"unknown":"field"}]`, runID)
	if err != nil {
		t.Fatalf("corrupt meta_tags_json: %v", err)
	}

	_, err = db.ListPages(runID)
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldMetaTags) {
		t.Fatalf("ListPages invalid JSON error = %v, want meta_tags_json validation error", err)
	}
}

func setupExtractionJSONRun(t *testing.T) (*DB, int64) {
	t.Helper()

	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}

	project, err := db.CreateProject("json-validation", "JSON Validation", "")
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.com", "example.com", "")
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	return db, run.ID
}

func TestDecodeExtractionJSONAllowsValidTypedValues(t *testing.T) {
	got, err := decodeExtractionJSON[[]seo.AnalyticsMarker](extractionJSONFieldAnalytics, `[{"provider":"google_tag_manager","id":"GTM-ABCD"}]`)
	if err != nil {
		t.Fatalf("decodeExtractionJSON: %v", err)
	}
	if len(got) != 1 || got[0].Provider != "google_tag_manager" {
		t.Fatalf("decoded analytics = %#v", got)
	}
}
