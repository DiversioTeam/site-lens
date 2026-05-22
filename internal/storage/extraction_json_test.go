package storage

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestSavedPageExtractionPayloadsDecodesTypedJSON(t *testing.T) {
	page := SavedPage{
		MetaTagsJSON:    `[{"name":"description","content":"Description"}]`,
		OGTagsJSON:      `{"og:title":["Title"]}`,
		TwitterTagsJSON: `{"twitter:card":["summary"]}`,
		JSONLDJSON:      `[{"raw":"{\"@type\":\"WebPage\"}","valid":true}]`,
		SchemaOrgJSON:   `[{"@type":"Organization","name":"Example"}]`,
		AnalyticsJSON:   `[{"provider":"google_analytics_4","id":"G-ABC1234"}]`,
		ImagesJSON:      `[{"url":"https://example.com/hero.png","alt":"Hero"}]`,
		HreflangJSON:    `[{"lang":"fr","url":"https://example.com/fr"}]`,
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
	if len(payloads.Hreflang) != 1 || payloads.Hreflang[0].Lang != "fr" {
		t.Errorf("Hreflang = %#v", payloads.Hreflang)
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
}

func TestSavedPageExtractionPayloadsRejectsMalformedJSON(t *testing.T) {
	page := SavedPage{ImagesJSON: `[{"url":"https://example.com/hero.png"}`}

	_, err := page.ExtractionPayloads()
	if err == nil || !strings.Contains(err.Error(), extractionJSONFieldImages) {
		t.Fatalf("ExtractionPayloads error = %v, want images field decode error", err)
	}
}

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

func TestListPagesValidatesExtractionJSON(t *testing.T) {
	db, runID := setupExtractionJSONRun(t)
	defer db.Close()

	_, err := db.InsertPages([]SavedPage{{
		RunID:         runID,
		RawURL:        "https://example.com",
		NormalizedURL: "https://example.com",
		StatusCode:    200,
		ContentType:   "text/html",
		MetaTagsJSON:  `[{"name":"description","content":"Description"}]`,
		IsInternal:    true,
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
