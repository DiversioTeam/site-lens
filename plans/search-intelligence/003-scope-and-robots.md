# 003 · Enforce origin and request boundaries

## Goal

Use a single bounded request policy across page and auxiliary fetches.

## Dependencies

None

## Scope

- Includes `internal/crawl`, `internal/config`, `cmd/site-lens`.
- Excludes provider simulation and authenticated crawling.

## Checklist

- [x] Define allowed schemes, origins and destinations. Make private previews explicit and narrow. Apply validation at connection and redirect time with local test transports.
- [x] Apply scope and total byte, time, request and per-origin limits to redirects, robots, sitemaps, nested entries and optional files. Check Site Lens permissions for non-robots resources.
- [x] Model robots states, freshness, encoding and matching under RFC 9309. On unreachable policy with no usable cache, defer page requests. Handle 429 with bounded delay and cancellation.
- [x] Store redacted policy evidence and reason codes. Replace existing fail-open expectations and document behavior changes.

## Tests

- [x] Run `go test -race ./internal/crawl ./internal/config ./cmd/site-lens`.
- [x] Use instrumented synthetic transports for a missing file, 503, 429, timeout, expired cache, wildcard tie and an out-of-scope sitemap member and redirect.

## Completion Criteria

- [x] Every request passes through policy. The blocked destinations receive zero requests. No unavailable robots response is recorded as confirmed permission.
