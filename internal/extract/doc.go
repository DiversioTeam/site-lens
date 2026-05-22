// Package extract turns HTML bytes into deterministic Site Lens facts.
//
// First principle: the fetcher gives us bytes, but reports need facts. This
// package owns the small, deterministic step in the middle:
//
//	HTML bytes ──parse──▶ metadata + content signals + links
//	stored page facts ──rules──▶ versioned deterministic issues
//
// The extractor and issue-rule engine are deliberately side-effect-free:
//
//   - no network requests
//   - no SQLite writes
//   - no scheduler calls
//   - no LLM inference
//
// That keeps extraction easy to test and safe to reuse. The crawl orchestrator
// decides what to persist and which extracted links should extend the crawl
// frontier; callers decide when to persist generated issues.
//
// Package boundaries matter here. internal/crawl defines the PageExtractor
// interface, and cmd/site-lens wires HTMLExtractor into the orchestrator. The
// crawl package does not import this package directly, so the crawl core stays
// decoupled from the concrete extraction implementation.
//
// See docs/extraction-pipeline.md for the end-to-end extraction flow and
// docs/extraction-issue-rules.md for the issue-rule eligibility/storage model.
package extract
