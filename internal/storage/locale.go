package storage

import "github.com/DiversioTeam/site-lens/pkg/seo"

// HreflangReferences avoids decoding unrelated payloads for localized pages.
func (p SavedPage) HreflangReferences() ([]seo.HreflangReference, error) {
	return decodeExtractionJSON[[]seo.HreflangReference](extractionJSONFieldHreflang, p.HreflangJSON)
}
