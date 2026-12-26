# Site Lens through 2028

**Product and engineering review · 11 December 2026 · baseline `fda8690` · v0.1.0**

[Implementation plan](../plans/search-intelligence/PLAN.md) · [Provider controls and measurement](search-and-ai-measurement.md) · [Reproduce the baseline](../plans/search-intelligence/baseline.md)

## The decision

Build a local, reproducible way to answer three questions for every important page.

1. **What changed?** Trace a missing landing page from its source link through redirects, robots, response headers, HTML, rendered content and sitemap.
2. **Who can use it, for what purpose?** Show search, answer grounding, user requests and training independently, evaluated against the publisher's intent. Identify any missing evidence.
3. **Did the fix work?** Recheck the same page and compare observed search appearances, citations, qualified visits and outcomes with comparable pages over time.

Make the first public experience a ten-minute local audit with a trustworthy diff. Keep a single static binary, no accounts, deterministic rules and offline reports. A team should also be able to audit an international catalog, reproduce a regression from a saved run, then use the same facts to review a content change or an AI citation. That continuity is the product advantage to test.

**First investment.** Fix evidence collection and comparison, then ship a release check for a list of priority URLs. In parallel start importing real generative search measurements. Defer broad model calls, a hosted scheduler and a large admin build until the evidence is reliable. A crawler can show a barrier. Only an observation from the relevant surface can show an appearance.

## What ships today

Counted via `site-lens crawl rules`, read the command, crawler, extractor, storage, adapter and report paths, compared the [original ranking](../plans/site-lens/007-ranked-top-100-site-rules-research.md) by exact code, and exercised the compiled binary against loopback fixtures. Product comparisons below use published feature descriptions. No competitor speed or accuracy benchmark was run.

| Catalog | SEO | Accessibility | AI/GEO | Content | Social | Mobile | Technical | Performance |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| 42 rules, `extraction-issues-v11` | 18 | 7 | 7 | 4 | 4 | 1 | 1 | 0 |

The counts describe the rule catalog. Separate code tracks HTTP errors and response times. **32 of the 100 prior rule names** are present and 10 shipped names fall outside that list. Related checks sometimes use different names. Exact matches can also hide gaps, as with redirects. Use the old ranking as a source of ideas.

Keep the existing separation of attempts and pages, rule metadata and version families, extraction payload validation, synthetic HTTP tests, read-only re-evaluation, SQLite migrations and offline bundles. These make it possible to fix semantics once and replay saved evidence without recrawling. Old snapshots lack some facts and will need explicit unknown states.

### What the tests exposed

All numbers in this table come from a synthetic origin. The content and policy stayed constant between the first two crawls. Only the URL budget changed.

| Observed in the CLI | Why it happens | Contract to require |
|---|---|---|
| A 404 appeared in `fixed_broken_urls` when the cap dropped from three URLs to one. Overall score rose **51 → 79**. | [Compare](../internal/report/builder.go) takes a set difference. Missing samples look resolved. | Mark untouched targets unobserved. Require a successful retest for a fix. Show overlap and reasons for loss. |
| A 204 with zero saved HTML pages scored **100 in all dimensions** in the default report. | [Scoring](../internal/report/builder.go) starts at 100, floors the denominator at one and subtracts penalties. | Return unavailable with denominator zero. Expose incomplete runs and minimum coverage independently. |
| The same one-page run scored **100 AI/GEO stored, 86 re-evaluated**. Two pages yielded 100 and 93. | [IssueRunner](../internal/adapter/issue_runner.go) persists page findings. [ReportLoader](../internal/adapter/report_loader.go) includes site checks on re-evaluation or fallback. Two site notices are divided by page count. | Persist or derive the same scoped set everywhere. Separate site policy from eligible page rates. |
| A policy disallowed OAI-SearchBot on `/guide`. The readiness command given that path said allowed. A 503 robots response also yielded allow. | [Readiness](../internal/crawl/ai_readiness.go) evaluates `/` for nine tokens, ignores fetch errors and defaults to allow. [Crawler](../internal/crawl/robots.go) also fails open. | Report the exact path, matched rule, origin, status and time. Unknown external policy on fetch failure. Pause the crawler on unreachable policy. |
| The report counted **zero noindex pages** with `X-Robots-Tag: noindex, nosnippet` and **zero redirects** through a 301 → 200. | [Fetcher](../internal/crawl/fetcher.go) keeps final status and URL, loses the intermediate responses and directives. [Orchestrator](../internal/crawl/orchestrator.go) saves under the requested key. | Capture hop evidence before following. Resolve header and HTML controls per resource and agent, including PDFs. |
| Two empty JSON objects in JSON-LD scripts, one per page, produced **100% structured data coverage**. | [Extractor](../internal/extract/extractor.go) uses JSON syntax validity. A syntactically valid block also suppresses the weak-answer check on long unsectioned pages. | Report parse success, typed entities, template completeness, visible support and feature eligibility separately. |

**Release implication.** Never use today's aggregate score to approve a deploy. An operator can currently reduce coverage and appear to improve. Re-evaluation can recover rules from stored facts. It cannot reconstruct lost headers, hops or rendered DOM.

### Code review findings beyond the fixture

| Area | Present limitation | Consequence and first change |
|---|---|---|
| URL identity | [Normalize](../internal/normalize/url.go) strips `www.`, collapses double slashes and re-encodes queries for deduplication. The scheduler fetches the raw URL. | Distinct origins or resources can collapse before testing. Preserve raw, resolved, request, final, comparison and publisher-preferred keys. Make aliases explicit, scoped and versioned. |
| Crawl policy | [Sitemap](../internal/crawl/sitemap.go) recursively reads XML into depth-zero seeds, ignoring [lastmod and other optional fields](https://www.sitemaps.org/protocol.html). [Scheduler](../internal/crawl/scheduler.go) treats seeds differently from discovered external links. Redirects happen inside the HTTP client. | Preserve source membership and apply one scope, destination and budget policy to every fetch, including auxiliary files and optional browsers. Compute link distance from navigation seeds separately. |
| Reliability | [Orchestration](../internal/crawl/orchestrator.go) runs serially, flushes an empty checkpoint and logs some storage failures. Fetcher retries occur within one recorded result. [CLI](../cmd/site-lens/main.go) passes a nil filter, copies concurrency and follow-redirect settings without enforcing both, and prints some run failures before returning nil. | Reconcile advertised and effective settings. Show precise stop reasons, persist the frontier, report losses and return distinct nonzero execution outcomes. Preserve bounded polite defaults when adding workers. |
| Indexing | [Extraction](../internal/extract/extractor.go) selects the first resolved canonical and first generic robots value. Malformed declarations can vanish. Hreflang is captured without cluster rules. | Store every declaration with original spelling, source and parse status. Identify conflicting signals without inventing a search engine's selected canonical. |
| Language and quality | Word count uses whitespace. [Rules](../internal/extract/issues.go) use 300 words, 12–70 title characters and 20–180 description characters as generic boundaries. [Defaults](../internal/config/config.go) request US English. | A concise tool or a Japanese page should not automatically lose quality points. Compare within locale and template. Use editorial thresholds as configurable review hints. |
| Link graph | [Links](../internal/storage/link.go) and [schema](../internal/storage/schema.go) retain deduplicated edges. [Reports](../internal/report/builder.go) summarize counts and examples. | Preserve anchor variants and positions. Group repeated template causes. Compare edges, directives, content and exact finding identities, including regressions hidden by equal counts. |
| Analytics | [Analytics](../internal/analytics/analytics.go) has JSON ingestion, referral attribution and provider interfaces. [Adapter](../internal/adapter/report_loader.go) attaches site snapshots. | No observed citation series, generative scope, independent indexed-status history or controlled cohort analysis. Match date, property, search surface and URL explicitly. |
| Product maturity | [CLI](../cmd/site-lens/main.go) reserves `serve`, `schedule` and `ai`. Configuration, tables, mockups and plans are ahead of executable features. | Publish a tested support matrix for flags, commands, outputs and platforms. Put scheduled runs in existing CI until reliable local runs and cancellation exist. |

## What to build and when

Proposed horizons assume a small team can work on measurement alongside crawl correctness. Treat dates as review points. Advance on evidence. Task numbers below refer to the [execution index](../plans/search-intelligence/PLAN.md).

| Horizon | What a user can do by the end | Proof before expanding |
|---|---|---|
| Days 1–30 · 001–004 | Replay the failure cases, trust a partial diff, explain a per-path permission, and see the actual redirect and header trail. | Zero false fixes or empty perfect scores in the corpus. Identical stored and replayed findings for identical available facts, policy and rules. |
| Days 31–60 · 005–007, 009 | Audit intended URLs, sitemap contradictions, snippet exclusions and canonical destinations. Import a separate generative search series. | Every priority URL has a disposition or an explicit unknown. No opt-out penalty. Provider fields survive reimport without double counting. |
| Days 61–90 · 008, 010, 011 | Check a release against a baseline, see which template to fix, compare a preferred answer with the source, export a sanitized result. | Prove seeded regressions fail, ordinary updates pass and shallow crawls are inconclusive. Two independently reviewed pilot reports. |
| Months 4–6 · 012–015 | Evaluate translated and JavaScript sites, inspect entities and offers, compare mobile field data with a reproducible lab run. | Fixtures spanning scripts, hosts and rendering modes. Browser and analytics remain optional. Pilot a public preview only after 011 and the release gates below. |
| Months 7–12 · 016–019 | Resume a large crawl, identify content conflicts, reconcile search results with server logs and run controlled retrieval experiments. | Publish the benchmark method, known failure cases, time and memory. Show a verified issue fixed across two releases for each pilot site type. |
| Months 13–24 · 020–022 | Reuse tested checks across industries and engines. Explain a visibility change from an archived run in a shared CLI and local review UI. | Contributors can add an independently tested profile. One year of compatible replay fixtures. New interfaces earn adoption through task completion studies. |

**First three pull requests.** Start with the small regression corpus and a shared site/page evaluator. Follow with coverage-aware diffs, independent denominators and explicit exit behavior. Then capture per-hop facts and stop unsafe or out-of-scope requests. Stage schema changes additively and retain the old JSON reader. New provider adapters can start with synthetic exported files in parallel.

### How to use the earlier top 100

| Earlier ranks | Disposition |
|---|---|
| 1–10, 16–20, 36–41 | Prioritize effective directives, tested destinations, redirect chains, discovery reasons and sitemap contradictions. Missing canonical, missing sitemap or optional lastmod alone should rarely block a release. Soft 404 needs a reviewed template match. |
| 11–15, 21–31, 42–47 | Keep exact duplicates, leaks, metadata and accessible names. Recalibrate generic length, heading, social and thin-content rules by intent. Add evidence for rendered and localized views. |
| 32–35 | Evaluate reciprocal language clusters across HTML, HTTP and sitemap with separate code validation, scope and observation status. |
| 48–55, 86–90, 96–97 | Add link depth, template graph, crawl traps, variant clusters and conversion paths. Require owner-defined index and journey intent before escalating. |
| 56–60, 75–85 | Add browser state, resource evidence, field metrics and [WCAG 2.2](https://www.w3.org/TR/WCAG22/) manual checks. A static HTML scan cannot establish accessibility conformance or interaction latency. |
| 61–74, 91–95, 98–100 | Replace generic missing-type alarms with template contracts, visible claim evidence, topical overlap, date provenance and reviewed answer tests. Avoid blanket FAQ, byline or citation quotas. |

## External benchmarks and build choices

| Reference | What to adopt | What Site Lens should own |
|---|---|---|
| [Screaming Frog](https://www.screamingfrog.co.uk/seo-spider/) and [Sitebulb](https://sitebulb.com/javascript-seo/2024-report/sitebulb-data/) | Segmentation, saved crawl comparisons and response versus render diagnostics. | Replay a policy or rule upgrade locally and show what evidence is missing. |
| [Ahrefs Site Audit](https://ahrefs.com/site-audit) and [Lumar](https://www.lumar.io/platform/analyze/) | Adjustable severity, issue prioritization, custom metrics and template analysis. | Give a developer the smallest failing example and the full set of affected routes, with an owner and a retest. Avoid rebuilding a global backlink index. |
| [RFC 9309](https://www.rfc-editor.org/rfc/rfc9309.html), [Google's reference parser](https://github.com/google/robotstxt), [URL Standard](https://url.spec.whatwg.org/) | Conformance and differential tests with documented engine exceptions. | Keep Go in the runtime. Treat reference implementations as test oracles with pinned versions. |
| [Playwright](https://playwright.dev/docs/intro), [axe-core](https://github.com/dequelabs/axe-core), [Lighthouse CI](https://github.com/GoogleChrome/lighthouse-ci) | Pinned optional browser workers, accessibility results, performance budgets and repeatable traces. | Preserve the raw HTTP result and label browser version, viewport, consent state, locale, timeout and differences. No compulsory browser download. |
| [SQLite FTS5](https://www.sqlite.org/fts5.html), [JSON-LD 1.1](https://www.w3.org/TR/json-ld11/), [Unicode segmentation](https://www.unicode.org/reports/tr29/) | Start with full-text retrieval using BM25, local structured graph parsing and language-specific segmentation. | Check FTS5 availability in release builds. Benchmark retrieval by language before adding embeddings or an external vector store. Keep remote contexts disabled by default. |
| [BoundaryML](https://docs.boundaryml.com/guide/installation-language/go) and [REST integration](https://docs.boundaryml.com/guide/installation-language/rest-api-other-languages) | Respect the [existing BAML decision](../plans/site-lens/007-build-ai-geo-analysis-layer-with-boundaryml-baml.md) for typed asynchronous interpretation. | Prove static portability in an isolated build. If a runtime dependency is required, isolate it in an optional worker. Never run a model in the fetch loop. |

## How far “any site” should go

Publish a capability matrix with tested, experimental and unsupported combinations. Start with static and server-rendered sites. Distinguish missing data, disallowed collection and unsupported formats. The following are proposed benchmark suites, each with a positive and negative control.

| Site type | Test that generalizes beyond generic HTML |
|---|---|
| Marketing, SaaS and services | Compare prices, units, conditions, locations, demonstration links and key claims across product pages, public guides, offers and search results. Detect confirmation pages in discovery lists. |
| Commerce and marketplaces | Reconcile variant groups, stock and offer currency against a dated feed. Test category pagination without interaction, sort/filter explosions, alternate canonicals, expired products and merchant landing pages. [Commerce URLs](https://developers.google.com/search/docs/specialty/ecommerce/designing-a-url-structure-for-ecommerce-sites) · [Facets](https://developers.google.com/crawling/docs/faceted-navigation) |
| Multilingual and multi-region | Exercise IDNs, Unicode paths, mixed scripts, RTL text, script subtags, region-specific content and cookie or locale redirects. Compare primary content, currency, canonicals and reciprocal alternates. [Localized versions](https://developers.google.com/search/docs/specialty/international/localized-versions) |
| Documentation and complex apps | Versioned routes, deep links, hash navigation, rendered-only links, hydration failure, code samples, JS-off main text and Markdown parity. [JavaScript search](https://developers.google.com/search/docs/crawling-indexing/javascript/javascript-seo-basics) |
| News, research and media | Distinguish publication, correction and modification dates, transparent authorship, content licensing, syndication, paywalls, feeds, image/video discovery, transcripts and captions. [Images](https://developers.google.com/search/docs/appearance/google-images) · [Video](https://developers.google.com/search/docs/appearance/video) |
| Local and multi-location | Entity identity by branch, hours, address, contact parity and local context. Bring your own listing exports. Isolate provider credentials and avoid universal address rules for remote businesses. [Local business](https://developers.google.com/search/docs/appearance/structured-data/local-business) |
| Large migrations and archives | Compare old → expected → actual destinations, assets and PDFs, lost internal links, moved languages, new excluded URLs and traffic-weighted losses. [Site moves](https://developers.google.com/search/docs/crawling-indexing/site-move-with-url-changes) |
| Community, gated and private | Model public excerpts, member-only routes, pagination, UGC link attributes and moderation intent. Declare unsupported sign-in states. Use isolated, authorized fixtures for previews and never store session secrets. |

## Public release gates

The working tree has Go checks, four local release targets and SHA-256 checksums. It lacks a root license, contributing and security policies, public CI workflows and a public support contract. The installer assumes authenticated access. The module path and release defaults carry an existing owner. There are tracked design reference images and HTML. No full history, license or secret audit was performed here.

1. **Rights and scope.** Obtain a maintainer-approved license and review dependency notices, design reference rights, sample data and the complete intended public history. Choose a fall-back clean export if history cannot be shared. Resolve the public module and owner through architecture review. [Licensing](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository) · [Launch checklist](https://opensource.guide/starting-a-project/)
2. **Safe operation.** Scope every request. Default to public origins, conservative per-origin limits, explicit local test allowlists, no authenticated forwarding and finite redirect, byte, time and queue budgets. Treat fetched text as untrusted data. Redact before reports, prompts, logs and issue exports. Add private disclosure and supported-version policies. [OWASP guidance](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html)
3. **Trustworthy binaries.** Verify from a fresh machine without org credentials. Produce a [CycloneDX SBOM](https://cyclonedx.org/specification/overview/), [build provenance](https://slsa.dev/spec/v1.2/build-provenance) and [artifact attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations). Test verification failure, rollback, database backup and offline use. Review [OpenSSF Scorecard](https://scorecard.dev/) findings individually.
4. **Reproducibility.** Run local gates plus public equivalents, [Go dependency checks](https://go.dev/doc/security/vuln/), parser fuzzing, redaction snapshots and previous-version database fixtures. Publish benchmark hardware, tool versions, coverage, runtime, peak memory and known blind spots. Keep network-dependent checks separate from hermetic tests.
5. **Community.** Include a synthetic demo site, sample offline report, five-minute first command, rule-author guide, governance, code of conduct, changelog, contribution paths for translations and fixtures, and a minimal redacted issue reproducer. Make the review and deprecation process public. No default telemetry.

## How to judge quality

These proposed acceptance targets describe how to qualify the product. Ranking gains remain uncertain.

- **Correctness.** Identify every seeded hard regression, zero false fixes and zero hard failures from missing evidence on the conformance set. Before a rule blocks releases, review at least 100 flagged cases across multiple templates and negatives, publish precision and recall with sample size, and require at least 98% observed precision plus review of all misses. Keep low-volume rules advisory until qualified.
- **Coverage.** Account for all priority URLs. Default to inconclusive if a required page is unobserved. Show distinct eligible, tested, failed, unknown and waived counts by site, template, locale and surface.
- **Practical value.** Target under ten minutes from clean install to a verified first finding. Ask five first-time users to locate the offending template and confirm a fix without maintainer help. Track time to first fix, recurrence and dismissal reasons.
- **Scale.** Publish 1k, 10k and 100k reproducible local runs before attempting a million-URL test. Use a fixed graph, byte sizes, delays and machine. Report requests, retries, throughput, peak RSS, database size and report build time separately. Gate resource regressions against an agreed baseline.
- **Visibility.** Use observed page-level outcomes and controlled changes from the [measurement guide](search-and-ai-measurement.md). A zero-data report should make a missing integration obvious. Business impact belongs beside the technical evidence and cannot replace it.
