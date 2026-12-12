# 020 · Publish tested site and regional profiles

## Goal

Let maintainers add site-specific expectations through data and fixtures.

## Dependencies

[008](008-release-contract.md), [012](012-international-sites.md), [014](014-entity-validation.md), [015](015-field-and-accessibility.md), [017](017-graph-and-content.md)

## Scope

- Includes profile schema, synthetic corpora and examples.
- Excludes executing third-party plugin code or embedding a private site.

## Checklist

- [x] Version a declarative schema for templates, applicable checks, intent, approved variants, expected evidence, locales and exceptions. Reject unknown directives and remote code.
- [x] Ship reference profiles for commerce variants, publishing and paywalls, documentation, local branches, marketplace listings, public service pages and site moves.
- [x] Add a separate local module for listing exports and engine-specific packs with reviewed sources, effective dates and sunset tests.

## Tests

- [x] Run `go test -race ./internal/config ./internal/extract ./internal/report ./cmd/site-lens`.
- [x] Validate one positive and one negative fixture per profile including a legitimate exception. Have a new contributor add a profile without changing Go.

## Completion Criteria

- [x] The bundled profiles are reproducible offline. Conflicting or unsupported settings report clear errors before a crawl.

## Local verification

All eight [profile files](../../profiles/) passed Draft 2020-12 schema
validation and 24 automatically discovered extraction and replay cases.
The subscriptions example was added as a separate data-only contribution
after the evaluator was built. This rehearses the contributor path without
a Go edit. A first-time external contributor has not participated yet.
The [branch review](../../docs/listings.md) has dated Google and Apple
interpretations, coverage limits and sunset tests. The files remain local
pending the publication decisions in 011.
