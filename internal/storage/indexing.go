package storage

import "github.com/DiversioTeam/site-lens/pkg/seo"

// IndexingMetaTags avoids decoding unrelated image and analytics payloads
// when building a standalone policy snapshot.
func (p SavedPage) IndexingMetaTags() ([]seo.MetaTag, error) {
	return decodeExtractionJSON[[]seo.MetaTag](extractionJSONFieldMetaTags, p.MetaTagsJSON)
}
