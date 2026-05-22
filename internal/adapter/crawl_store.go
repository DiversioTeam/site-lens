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

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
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
			AnchorText:   link.AnchorText,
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
	inserted, err := s.db.InsertPages([]storage.SavedPage{{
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
		H2:                 p.H2,
		H3:                 p.H3,
		WordCount:          p.WordCount,
		Lang:               p.Lang,
		Charset:            p.Charset,
		Viewport:           p.Viewport,
		RobotsMeta:         p.RobotsMeta,
		MetaTagsJSON:       jsonString(p.MetaTags),
		OGTagsJSON:         jsonString(p.OGTags),
		TwitterTagsJSON:    jsonString(p.TwitterTags),
		JSONLDJSON:         jsonString(p.JSONLD),
		AnalyticsJSON:      jsonString(p.Analytics),
		ImagesJSON:         jsonString(p.Images),
		HreflangJSON:       jsonString(p.Hreflang),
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

// jsonString serializes typed extraction payloads at the storage boundary.
// Empty slices/maps become SQL NULL through storage.nullStr so optional JSON
// fields stay compact.
func jsonString[T any](value T) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	encoded := string(data)
	switch encoded {
	case "null", "{}", "[]":
		return ""
	default:
		return encoded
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
