# 006 - Build extraction, issue rules, and content-signal pipeline

## Goal

Create a clean extraction and issue-analysis subsystem that powers technical SEO findings, content analysis, duplicate detection, and later AI enrichment.

## Dependencies

- Requires: 004, 005
- Blocks: 007, 009, 010, 011

## Scope

**In scope:**
- Metadata extraction
- Headings / links / images / analytics / schema extraction
- Technical issue rules
- Content-signal extraction (hashes, n-grams, text payloads)
- Versioned issue rules and severity logic

**Out of scope:**
- LLM-driven inference
- Full remediation automation

## Checklist

- [x] Define extraction outputs for titles, descriptions, headings, canonical, robots, lang, viewport, OG/Twitter, analytics markers, images, structured data, and links.
- [x] Define how main text extraction is stored for later AI analysis.
- [x] Define fallback behavior when main-text extraction fails or returns partial data; downstream AI and issue logic must not assume extracted text always exists.
- [x] Add typed JSON storage validation for rich extraction payloads before admin/report code depends on those shapes.
- [x] Add content hashes and lightweight deterministic signals such as n-grams or topic inputs inspired by python-seo-analyzer.
- [x] Build a versioned issue-rule engine with explicit severities, categories, eligibility rules, and preconditions.
- [x] Define how broken-image detection, link issues, and any remaining canonical helpers are produced without hidden side effects.
- [x] Ensure issue rules explicitly restrict which page/result types they apply to (for example, HTML pages only, successful pages only, or canonical candidates only).
- [x] Define duplication heuristics that combine extracted signals without relying on shallow O(n²) string similarity across the whole corpus.

## Tests

- [x] Validate extraction on representative HTML pages with expected metadata and structured data.
- [x] Validate main-text extraction failure cases and ensure downstream analysis degrades gracefully.
- [ ] Validate issue rules on known problem pages from a real-world crawl package.
- [x] Validate issue eligibility so non-HTML pages and known failure pages are not incorrectly passed through rules meant for successful HTML pages.
- [x] Validate backward-compatible image payload decoding so older local DB rows without `has_alt` still load and deterministic rules fail closed instead of over-reporting.
- [x] Add representative HTML fixtures for metadata, noindex, canonical safety, missing-title, and base-link extraction cases.
- [x] Validate that content hashes and deterministic signals can be reused by later AI analysis without re-fetching pages.

## Completion Criteria

- [x] The extraction layer is reusable and side-effect-light.
- [x] Issue detection is rule-versioned, explainable, and explicit about eligibility.
- [x] Content signals needed for AI/GEO analysis are available even when no LLM provider is configured.

## Implementation Progress

- [x] Initial extractor added in `internal/extract` using an HTML5 parser.
- [x] Successful HTML fetches now flow through a crawl-level `PageExtractor` interface so `internal/crawl` still does not import `internal/extract`.
- [x] Persisted initial metadata/content fields through `crawl.PageRecord`, `adapter.CrawlStore`, and `storage.SavedPage`: title, meta description, h1, capped h2/h3 JSON arrays, canonical URL, robots meta, lang, charset, viewport, word count, text hash, main text, and truncation flag.
- [x] `h2` and `h3` storage now round-trips typed JSON arrays while retaining existing column names.
- [x] Initial tests cover metadata extraction, malformed HTML tolerance, main-text truncation, crawl wiring, and h2/h3 JSON round-trip.
- [x] Link extraction now resolves HTTP(S) links, classifies internal/external, detects body/navigation/footer/image placement, records link counts on saved pages, persists source→target edges, and feeds discovered links back into the scheduler.
- [x] Extended extractor/storage wiring for typed meta tags, OG/Twitter tags, JSON-LD records, analytics markers, image references, and hreflang alternates. The adapter serializes these typed payloads only at the storage boundary.
- [x] Added `docs/extraction-pipeline.md` with first-principles flow diagrams, boundary rules, field mapping, depth semantics, issue-rule entry points, and verification commands.
- [x] Added `docs/extraction-issue-rules.md` with visual rule-flow diagrams, eligibility gates, current rule semantics, storage behavior, extension checklist, and verification commands.
- [ ] Remaining extraction surface: optional schema.org microdata/RDFa beyond JSON-LD, richer image/srcset metadata, and any additional issue-rule-specific fields discovered during rule implementation.
- [x] Added versioned issue-rule engine in `internal/extract/issues.go` with explicit eligibility, severities, categories, preconditions, metadata length rules, thin-content fallback behavior, canonical/metadata/noindex rules, duplicate title/meta-description grouping, and normalized content-fingerprint grouping without O(n²) similarity.
- [x] Added storage helpers for persisted `seo.DetectedIssue` rows, including replace-by-run/rule-version semantics for deterministic re-runs.
- [x] Added `adapter.IssueRunner`, automatic post-crawl deterministic issue refresh, and `site-lens crawl issues --run <id>` for rerunning/viewing issue summaries.
- [x] Moved large extractor HTML cases into reusable `testdata/html/` fixtures and added fixture-backed issue-rule coverage.
- [x] Added `storage.ExtractionPayloads()` and `ValidateExtractionJSON()` so `saved_pages` JSON columns decode into typed Go payloads (or raw JSON arrays for not-yet-modeled schema.org records) and `ListPages` rejects malformed or drifted shapes.
- [x] Added `docs/storage-json-payloads.md` to explain the typed JSON storage boundary, why the standard library is enough, error shapes, and how to add new JSON payload columns.
- [x] Added deterministic `content_signals_json` storage with a normalized token hash plus capped top-term/top-bigram payloads derived from visible text, validated through the same typed storage boundary.
- [x] Added `duplicate_content_normalized` issue detection using stored `content_signals_json.normalized_token_hash`, with text-signal/minimum-word preconditions and stable page-order output.
- [x] Added H1 counting through extraction/storage/adapter wiring plus the `multiple_h1` deterministic issue rule.
- [x] Added image-alt extraction/state tracking via `seo.ImageReference.HasAlt` so deterministic issue reruns can distinguish `alt=""` from a missing alt attribute without reparsing HTML; older payloads remain readable and fail closed.
- [x] Added Wave-1 metadata/social presence rules for stored page facts and typed social payloads:
  - `html_lang_missing`
  - `viewport_missing`
  - `charset_missing`
  - `og_title_missing`
  - `og_description_missing`
  - `og_image_missing`
  - `twitter_card_missing`
  with explicit adapter mapping into `extract.IssuePage` so rules evaluate stored facts instead of raw JSON strings.
- [x] Added a typed rule catalog with remediation guidance/evidence fields plus scoped rerun support for a specific rule, page, or rule+page.
- [x] Added conservative canonical comparison helpers for:
  - `canonical_points_to_different_url`
  - `canonical_host_differs`
  using shared normalization so host case, `www`, fragments, and query-order noise do not create false positives.
- [ ] Remaining issue-rule work: broken-image issue hydration, additional canonical comparison helpers beyond URL/host differences (for example path-only semantics if they can be explained safely), richer robots directive parsing, fixtures from known problem pages, and admin/report workflows that present stored issues.
- [x] Added Wave-2A deterministic link-health rules using adapter-hydrated target facts from stored links, attempts, and saved pages:
  - `broken_internal_link`
  - `internal_link_to_redirect`
  - `empty_anchor_text`
  - `internal_link_to_noncanonical_url`
  with fail-closed semantics for unknown targets and image-placement anchor text.
- [ ] Fresh-eyes follow-up: make the adapter's "latest target attempt" selection rule explicit in a named helper if/when URL-attempt semantics get more complex, so link-health rules do not silently depend on row-order assumptions.
- [ ] Fresh-eyes follow-up: keep `internal_link_to_noncanonical_url` documented as an exact-target check for now; redirect-final canonical reconciliation is a later refinement, not current behavior.
- [ ] Fresh-eyes follow-up: consider richer stored link accessibility facts before tightening `empty_anchor_text` beyond the current `placement=image` exclusion.
- [ ] Fresh-eyes follow-up: fix the `issuePagesFromRunData` source-page lookup to use stable indexes or a two-pass build instead of pointers to append-backed slice elements; otherwise Wave-2 link hydration can attach outbound-link facts to stale slice storage after reallocation.

## Notes

- This task should preserve the most useful deterministic analysis ideas from python-seo-analyzer while avoiding its looser page-local utility style.
- The current Python utilities expose a cautionary lesson: content extraction and page analysis should never assume every page yields valid extractable main text.
