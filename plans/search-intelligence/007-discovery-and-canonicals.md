# 007 · Audit sitemaps, preferred pages and migrations

## Goal

Account for every intended route and expose conflicts between discovery sources and actual destinations.

## Dependencies

[004](004-response-history.md), [005](005-effective-indexing.md)

## Scope

- Includes `internal/crawl`, `internal/adapter`, `internal/report`.
- Excludes submitting URLs to external services.

## Checklist

- [x] Import an owner-supplied inventory with route family, priority, intended visibility, locale, preferred path, allowed aliases and optional migration target.
- [x] Discover declared sitemaps, stream XML and gzip within documented limits, preserve file and entry provenance, validate lastmod and retain alternate references. Flag partial manifests.
- [x] Join sitemap, feed, internal links and intended inventory against attempt, directive and canonical evidence. Detect redirecting, excluded, duplicate, broken, conflicting and missing preferred destinations.
- [x] Traverse canonical edges with cycle detection and bounded joins. Compare old routes against expected targets, including locale, PDFs and assets. Label untested or external targets unknown.

## Tests

- [x] Run `go test -race ./internal/crawl ./internal/adapter ./internal/report`.
- [x] Test duplicate membership, a gzip index, a missing target, an intentional cross-domain canonical, a reciprocal canonical loop and a moved asset.

## Completion Criteria

- [x] All fixture inventory rows have one explained disposition. A nonpreferred 200 in a sitemap is distinguishable from a valid intentional alias outside it.
