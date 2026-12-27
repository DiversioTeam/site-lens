package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	extractionJSONFieldMetaTags       = "meta_tags_json"
	extractionJSONFieldOGTags         = "og_tags_json"
	extractionJSONFieldTwitterTags    = "twitter_tags_json"
	extractionJSONFieldJSONLD         = "json_ld_json"
	extractionJSONFieldSchemaOrg      = "schema_org_json"
	extractionJSONFieldAnalytics      = "analytics_json"
	extractionJSONFieldImages         = "images_json"
	extractionJSONFieldHreflang       = "hreflang_json"
	extractionJSONFieldContentSignals = "content_signals_json"
	extractionJSONFieldAccessibility  = "accessibility_json"
)

// ExtractionPayloads is the typed form of the JSON columns stored on
// saved_pages.
//
// SQLite stores these values as TEXT because that keeps the early schema simple
// and queryable. Go code should still treat them as typed data at package
// boundaries:
//
//	saved_pages JSON text ──decode──▶ ExtractionPayloads
//
// That keeps reports and future admin/API code from guessing JSON shapes.
type ExtractionPayloads struct {
	MetaTags    []seo.MetaTag
	OGTags      map[string][]string
	TwitterTags map[string][]string
	JSONLD      []seo.JSONLDRecord
	// SchemaOrg is intentionally raw JSON for now. The extractor does not yet
	// emit schema.org microdata/RDFa records, but validating this column as an
	// array of JSON values prevents completely untyped drift until that payload
	// gets a first-class seo type.
	SchemaOrg      []json.RawMessage
	Analytics      []seo.AnalyticsMarker
	Images         []seo.ImageReference
	Hreflang       []seo.HreflangReference
	ContentSignals seo.ContentSignals
	Accessibility  seo.AccessibilitySignals
}

// ExtractionPayloads decodes rich extraction JSON fields into typed payloads.
// Empty SQL values return zero-value typed payloads, which callers can treat as
// no payload present.
func (p SavedPage) ExtractionPayloads() (ExtractionPayloads, error) {
	metaTags, err := decodeExtractionJSON[[]seo.MetaTag](extractionJSONFieldMetaTags, p.MetaTagsJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	ogTags, err := decodeExtractionJSON[map[string][]string](extractionJSONFieldOGTags, p.OGTagsJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	twitterTags, err := decodeExtractionJSON[map[string][]string](extractionJSONFieldTwitterTags, p.TwitterTagsJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	jsonLD, err := decodeExtractionJSON[[]seo.JSONLDRecord](extractionJSONFieldJSONLD, p.JSONLDJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	schemaOrg, err := decodeExtractionJSON[[]json.RawMessage](extractionJSONFieldSchemaOrg, p.SchemaOrgJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	analytics, err := decodeExtractionJSON[[]seo.AnalyticsMarker](extractionJSONFieldAnalytics, p.AnalyticsJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	images, err := decodeExtractionJSON[[]seo.ImageReference](extractionJSONFieldImages, p.ImagesJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	hreflang, err := decodeExtractionJSON[[]seo.HreflangReference](extractionJSONFieldHreflang, p.HreflangJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	contentSignals, err := decodeExtractionJSON[seo.ContentSignals](extractionJSONFieldContentSignals, p.ContentSignalsJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}
	accessibility, err := decodeExtractionJSON[seo.AccessibilitySignals](extractionJSONFieldAccessibility, p.AccessibilityJSON)
	if err != nil {
		return ExtractionPayloads{}, err
	}

	if accessibility.Capture > seo.CaptureVersion {
		return ExtractionPayloads{}, fmt.Errorf("accessibility_json: %w", ErrUnknownField)
	}
	if c := accessibility.Controls; c != nil && (c.UnsureButtons < 0 || c.UnsureFields < 0 || c.UnnamedButtons < 0 || c.UnnamedButtons > c.Buttons || c.UnlabelledFields < 0 || c.UnlabelledFields > c.Fields || c.PlaceholderOnly < 0 || c.PlaceholderOnly > c.Fields-c.UnlabelledFields || c.HiddenButtons < 0 || c.HiddenButtons > c.UnnamedButtons || c.HiddenFields < 0 || c.HiddenFields > c.UnlabelledFields) {
		return ExtractionPayloads{}, fmt.Errorf("accessibility_json: invalid control counts")
	}
	if n := accessibility.HiddenLinksCount; n < 0 || n > accessibility.UnlabelledLinksCount {
		return ExtractionPayloads{}, fmt.Errorf("accessibility_json: invalid link counts")
	}
	return ExtractionPayloads{
		MetaTags:       metaTags,
		OGTags:         ogTags,
		TwitterTags:    twitterTags,
		JSONLD:         jsonLD,
		SchemaOrg:      schemaOrg,
		Analytics:      analytics,
		Images:         images,
		Hreflang:       hreflang,
		ContentSignals: contentSignals,
		Accessibility:  accessibility,
	}, nil
}

// ValidateExtractionJSON verifies that saved-page JSON columns can be decoded
// into the typed shapes Site Lens expects.
func (p SavedPage) ValidateExtractionJSON() error {
	_, err := p.ExtractionPayloads()
	return err
}

// ErrUnknownField means that a newer release saved the page.
var ErrUnknownField = errors.New("this run was saved by a newer version of Site Lens. Update Site Lens to read it")

// decodeExtractionJSON is the small type gate for one JSON column.
//
// It does three things on purpose:
//
//  1. Treat empty SQL text as "no payload".
//  2. Decode into a concrete Go type chosen by the caller.
//  3. Reject unknown struct fields and trailing JSON values.
//
// That keeps optional storage compact while still catching shape drift before
// reports/admin/API code consumes saved-page facts.
func decodeExtractionJSON[T any](fieldName, raw string) (T, error) {
	var value T
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return value, nil
	}

	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		if strings.HasPrefix(err.Error(), "json: unknown field") { // The package has no error value for it.
			return value, fmt.Errorf("%s: %w: %w", fieldName, ErrUnknownField, err)
		}
		return value, fmt.Errorf("%s: decode JSON: %w", fieldName, err)
	}

	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return value, fmt.Errorf("%s: trailing JSON value", fieldName)
		}
		return value, fmt.Errorf("%s: trailing JSON: %w", fieldName, err)
	}
	return value, nil
}
