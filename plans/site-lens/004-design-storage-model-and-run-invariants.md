# 004 - Design storage model and run invariants

## Goal

Design a storage model that keeps crawl counts, unique pages, failed attempts, links, AI jobs, and report packages accurate and reproducible.

## Dependencies

- Requires: 001, 003
- Blocks: 005, 006, 007, 008, 009, 010, 011, 013

## Scope

**In scope:**
- SQLite schema
- Attempts vs pages vs errors model
- URL normalization and uniqueness rules
- Link storage semantics
- AI job storage
- Local-SEO entity placeholders
- Report-package metadata

**Out of scope:**
- Final Postgres migration plan
- Query optimization for multi-tenant SaaS scale

## Checklist

- [ ] Split the current overloaded page model into explicit concepts: raw attempts, normalized/saved pages, and error-only attempts.
- [ ] Define a formal run-state model (`queued`, `running`, `paused`, `stopping`, `stopped`, `failed`, `completed`, etc.) so UI and CLI do not infer status from page counts alone.
- [ ] Define per-run uniqueness rules so one normalized page cannot be saved multiple times accidentally.
- [ ] Preserve raw URL, normalized URL, canonical target, and classification metadata even when fetches fail.
- [x] Define whether links are stored as unique source→target edges, per-occurrence events, or both.
      **Decision:** Links are stored as unique edges deduplicated by `(run_id, source_url, target_url, placement)`.
      This means repeated body links to the same target from the same source page are collapsed to one row,
      losing anchor-text variants for repeated links. Per-occurrence detail (e.g., position, distinct anchor text
      for same target) would require a separate `link_occurrences` table deferred to a later migration.
- [ ] Define post-crawl link-status hydration so reports do not depend on partially-filled statuses.
- [ ] Add typed storage rules so JSON/map/array fields cannot silently reload as the wrong shape.
- [ ] Define explicit metric semantics for `discovered`, `scheduled`, `attempted`, `saved_pages`, `failed_attempts`, `progress`, and `speed`, including resume behavior.
- [ ] Add AI job/result tables for BAML function versions, prompts, models, costs, and structured outputs.
- [ ] Add future local-SEO tables for locations, profile snapshots, listings, reviews, citations, keyword sets, and rank observations.
- [ ] Add report-package provenance metadata so every dated package can be traced to a specific run and ruleset version.

## Tests

- [ ] Use the May 15 vs May 20 crawl discrepancy as a design test and verify the schema can represent duplicate attempts, unique saved pages, and error-only attempts unambiguously.
- [ ] Verify the schema can answer “how many unique normalized pages were crawled?” without custom ad hoc logic.
- [ ] Verify the schema can represent paused/stopped/failed/completed runs without guessing from counters.
- [ ] Verify the schema can reload structured fields without type drift.
- [ ] Verify the schema can attach AI and local-SEO data without overloading page tables.

## Completion Criteria

- [ ] The model makes the old counter confusion impossible or at least explicit.
- [ ] The model supports deterministic run comparison and report regeneration.
- [ ] The schema is future-ready for BAML-backed AI and modular local SEO data.

## Design Decisions (from scaffold review)

- **h2/h3 storage:** LibreCrawl stores `h2` and `h3` as JSON arrays (up to 10 items each). The initial schema uses single TEXT fields for the first occurrence only. This limits duplicate-detection and content-signal quality. Decision: migrate `h2`/`h3` to JSON arrays before implementing extraction (task 006).

- **is_internal flag:** Added to `saved_pages`. The original LibreCrawl schema has this on crawled URLs; useful for filtering internal vs external pages in reports and comparisons.

- **AI job run scoping:** `ai_jobs.run_id` is NOT NULL, which means every AI analysis job is scoped to exactly one crawl run. Cross-run analysis (trends across multiple crawls) will need a separate mechanism deferred to a later migration.

- **Typed JSON storage:** Structured fields use TEXT columns with `_json` suffix. Actual type enforcement (preventing silent JSON drift on reload) happens in the Go storage layer, not at the SQLite schema level. The Go layer must validate shape on read/write.

- **Link dedup tradeoff:** Unique constraint on `(run_id, source_url, target_url, placement)` collapses repeated links to the same target with different anchor text from the same page section. Per-occurrence detail deferred to a `link_occurrences` table if needed.

- **discovered vs scheduled semantics:** `discovered` = count of all unique raw URLs submitted to the scheduler (before filtering). `scheduled` = count of URLs that passed filter + dedup. Both are tracked at the scheduler level and persisted to the `runs` table. This distinction was conflated in the initial implementation; fixed during scaffold review.

- **failed_at timestamp:** Added separate `failed_at` column to `runs` table. Originally `stopped_at` was reused for both stopped and failed states. Having distinct timestamps allows accurate reporting of when a run failed vs when it was intentionally stopped.

- **RuntimeConfig dedup:** Removed duplicate `RunConfig` from storage layer; storage now imports and uses `seo.RuntimeConfig` directly with JSON tags for serialization.

## Notes

- Current code/data issues that this task must eliminate: duplicate stored URLs, mismatched counters, partial link statuses, lossy failed-attempt classification, inconsistent JSON reloading, and ambiguous run-state / progress semantics.
