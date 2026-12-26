// Package adapter contains boundary glue between packages that intentionally do
// not import each other directly.
//
// Its first job is to bridge the crawl.Store interface to storage.DB while
// respecting the boundary that internal/crawl must not import internal/storage.
//
// # Why this package exists
//
// The Go import graph enforces our architectural boundary:
//
//	cmd/site-lens → internal/crawl     (orchestrator loop)
//	cmd/site-lens → internal/storage   (SQLite persistence)
//	cmd/site-lens → internal/adapter   (this package — the bridge)
//
//	internal/crawl ⊥ internal/storage  (must NOT import each other)
//
// The orchestrator needs to persist attempts, pages, links, and metrics.
// The storage layer provides those operations. But neither package
// can import the other. The adapter lives in the middle: it imports
// BOTH crawl (for the Store interface) and storage (for the DB),
// and translates between them.
//
// The same boundary idea is used for deterministic issues:
// issue_runner.go maps storage.SavedPage rows into extract.IssuePage facts,
// runs the rule engine, then stores seo.DetectedIssue rows. That keeps
// internal/crawl focused on fetching/scheduling and keeps internal/extract
// free of SQLite imports.
//
// This is dependency inversion: the crawl package defines the
// interface it needs, and the adapter satisfies it using whatever
// backend is available (SQLite today, maybe Postgres later).
//
// # How to use
//
//	import (
//	    "github.com/.../internal/adapter"
//	    "github.com/.../internal/crawl"
//	    "github.com/.../internal/storage"
//	)
//
//	db, _ := storage.Open("site-lens.db")
//	store := adapter.NewCrawlStore(db)
//	orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{
//	    Store: store,  // ← adapter satisfies crawl.Store
//	    // ... other fields
//	})
package adapter

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Saved-page JSON field names are duplicated here as adapter-local error
// labels. The storage package owns the actual SQLite columns; the adapter only
// needs stable names for field-specific marshal failures before values cross the
// storage boundary.
const (
	savedPageJSONFieldMetaTags       = "meta_tags_json"
	savedPageJSONFieldOGTags         = "og_tags_json"
	savedPageJSONFieldTwitterTags    = "twitter_tags_json"
	savedPageJSONFieldJSONLD         = "json_ld_json"
	savedPageJSONFieldAnalytics      = "analytics_json"
	savedPageJSONFieldImages         = "images_json"
	savedPageJSONFieldHreflang       = "hreflang_json"
	savedPageJSONFieldContentSignals = "content_signals_json"
	savedPageJSONFieldAccessibility  = "accessibility_json"
)

// CrawlStore implements crawl.Store backed by a *storage.DB.
//
// Each method translates between the crawl package's record types
// and the storage package's equivalent types. The mapping is
// straightforward (same fields, different package) but the adapter
// exists to keep the packages decoupled.
type CrawlStore struct {
	db *storage.DB
}

// NewCrawlStore wraps a storage.DB as a crawl.Store.
func NewCrawlStore(db *storage.DB) *CrawlStore {
	return &CrawlStore{db: db}
}

func (s *CrawlStore) PauseRun(_ context.Context, runID int64, cp seo.CrawlCheckpoint, m seo.RunMetrics, coverage seo.CrawlCoverage) error {
	return s.db.PauseRun(runID, cp, m, coverage)
}

func (s *CrawlStore) ResumeRun(_ context.Context, runID int64, cp seo.CrawlCheckpoint) error {
	return s.db.ResumeRun(runID, cp)
}

// SaveAttempt records a URL fetch attempt via storage.InsertAttempts.
//
// Field mapping:
//
//	crawl.AttemptRecord → storage.URLAttempt
//	(same fields, different package)
//
// The orchestrator calls this once per URL, regardless of outcome.
// storage.InsertAttempts does a batch insert; we wrap the single record
// in a one-element slice.
func (s *CrawlStore) SaveAttempt(ctx context.Context, a crawl.AttemptRecord) error {
	return s.db.InsertAttempts([]storage.URLAttempt{{
		RunID:             a.RunID,
		FinalURL:          a.FinalURL,
		Hops:              a.Hops,
		RawURL:            a.RawURL,
		NormalizedURL:     a.NormalizedURL,
		AttemptNumber:     a.AttemptNumber,
		StatusCode:        a.StatusCode,
		ContentType:       a.ContentType,
		ContentLength:     a.ContentLength,
		ErrorType:         a.ErrorType,
		ErrorMessage:      a.ErrorMessage,
		ResponseTimeMs:    a.ResponseTimeMs,
		RobotsAllowed:     a.RobotsAllowed,
		RedirectChainJSON: a.RedirectChainJSON,
	}})
}

// SaveLinks records source→target edges via storage.InsertLinks.
//
// The adapter is the only place that knows both crawl.LinkRecord and
// storage.Link. Keeping this mapping here preserves the import boundary:
// internal/crawl never imports internal/storage.
func (s *CrawlStore) SaveLinks(ctx context.Context, links []crawl.LinkRecord) error {
	if len(links) == 0 {
		return nil
	}
	storageLinks := make([]storage.Link, 0, len(links))
	for _, link := range links {
		storageLinks = append(storageLinks, storage.Link{
			RunID:        link.RunID,
			SourceURL:    link.SourceURL,
			TargetURL:    link.TargetURL,
			AnchorText:   normalize.Redact(link.AnchorText),
			IsInternal:   link.IsInternal,
			TargetDomain: link.TargetDomain,
			Placement:    string(link.Placement),
		})
	}
	_, err := s.db.InsertLinks(storageLinks)
	return err
}

// SavePage records a successful page via storage.InsertPages.
//
// Field mapping:
//
//	crawl.PageRecord → storage.SavedPage
//	(same fields, different package)
//
// Returns true if a new row was inserted, false if skipped due to
// the UNIQUE(run_id, normalized_url) constraint.
//
// The "inserted" return value is critical: the orchestrator uses it
// to decide whether to increment the savedPages counter. If the page
// was a duplicate, we don't double-count it.
func (s *CrawlStore) SavePage(ctx context.Context, p crawl.PageRecord) (bool, error) {
	// URL-bearing payloads may include temporary access parameters.
	for i := range p.Images {
		p.Images[i].URL = normalize.RedactURL(p.Images[i].URL)
	}
	for i := range p.JSONLD {
		p.JSONLD[i].Raw = normalize.Redact(p.JSONLD[i].Raw)
	}
	for i := range p.Hreflang {
		p.Hreflang[i].URL = normalize.RedactURL(p.Hreflang[i].URL)
	}
	for i := range p.Accessibility.UnlabelledLinkExamples {
		p.Accessibility.UnlabelledLinkExamples[i] = normalize.RedactURL(p.Accessibility.UnlabelledLinkExamples[i])
	}
	// Rich extraction payloads stay typed until this adapter boundary:
	//
	//	seo.PageExtraction typed fields ─▶ crawl.PageRecord ─▶ JSON TEXT for SQLite
	//
	// Do the JSON work before calling storage.InsertPages so marshal failures are
	// reported with a specific saved_pages field name and no partial page row is
	// attempted.
	metaTagsJSON, err := jsonPayloadString(savedPageJSONFieldMetaTags, p.MetaTags)
	if err != nil {
		return false, err
	}
	ogTagsJSON, err := jsonPayloadString(savedPageJSONFieldOGTags, p.OGTags)
	if err != nil {
		return false, err
	}
	twitterTagsJSON, err := jsonPayloadString(savedPageJSONFieldTwitterTags, p.TwitterTags)
	if err != nil {
		return false, err
	}
	jsonLDJSON, err := jsonPayloadString(savedPageJSONFieldJSONLD, p.JSONLD)
	if err != nil {
		return false, err
	}
	analyticsJSON, err := jsonPayloadString(savedPageJSONFieldAnalytics, p.Analytics)
	if err != nil {
		return false, err
	}
	imagesJSON, err := jsonPayloadString(savedPageJSONFieldImages, p.Images)
	if err != nil {
		return false, err
	}
	hreflangJSON, err := jsonPayloadString(savedPageJSONFieldHreflang, p.Hreflang)
	if err != nil {
		return false, err
	}
	contentSignalsJSON, err := jsonPayloadString(savedPageJSONFieldContentSignals, p.ContentSignals)
	if err != nil {
		return false, err
	}
	accessibilityJSON, err := jsonPayloadString(savedPageJSONFieldAccessibility, p.Accessibility)
	if err != nil {
		return false, err
	}

	inserted, err := s.db.InsertPages([]storage.SavedPage{{
		Passages:           p.Passages,
		Indexing:           &p.Indexing,
		RunID:              p.RunID,
		RawURL:             p.RawURL,
		NormalizedURL:      p.NormalizedURL,
		CanonicalURL:       p.CanonicalURL,
		StatusCode:         p.StatusCode,
		ContentType:        p.ContentType,
		ContentLength:      p.ContentLength,
		Title:              p.Title,
		MetaDescription:    p.MetaDescription,
		H1:                 p.H1,
		H1Count:            p.H1Count,
		H2:                 p.H2,
		H3:                 p.H3,
		WordCount:          p.WordCount,
		Lang:               p.Lang,
		Charset:            p.Charset,
		Viewport:           p.Viewport,
		RobotsMeta:         p.RobotsMeta,
		MetaTagsJSON:       metaTagsJSON,
		OGTagsJSON:         ogTagsJSON,
		TwitterTagsJSON:    twitterTagsJSON,
		JSONLDJSON:         jsonLDJSON,
		AnalyticsJSON:      analyticsJSON,
		ImagesJSON:         imagesJSON,
		HreflangJSON:       hreflangJSON,
		ContentSignalsJSON: contentSignalsJSON,
		AccessibilityJSON:  accessibilityJSON,
		InternalLinksCount: p.InternalLinksCount,
		ExternalLinksCount: p.ExternalLinksCount,
		TextHash:           p.TextHash,
		MainText:           p.MainText,
		MainTextTruncated:  p.MainTextTruncated,
		Depth:              p.Depth,
		IsInternal:         p.IsInternal,
		ResponseTimeMs:     p.ResponseTimeMs,
	}})
	return inserted > 0, err
}

// jsonPayloadString serializes typed extraction payloads at the storage
// boundary. Empty slices/maps become SQL NULL through storage.nullStr so
// optional JSON fields stay compact.
//
// First principle: JSON is only the wire format into SQLite. Callers should pass
// typed Go values, and if encoding ever fails the error should name the payload
// field a future maintainer needs to inspect.
func jsonPayloadString[T any](fieldName string, value T) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal %s: %w", fieldName, err)
	}
	encoded := string(data)
	switch encoded {
	case "null", "{}", "[]":
		return "", nil
	default:
		return encoded, nil
	}
}

// UpdateMetrics updates run counters via storage.UpdateRunMetrics.
//
// This is a direct pass-through — the parameter lists match exactly.
// The storage layer does a single atomic UPDATE to avoid inconsistent
// counter states.
func (s *CrawlStore) UpdateMetrics(ctx context.Context, runID int64,
	discovered, scheduled, attempted, savedPages, failedAttempts, depthReached int,
	checkpointJSON string) error {
	return s.db.UpdateRunMetrics(runID, discovered, scheduled, attempted,
		savedPages, failedAttempts, depthReached, checkpointJSON)
}

// TransitionRun performs an atomic run state transition.
//
// The storage layer enforces valid transitions with WHERE state = ?
// to prevent races. The returned *Run is discarded because the
// orchestrator only cares whether the transition succeeded.
func (s *CrawlStore) TransitionRun(ctx context.Context, runID int64, from, to string) error {
	_, err := s.db.TransitionRun(runID, from, to)
	return err
}

func (s *CrawlStore) SaveCoverage(_ context.Context, runID int64, c seo.CrawlCoverage) error {
	return s.db.SaveCoverage(runID, c)
}

func (s *CrawlStore) SaveRender(_ context.Context, runID int64, observation seo.RenderObservation) error {
	return s.db.SaveRender(runID, observation)
}
