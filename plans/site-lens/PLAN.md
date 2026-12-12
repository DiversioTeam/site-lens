# Site Lens - Master Plan

For the December 2026 audit and proposed work through 2028, see the
[product review](../../docs/search-intelligence-review.md) and
[search intelligence plan](../search-intelligence/PLAN.md).

## Purpose

- Build **Site Lens**: a Go-based website/search visibility intelligence tool with a **CLI-first core** and a **non-technical admin interface**.
- Keep the naming explicit everywhere: product **Site Lens**, repository/module `site-lens`, CLI binary `site-lens`, crawler User-Agent token `SiteLens`.
- Combine the strongest ideas from **LibreCrawl** (technical crawling, run history, comparisons, report packaging), **python-seo-analyzer** (AI/GEO analysis concepts), and **BrightLocal** (modular local SEO operations).
- Fix the architectural and data-quality issues uncovered in the current Python codebase before they are carried forward into a new product.
- Produce a product that can serve three user types: technical operators, non-technical admins/reviewers, and stakeholders consuming packaged reports.

## How to Use

1. Work tasks in dependency order unless a task explicitly says it can proceed independently.
2. Treat this file as the index only; detailed execution steps live in the numbered task files.
3. Keep locked decisions intact unless there is a deliberate architecture review that changes them.
4. Update checkboxes in both the task file and this index as work is completed.

## Implementation Status

- [x] 003 - Repository scaffolded: Go module, directory tree, AGENTS.md, package boundaries
- [x] 004 - Storage schema defined: 10 tables, UNIQUE constraints, explicit run states
- [x] 005 - Crawler scheduler scaffolded: queue, robots cache, resume state, discovered vs scheduled
- [x] URL normalization implemented with tests (11 cases)
- [x] Filter DSL implemented with tests (17 cases, glob/regex, include/exclude, negated overrides)
- [x] Config system with defaults, JSON load/save
- [x] CLI entry point (8 commands stubbed)
- [ ] 004/005 design decisions documented from scaffold review (see individual plan files)

## Open Questions (from scaffold review)

- h2/h3: single TEXT or JSON arrays? LibreCrawl uses arrays. Migration needed before 006.
- Link occurrences: current dedup on (source, target, placement) loses anchor text variants for repeated links. Deferred.
- AI cross-run analysis: ai_jobs.run_id is NOT NULL; cross-run AI requires separate mechanism. Deferred.
- Session/tracking param stripping: normalize function docstring notes this as TODO, not yet implemented.
- AcceptLanguage: added to RuntimeConfig after initial scaffold missed it.
- AttemptStatus/ErrorType: consolidated to single AttemptStatus type with IsNetworkError/IsHTTPError helpers.

## Decisions (Locked)

- The product name is **Site Lens**.
- Repository/module path: `github.com/DiversioTeam/site-lens`.
- CLI binary and examples use `site-lens`.
- Local config/data defaults use `~/.site-lens` and `site-lens.db`.
- Crawler User-Agent token uses `SiteLens/1.0 (Site Lens)` so robots.txt can target `User-agent: SiteLens`.
- The new implementation target is **Go**.
- The product must support both **CLI usage** and a **web admin interface**.
- CLI and admin UI must use the **same service layer**.
- The CLI must not require a running web server for normal local use.
- Persistence is **SQLite-first**; Postgres may be added later.
- Reports live under **project-local dated directories** with a stable `current` pointer.
- The system must distinguish **URL attempts**, **saved pages**, and **error-only attempts**.
- URL normalization rules, run metrics, and comparison semantics must be explicit and versioned.
- AI/GEO analysis must be **provider-agnostic**, **asynchronous**, and built with **BoundaryML / BAML**.
- Prompt functions, schemas, retries, and fallback behavior must be versioned and traceable.
- BrightLocal-style local SEO features must be implemented as a **modular subsystem**, not stuffed into the core crawler.
- JavaScript rendering is **optional in v1** and may use a sidecar/worker model instead of a pure-Go browser stack.
- Reports must clearly separate **confirmed crawl facts**, **system-detected issues**, and **AI-generated interpretation/recommendations**.

## Task Index

- [ ] 001 - Define product scope and success criteria (`001-define-product-scope-and-success-criteria.md`)
- [x] 002 - Define design language, UX system, and information architecture (`002-define-design-language-ux-system-and-information-architecture.md`)
- [ ] 003 - Design repository structure, runtime boundaries, and build tooling (`003-design-repository-structure-runtime-boundaries-and-build-tooling.md`)
- [ ] 004 - Design storage model and run invariants (`004-design-storage-model-and-run-invariants.md`)
- [ ] 005 - Build crawler core and fetch policy (`005-build-crawler-core-and-fetch-policy.md`)
- [ ] 006 - Build extraction, issue rules, and content-signal pipeline (`006-build-extraction-issue-rules-and-content-signal-pipeline.md`)
- [ ] 007 - Build AI/GEO analysis layer with BoundaryML/BAML (`007-build-ai-geo-analysis-layer-with-boundaryml-baml.md`)
- [ ] 008 - Design local SEO operations layer (`008-design-local-seo-operations-layer.md`)
- [ ] 009 - Build CLI UX and automation workflows (`009-build-cli-ux-and-automation-workflows.md`)
- [ ] 010 - Build admin interface, scheduling, and job orchestration (`010-build-admin-interface-scheduling-and-job-orchestration.md`)
- [ ] 011 - Build report generation, packaging, and publishing pipeline (`011-build-report-generation-packaging-and-publishing-pipeline.md`)
- [ ] 012 - Decide JavaScript rendering strategy and optional sidecars (`012-decide-javascript-rendering-strategy-and-optional-sidecars.md`)
- [ ] 013 - Plan migration, observability, security, and rollout (`013-plan-migration-observability-security-and-rollout.md`)

## Completion

- [ ] All tasks in the index are checked.
- [ ] A developer can initialize a project, run a crawl, compare runs, and generate report packages from the CLI.
- [ ] A non-technical user can run, monitor, compare, and review crawls from the admin interface.
- [ ] Project-local dated reports and `current` pointers are reproducible from stored run data.
- [ ] AI/GEO analysis is integrated through BAML without blocking normal crawl workflows or locking the system to one model provider.
- [ ] The architecture supports a clean future path for local SEO modules without entangling them with the core technical crawler.
- [ ] Installation, testing, packaging, and rollout are documented well enough for the new GitHub project to be bootstrapped confidently.
