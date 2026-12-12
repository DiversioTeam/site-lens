# 004 · Preserve URL identity, headers and redirect hops

## Goal

Keep distinct requests distinct and explain every terminal response from recorded evidence.

## Dependencies

[003](003-scope-and-robots.md)

## Scope

- Includes `internal/normalize`, `internal/crawl`, `internal/storage`, `internal/adapter`.
- Excludes attributing a canonical selection to a search provider.

## Checklist

- [x] Define versioned raw, resolved, request, final and comparison fields. Preserve meaningful www, repeated slashes, encoded separators, signed query order and repeated parameters. Keep sensitive query values out of exports.
- [x] Record every hop and retry with parent ID, status, location, selected response headers, elapsed time, MIME type, truncation and termination. Honor follow-redirect settings and avoid persisting credentials.
- [x] Keep one logical attempt summary, attach final HTML to the effective destination and preserve inbound requested edges. Resolve relative links using the correct document base.
- [x] Backfill old records as unknown where evidence is unavailable. Connect redirect counts and source-link rules to stored hops.

## Tests

- [x] Run `go test -race ./internal/normalize ./internal/crawl ./internal/storage ./internal/adapter ./internal/report`.
- [x] Replay 301 → 200, multi-hop, loop, no-follow, transient retry, cross-origin stop, PDF, same host aliases and distinct query fixtures.

## Completion Criteria

- [x] The baseline shows one redirected request and the correct final destination. Old reports retain their original URL identity version.
