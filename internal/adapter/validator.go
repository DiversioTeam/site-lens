package adapter

import (
	"context"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func (s *CrawlStore) SaveValidator(_ context.Context, id int64, key, tag string, hop seo.ResponseHop) error {
	return s.db.SaveValidator(id, key, tag, hop)
}

// Reuse only facts that survived the normal typed read path. The identity,
// depth, elapsed time, attempt and header facts are from the current visit.
func (s *CrawlStore) PriorDocument(ctx context.Context, id int64, key string) (*crawl.PriorDocument, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	cached, err := s.db.Validator(id, key)
	if err != nil || cached == nil {
		return nil, err
	}
	p := cached.Page
	if p.Passages == nil || p.Indexing == nil || p.StatusCode != 200 || p.NormalizedURL != key || p.RunID != id {
		return nil, nil
	}
	data, err := p.ExtractionPayloads()
	if err != nil {
		return nil, err
	}
	doc := seo.PageExtraction{
		Passages: p.Passages, Indexing: *p.Indexing, Title: p.Title, MetaDescription: p.MetaDescription, H1: p.H1, H1Count: p.H1Count, H2: p.H2, H3: p.H3,
		CanonicalURL: p.CanonicalURL, RobotsMeta: p.RobotsMeta, Lang: p.Lang, Charset: p.Charset, Viewport: p.Viewport,
		MetaTags: data.MetaTags, OGTags: data.OGTags, TwitterTags: data.TwitterTags, JSONLD: data.JSONLD,
		Analytics: data.Analytics, Images: data.Images, Hreflang: data.Hreflang, ContentSignals: data.ContentSignals, Accessibility: data.Accessibility,
		WordCount: p.WordCount, TextHash: p.TextHash, MainText: p.MainText, MainTextTruncated: p.MainTextTruncated,
		InternalLinksCount: p.InternalLinksCount, ExternalLinksCount: p.ExternalLinksCount,
	}
	for _, l := range cached.Links {
		doc.Links = append(doc.Links, seo.ExtractedLink{URL: l.TargetURL, AnchorText: l.AnchorText, IsInternal: l.IsInternal, TargetDomain: l.TargetDomain, Placement: seo.LinkPlacement(l.Placement)})
	}
	return &crawl.PriorDocument{RunID: id, Tag: cached.Tag, Headers: cached.Hop, Length: p.ContentLength, Extraction: doc}, nil
}
