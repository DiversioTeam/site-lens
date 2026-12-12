# 014 · Validate entities and offers against visible facts

## Goal

Identify unsupported or conflicting structured facts while preserving valid multi-entity pages.

## Dependencies

[005](005-effective-indexing.md), [010](010-question-benchmark.md)

## Scope

- Includes `internal/extract`, `internal/storage`, `internal/adapter`.
- Excludes promising rich results or forcing markup on every template.

## Checklist

- [x] Require a typed node at the document or graph level for JSON-LD coverage. Keep invalid JSON diagnostics independent of type detection.
- [x] Parse JSON-LD graph, arrays, references and type lists using pinned local contexts. Preserve malformed blocks. Plan Microdata and RDFa adapters with separate coverage flags.
- [x] Build profile requirements for organization, article, breadcrumbs, offer and course pages. Distinguish vocabulary validity, provider eligibility and owner policy.
- [x] Compare names, identifiers, dates, currencies, prices, units, availability and qualifiers to visible evidence. Permit legitimate repeated or related nodes and cross-language variants.

## Tests

- [x] Run `go test -race ./internal/extract ./internal/storage ./internal/adapter`.
- [x] Use empty JSON, one malformed plus one valid script, linked graph nodes, different billing periods, visible and hidden prices and a multi-author article.

## Completion Criteria

- [x] Empty JSON no longer earns entity coverage. Every flagged disagreement links both sources and shows any uncertain interpretation.

## Verification record

[Entity review guide](../../docs/entities.md) · Stored and re-evaluated reports retain visible evidence and owner checks. Missing passages cannot establish conflicts. Microdata and RDFa remain presence-only.
