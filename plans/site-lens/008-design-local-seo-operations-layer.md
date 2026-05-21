# 008 - Design local SEO operations layer

## Goal

Design a modular local SEO subsystem that captures the most relevant BrightLocal-style capabilities without contaminating the core technical crawl architecture.

## Dependencies

- Requires: 001, 003, 004, 005
- Blocks: 010, 011, 013

## Scope

**In scope:**
- Location/business entity model
- Rank observation model
- Listings/citations/reviews/profile snapshot concepts
- Report/UI integration boundaries
- Phased rollout recommendations

**Out of scope:**
- Full BrightLocal parity in v1
- Citation fulfillment operations
- Large-scale review campaign tooling

## Checklist

- [ ] Break BrightLocal-style capabilities into modules: rankings, locations, listings, citations, reviews, profile snapshots, and service-style workflows.
- [ ] Define the core local data model: organization, brand, business location, keyword set, rank observation, listing source, review source, and citation status.
- [ ] Decide which local modules are plausible early additions versus later-stage expansion.
- [ ] Define a minimum local-SEO phase that fits this product realistically.
- [ ] Define which modules require third-party APIs, browser automation, or manual import.
- [ ] Define where local modules may reuse the AI/GEO layer (for example BAML-backed summaries) without making LLM calls mandatory.
- [ ] Ensure local-SEO reports can coexist with technical-audit and AI/GEO reports without turning every project into a local-only workflow.

## Tests

- [ ] Validate that the proposed local schema can support multiple locations per project.
- [ ] Validate that local rank/profile data can be added without overloading crawl-page tables.
- [ ] Walk through a non-local project and verify the local modules remain optional.

## Completion Criteria

- [ ] The architecture has a credible path toward selected BrightLocal-like features.
- [ ] The local SEO subsystem is modular and optional.
- [ ] The core crawler product remains clean even if local modules are deferred.

## Notes

- BrightLocal is useful as a modular long-term reference, not a literal v1 target.
