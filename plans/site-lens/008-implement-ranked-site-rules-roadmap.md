# 008 - Implement ranked site rules roadmap

## Goal

Turn the researched top-100 rule catalog into a practical Site Lens execution
plan.

This plan answers four questions:

```text
Which rules should we build first?
Why those rules first?
What new facts or joins are needed?
How should we batch the work so each slice stays deterministic and reviewable?
```

## Inputs

Primary ranked source:

- `plans/site-lens/007-ranked-top-100-site-rules-research.md`

Live-researched source families used in that ranking:

- Google Search Central
  - title links
  - meta descriptions/snippets
  - canonicals
  - robots meta
  - crawlable links
  - sitemaps
  - hreflang / localized versions
  - helpful content
- MDN
  - `lang`
  - `img alt`
- W3C / WAI
  - image accessibility guidance
- web.dev
  - LCP and performance guidance

## How to use this roadmap

This file is the **engineering batching** layer.

```text
research ranking (007)
  -> pick the next deterministic wave
  -> identify required stored facts and joins
  -> ship one coherent slice
  -> update docs/tests/rule version
```

Use it like this:

1. pick the next wave
2. confirm the required facts already exist in storage
3. if not, add the smallest new fact shape first
4. implement the rule batch
5. bump the rule version if report output changes
6. update docs and tests in the same slice

## Planning principles

### 1. Build deterministic before heuristic

Site Lens is strongest when a rule can be explained like this:

```text
stored facts exist
  -> rule evaluates those facts
  -> finding is reproducible
  -> user can fix and rerun
```

So the roadmap prefers:

- presence/absence rules
- normalization/consistency rules
- graph/join rules over stored pages/links/issues

before:

- threshold-heavy heuristics
- template inference
- AI/review workflows

### 2. Prefer slices that improve the control platform, not just the rule count

A good slice adds one or more of:

- reusable stored facts
- reusable joins/graph helpers
- reusable CLI/report explainability
- reusable scoped rerun semantics

Visual model:

```text
bad slice
  -> adds many rules
  -> adds little reusable infrastructure
  -> hard to explain later

good slice
  -> adds a few rules
  -> adds reusable stored facts / joins / report language
  -> makes future rules cheaper and safer
```

### 3. Avoid overclaiming

If a rule sounds appealing but the stored facts do not support a strong claim,
that rule should be:

```text
deferred
or
implemented as info/review instead of warning/error
```

---

## Recommended execution waves

## Wave 1 — Small deterministic metadata/social wins

### Goal

Ship a tight rule batch with high value, low controversy, and little or no new
schema work.

Mental model:

```text
we already extracted these facts
  -> now expose them to IssuePage
  -> then let deterministic rules read them
```

### Rules

1. `html_lang_missing`
2. `viewport_missing`
3. `charset_missing`
4. `og_title_missing`
5. `og_description_missing`
6. `og_image_missing`
7. `twitter_card_missing`

### Why this wave first

```text
facts already extracted
+ page-local rules only
+ easy user explanation
+ no graph reconciliation needed
+ strong report/demo value
- still requires explicit IssuePage/adapter mapping for lang, charset, viewport,
  and social-tag facts before rules can read them from storage safely
```

### Likely code areas

- `internal/extract/issues.go`
- `internal/extract/issues_test.go`
- `internal/adapter/issue_runner.go`
- `internal/storage/extraction_json.go` only if a new typed payload decode/helper is needed
- `pkg/seo/types.go` only if a new extracted payload type must cross package boundaries
- `docs/extraction-issue-rules.md`
- `docs/extraction-pipeline.md`

### Expected rule version bump

Yes.

Any meaningful addition to report-visible issue output should bump
`DefaultIssueRuleVersion`.

### Completion criteria

- all seven rules cataloged with remediation/evidence fields
- IssuePage and adapter mapping updated so rules read stored facts rather than raw JSON strings
- social-tag rules use typed payloads from `storage.ExtractionPayloads()` instead of ad-hoc map access in the rule engine
- fixture or inline coverage for fire / no-fire cases
- docs updated with examples and rerun behavior

Verification commands:

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
ruff check .
```

---

## Wave 2 — Internal link health and crawl graph integrity

### Goal

Use existing saved link/page facts to catch the most actionable crawl-graph
problems.

### Rules

8. `broken_internal_link`
9. `internal_link_to_redirect`
10. `empty_anchor_text`
11. `internal_link_to_noncanonical_url`
12. `important_page_low_internal_link_count`
13. `page_depth_too_high`
14. `orphan_page_candidate`

### Why this wave second

```text
very high SEO value
+ still deterministic
- needs joins across links + saved_pages + attempts
- needs careful definitions for "important" and "orphan"
```

### New helper needs

Probably:

- link target hydration helpers
- saved-page existence / status lookup by normalized target URL
- page importance heuristics kept explicit and documented

### Risks

- orphan semantics can be noisy if scope is unclear
- external canonical/redirect targets may not be in local crawl scope
- internal-link counts should distinguish discovered pages vs saved pages

### Recommendation

Do this wave as **two sub-slices**:

#### Wave 2A
- `broken_internal_link`
- `internal_link_to_redirect`
- `empty_anchor_text`
- `internal_link_to_noncanonical_url`

Status: implemented.

Implementation note:

```text
adapter hydrates exact target-state facts from links + attempts + saved pages
  -> rule engine reads IssuePage.OutboundLinks only
  -> unknown targets fail closed instead of being called broken
```

Fresh-eyes follow-up notes:

- current hydration is **exact-target URL** based; it does not yet reconcile a
  link target against redirect-final destinations before judging canonical or
  preferred-target semantics
- current target-state selection effectively uses the latest stored attempt for
  that normalized URL in run order; if attempt semantics become more complex, a
  dedicated "latest attempt for target" helper should make that rule explicit
- `empty_anchor_text` intentionally skips `placement=image`, but icon-only or
  CSS-only links outside that placement can still be noisy until richer link
  accessibility facts are stored
- **important implementation correctness follow-up:** the current adapter
  hydration shape should avoid storing pointers to append-backed slice elements
  while still growing the slice. Future Wave 2 work should first make the
  source-page lookup use stable indexes (or a two-pass build) so outbound-link
  facts cannot be attached to detached slice storage after reallocation

Recommended immediate follow-up before more Wave 2 expansion:

```text
make IssuePage source lookup reallocation-safe
  -> then keep building on OutboundLinks hydration
```

#### Wave 2B
- `important_page_low_internal_link_count`
- `page_depth_too_high`
- `orphan_page_candidate`

Why split the wave:

```text
2A = target-state/link-edge checks
2B = run-wide graph/discoverability judgments
```

That keeps the first link-health slice smaller and reduces the chance that a
noisy orphan/importance definition blocks the cleaner edge-based rules.

---

## Wave 3 — Sitemap consistency controls

### Goal

Treat the sitemap as a declarative inventory and compare it against actual crawl
facts.

### Rules

15. `xml_sitemap_missing`
16. `xml_sitemap_contains_non_200_url`
17. `xml_sitemap_contains_redirecting_url`
18. `xml_sitemap_contains_noindex_url`
19. `xml_sitemap_contains_noncanonical_url`
20. `xml_sitemap_lastmod_missing`

### Why this wave matters

```text
sitemap says what the site wants indexed
crawl facts say what the site actually serves
```

That contrast is extremely high-value for technical SEO governance.

### New helper needs

- persistent sitemap-entry inventory if not already stored in enough detail
- run/page matching helpers by normalized URL
- maybe one sitemap-specific report surface later

### Risk

If sitemap URLs are not persisted richly enough yet, do not fake this. Add the
storage/graph layer first.

---

## Wave 4 — Hreflang reconciliation

### Goal

Turn stored hreflang facts into cross-page consistency controls.

### Rules

21. `hreflang_invalid_language_code`
22. `hreflang_missing_return_tag`
23. `hreflang_to_non_200_url`
24. `hreflang_conflicts_with_canonical`

### Why this wave is separate

These are deterministic, but they are not page-local.

They need:

```text
page A hreflang -> page B
page B exists? returns 200?
page B points back?
canonicals agree?
```

### Recommendation

Implement only after the link/sitemap/cross-page helper patterns from Waves 2–3
are solid.

---

## Wave 5 — Canonical target state rules

### Goal

Finish the next set of high-value canonical controls without overclaiming.

### Rules

25. `canonical_target_non_200_url`
26. `canonical_target_non_indexable`
27. `canonical_target_redirects`

### Why now, not earlier

These rules are great, but they need dependable target-state joins. Once the
link/graph hydration layer exists, these become much safer and cheaper.

---

## Wave 6 — Structured data essentials

### Rules

28. `jsonld_invalid`
29. `breadcrumb_schema_missing`
30. `article_schema_missing_on_article`
31. `product_schema_missing_on_product`
32. `faq_schema_missing_on_faq_page`
33. `organization_schema_missing`
34. `website_schema_missing`
35. `local_business_schema_missing`

### Caution

Only implement template-eligibility rules when the eligibility logic is explicit
and explainable. For example:

```text
page qualifies as article candidate because...
page qualifies as product candidate because...
```

If eligibility is fuzzy, downgrade to info/review first.

---

## Wave 7 — Performance and payload governance

### Rules

36. `slow_response_time`
37. `page_size_too_large`
38. `html_doc_too_large`
39. `image_missing_dimensions_candidate`
40. `largest_contentful_image_unoptimized_candidate`
41. `responsive_image_missing_candidate`
42. `lazy_loading_missing_below_fold_candidate`

### Notes

These are useful, but some are:

- threshold-sensitive
- render-sensitive
- more environment-dependent

So they should come after stronger crawl/index/canonical controls.

---

## Wave 8 — Accessibility structure beyond image alt

### Rules

43. `main_landmark_missing`
44. `multiple_main_landmarks`
45. `image_link_without_accessible_name`
46. `heading_level_skip_candidate`
47. `button_like_link_without_context`
48. `tap_target_density_risk_candidate`

### Notes

Some of these are deterministic from HTML structure alone. Others are better as
heuristics or later render-aware checks.

---

## Wave 9 — Advanced duplication / template / scale heuristics

### Rules

49. `parameterized_duplicate_url_candidate`
50. `crawl_trap_query_pattern_candidate`
51. `template_near_duplicate_cluster`
52. `boilerplate_ratio_too_high`
53. `programmatic_page_without_unique_value_candidate`
54. `location_page_without_unique_local_content`
55. `indexable_filter_page_without_unique_value`
56. `indexable_tag_page_without_unique_content`

### Notes

These are important at scale, but require very careful thresholds and grouping.
They should not get ahead of the cleaner deterministic waves.

---

## Wave 10 — Review / AI-assisted quality controls

### Rules

57. `soft_404_candidate`
58. `query_intent_mismatch_candidate`
59. `helpful_content_risk_candidate`
60. `content_freshness_stale_candidate`
61. `title_h1_topic_mismatch_candidate`
62. `meta_description_title_topic_mismatch_candidate`
63. `entity_identity_ambiguity_candidate`
64. `important_template_missing_conversion_or_contact_path_candidate`

### Notes

These should probably become:

```text
AI/review controls
not hard deterministic warnings first
```

---

## Immediate engineering recommendation

If the goal is to keep momentum **right now**, the next best implementation task
is still:

### Task 009A — Metadata/social presence rules

#### Rules
- `html_lang_missing`
- `viewport_missing`
- `charset_missing`
- `og_title_missing`
- `og_description_missing`
- `og_image_missing`
- `twitter_card_missing`

#### Why this task should go next

```text
small clean slice
+ uses already-extracted facts
+ minimal new storage work
+ very report-friendly
+ low semantic controversy
+ strong value across almost every site
```

#### Suggested file touch set

- `internal/extract/issues.go`
- `internal/extract/issues_test.go`
- maybe `internal/adapter/issue_runner.go` if a new field must be mapped
- `docs/extraction-issue-rules.md`
- `docs/extraction-pipeline.md`
- `plans/site-lens/...` task update

#### Verification

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
ruff check .
```

---

## Roadmap status markers

- [x] Ranked top-100 research completed
- [x] Implementation roadmap created
- [x] Task 009A metadata/social slice implemented
- [ ] Task 009B internal-link health slice implemented
- [ ] Task 009C sitemap consistency slice implemented
- [ ] Task 009D hreflang reconciliation slice implemented
- [ ] Task 009E canonical target-state slice implemented
