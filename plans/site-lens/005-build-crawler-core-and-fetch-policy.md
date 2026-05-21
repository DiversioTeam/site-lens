# 005 - Build crawler core and fetch policy

## Goal

Build a crawl engine in Go with deterministic scheduling, clear fetch-policy semantics, scalable duplication handling, and durable resume behavior.

## Dependencies

- Requires: 001, 003, 004
- Blocks: 006, 008, 009, 010, 011, 012, 013

## Scope

**In scope:**
- Scheduler / queue
- URL normalization
- Sitemap discovery
- Robots allow/disallow and crawl-delay
- Adaptive backoff
- Filter DSL
- Resume/recovery model
- Link/source graph capture

**Out of scope:**
- Full browser rendering
- Distributed crawling cluster

## Checklist

- [ ] Implement normalized URL scheduling with clear rules for fragments, double slashes, uppercase paths, and query handling.
- [x] Dedupe sitemap seeds and discovered links before scheduling.
- [x] Implement robots rules including both can_fetch semantics and explicit crawl-delay support.
- [x] Define one consistent filter DSL for include/exclude crawl rules and issue suppression.
- [ ] Add adaptive backoff for 429, 5xx, and transient connection failures.
- [ ] Preserve source-page relationships and internal/external classification even when targets fail.
- [ ] Preserve enough link-occurrence detail to distinguish repeated body links, nav/footer links, and image links when needed.
- [ ] Make any crawl-time sampling/capping rules explicit (for example image validation caps) and record when limits were applied.
- [ ] Replace naive O(n²) duplication detection with a scalable strategy using hashes, fingerprints, or candidate sets.
- [ ] Implement durable resume/recovery semantics with explicit queue state and depth restoration.

## Tests

- [ ] Run unit tests for URL normalization edge cases.
- [x] Run filter-DSL tests for paths, queries, globs, and explicit regex support if regex is allowed.
- [x] Run robots tests for allow/disallow, missing robots, and crawl-delay handling.
- [ ] Run backoff tests simulating 429 and 5xx behavior.
- [x] Run recovery tests proving queue state can be resumed without guessed depths.
- [ ] Run crawl-cap tests that prove sampling/capping behavior is visible rather than silently hiding work.

## Completion Criteria

- [x] The crawler honors both robots permissions and pacing.
- [ ] The crawler records enough state to explain exactly what happened for every attempt.
- [ ] Resume behavior is trustworthy enough for operational use.
- [ ] Any crawl-time caps or sampled checks are explicit and inspectable.
- [ ] The crawl engine provides the right raw material for later issue, AI, and local modules.

## Design Decisions (from scaffold review)

- **Raw + normalized URL in queue:** The queue stores both `raw_url` (original URL for the HTTP fetcher) and `norm_url` (normalized form for dedup key). This fixes a scaffold bug where only the normalized URL was stored, leaving the fetcher with no original URL to request.

- **discovered vs scheduled tracking:** The scheduler now distinguishes `totalDiscovered` (all unique URLs submitted, before filter) from `seen`/`scheduled` (URLs that passed filter + dedup). Both are persisted to the `runs` table as separate counters.

- **Max URL enforcement location:** `RuntimeConfig.MaxURLs` is checked at the crawl orchestrator level (which counts `attempted`), not in the scheduler. The scheduler may discover more URLs than the cap allows; the orchestrator decides when to stop fetching.

- **Adaptive backoff location:** Backoff logic lives in the HTTP fetcher, not the scheduler. The scheduler only checks robots crawl-delay. The fetcher handles 429/5xx retry-with-backoff independently.

- **Robots.txt cache implemented:** `robotsCache` fetches and parses `/robots.txt` per origin, caches rules for 24 hours by default, fails open for missing/unavailable robots files, applies user-agent-specific allow/disallow precedence, and enforces crawl-delay pacing. See `docs/crawler-robots.md` for the first-principles walkthrough, examples, and verification commands.

- **Sitemap discovery implemented:** `Scheduler.AddSitemap(url)` fetches sitemap XML, handles both `<urlset>` and nested `<sitemapindex>` files, dedupes sitemap indexes to avoid loops, and feeds page URLs through `AddSeed(loc, 0)` so normalization, filters, and queue dedupe all apply. `site-lens crawl run --sitemap <url>[,<url>...] <site>` wires this into the CLI. See `docs/crawler-sitemaps.md` for the first-principles walkthrough and limitations.

- **Sitemap depth semantics:** URLs discovered via sitemap are seeded at `depth=0` (they are explicitly listed, not recursively discovered). The depth field represents crawl-tree distance from the start URL, not sitemap-tree distance.

- **filterMatch implemented:** The scheduler now extracts path, query, and domain from the raw URL, falls back to the normalized URL only when raw parsing is incomplete, and calls `filter.CompiledSet.Match()`. Filtered URLs count as discovered but are not scheduled, fetched, checked against robots.txt, or recorded as attempts. See `docs/crawler-filtering.md` for the first-principles walkthrough and examples.

- **Scheduler metrics/resume documented:** Scheduler metadata now tracks unique raw discoveries separately from normalized scheduled URLs and protects shared maps/counters with a mutex. See `docs/crawler-scheduler.md` for diagrams, lock ownership, resume-state shape, and verification commands.

- **Queue dedup keyed by normalized URL:** The queue's dedup index uses normalized URLs. This means `http://example.com` and `http://www.example.com` are treated as the same URL. User-facing filter patterns should match against the raw URL's components.

## Notes

- This task should fix the biggest operational weaknesses found in the current Python crawler rather than merely reimplementing them in Go.
- One example from the current code: broken-image validation silently caps checks per page, which is acceptable only if the new product makes such limits visible and intentional.
