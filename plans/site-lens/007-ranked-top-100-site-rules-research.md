# 007 - Ranked top 100 site rules research

## Goal

Build a research-backed, implementation-aware control catalog for Site Lens so we
know which rules matter most, which ones are deterministic today, and which ones
need more stored facts or later AI/heuristics.

## What this doc is

This is not just a brainstorming list.

It is a ranked backlog shaped by:

```text
search visibility impact
+ crawl/index/canonical correctness
+ user/accessibility quality
+ implementation fit for Site Lens
+ explainability in reports and reruns
```

## Source basis used

This ranking was informed by live web research against primary sources and
standards-oriented references including:

- Google Search Central
  - SEO Starter Guide
  - canonicalization docs
  - robots meta docs
  - crawlable links docs
  - robots.txt docs
  - sitemap docs
  - title link docs
  - meta description/snippet docs
  - hreflang/localized versions docs
  - structured data docs
  - helpful content guidance
- MDN
  - `img` / `alt`
  - `lang`
  - viewport guidance
- W3C / WAI
  - image accessibility tutorials
  - WCAG quick reference
- web.dev
  - LCP / image / layout-shift performance guidance
- Schema.org

These sources are not a one-to-one map from documentation page to one rule.
Instead they anchor the first principles behind the control catalog.

## How this doc should be used

Think of this file as the **research ranking** layer, not the implementation
layer.

```text
source guidance
  -> what healthy sites generally need
  -> ranked Site Lens rule catalog
  -> implementation roadmap
  -> code/tasks/tests/docs
```

In other words:

- `007-ranked-top-100-site-rules-research.md`
  -> answers **what should matter most**
- `008-implement-ranked-site-rules-roadmap.md`
  -> answers **what we should build next**

Do not treat rank numbers as a promise that Site Lens must literally implement
rule #57 before rule #58. Treat them as a priority signal that helps batch work
intelligently.

## How to read this ranking

Priority bands:

```text
P0 = every serious site should get this right
P1 = high-value and broadly expected
P2 = strong quality/scale rule
P3 = specialized or needs more modeling
```

Implementation fit:

```text
Now         = deterministic with current or nearly-current stored facts
Next        = deterministic but needs a small new stored fact or join
Later       = needs broader graph/modeling/template awareness
Heuristic   = deterministic-ish but needs careful thresholds
AI/Review   = best exposed as a review workflow, not a hard deterministic rule
```

## Ranking principles

Site Lens should generally implement rules in this order:

```text
1. crawlability / indexability
2. canonicalization / duplication
3. page-topic clarity
4. internal linking / discoverability
5. structured data / trust
6. accessibility / UX
7. performance / scalability
8. advanced content quality heuristics
```

Why this order exists:

```text
if a page cannot be crawled or indexed
  -> content quality improvements do not matter yet

if canonicalization is broken
  -> duplicate/content signals become noisy

if page-topic signals are weak
  -> reports are harder to explain and fix
```

So the ranking intentionally starts with:

```text
crawl / index / canonical / duplicate / topic clarity
before
advanced quality / AI / template heuristics
```

---

## Ranked top 100 rules

| Rank | Rule code | Priority | Fit | Why it matters |
|---|---|---:|---|---|
| 1 | `canonical_invalid` | P0 | Now | Invalid canonicals break preferred-URL signaling outright. |
| 2 | `canonical_missing` | P0 | Now | Missing canonical facts weaken duplicate and variant control. |
| 3 | `noindex_robots_meta` | P0 | Now | A noindex page can disappear from search regardless of content quality. |
| 4 | `x_robots_noindex` | P0 | Next | Header-level noindex can silently override page expectations. |
| 5 | `page_non_200_html_candidate` | P0 | Next | Important pages that do not return 200 are hard to index and trust. |
| 6 | `soft_404_candidate` | P0 | Heuristic | Thin or error-like pages may look indexable but perform like dead ends. |
| 7 | `canonical_target_non_200_url` | P0 | Next | Canonical to a broken target is a strong technical contradiction. |
| 8 | `canonical_target_non_indexable` | P0 | Next | Canonical to noindex/blocked target creates preference confusion. |
| 9 | `redirect_chain_too_long` | P0 | Next | Long redirect chains waste crawl budget and degrade UX. |
| 10 | `robots_txt_blocks_indexable_candidate` | P0 | Next | A blocked important page may never be crawled correctly. |
| 11 | `missing_title` | P0 | Now | Title is a core page-topic and search-result signal. |
| 12 | `duplicate_title` | P0 | Now | Duplicate titles reduce page differentiation in search and reports. |
| 13 | `missing_h1` | P0 | Now | Missing H1 weakens page-topic clarity and accessibility structure. |
| 14 | `missing_meta_description` | P0 | Now | Missing descriptions reduce snippet control and page summary quality. |
| 15 | `duplicate_content_normalized` | P0 | Now | Corpus-level duplication creates canonical and ranking confusion. |
| 16 | `canonical_points_to_different_url` | P0 | Now | Same-host canonical drift changes which URL is declared preferred. |
| 17 | `canonical_host_differs` | P0 | Now | Cross-host canonical is a bigger ownership/preference declaration. |
| 18 | `broken_internal_link` | P0 | Next | Broken internal links waste crawl paths and hurt users. |
| 19 | `internal_link_to_redirect` | P0 | Next | Internal redirects indicate stale linking and inefficient routing. |
| 20 | `orphan_page_candidate` | P0 | Next | Pages without internal links are harder to discover and rank. |
| 21 | `thin_content` | P1 | Now | Thin pages often fail to satisfy intent and underperform. |
| 22 | `multiple_h1` | P1 | Now | Multiple H1s can blur primary topic structure. |
| 23 | `title_too_short` | P1 | Now | Very short titles often under-describe the page. |
| 24 | `title_too_long` | P1 | Now | Very long titles are harder to scan and often truncate. |
| 25 | `meta_description_too_short` | P1 | Now | Over-short descriptions often fail to summarize value. |
| 26 | `meta_description_too_long` | P1 | Now | Over-long descriptions bury the main point. |
| 27 | `duplicate_meta_description` | P1 | Now | Duplicate descriptions reduce page-specific snippet quality. |
| 28 | `missing_image_alt` | P1 | Now | Missing alt hurts accessibility and image understanding. |
| 29 | `html_lang_missing` | P1 | Next | Missing document language hurts accessibility and localization clarity. |
| 30 | `viewport_missing` | P1 | Next | Missing viewport hurts mobile rendering quality. |
| 31 | `charset_missing` | P1 | Next | Missing charset can create decoding ambiguity. |
| 32 | `hreflang_invalid_language_code` | P1 | Next | Invalid hreflang weakens international targeting. |
| 33 | `hreflang_missing_return_tag` | P1 | Next | Missing hreflang reciprocity breaks cluster integrity. |
| 34 | `hreflang_to_non_200_url` | P1 | Next | Broken hreflang targets create invalid alternate relationships. |
| 35 | `hreflang_conflicts_with_canonical` | P1 | Next | Canonical/hreflang mismatch creates cross-market ambiguity. |
| 36 | `xml_sitemap_missing` | P1 | Next | No sitemap weakens clean discovery for larger sites. |
| 37 | `xml_sitemap_contains_non_200_url` | P1 | Next | Broken URLs in sitemaps reduce signal trust. |
| 38 | `xml_sitemap_contains_redirecting_url` | P1 | Next | Redirects in sitemaps indicate stale canonical inventory. |
| 39 | `xml_sitemap_contains_noindex_url` | P1 | Next | Noindex URLs in sitemaps send mixed signals. |
| 40 | `xml_sitemap_contains_noncanonical_url` | P1 | Next | Sitemap should usually reinforce preferred URLs. |
| 41 | `xml_sitemap_lastmod_missing` | P1 | Next | Missing freshness hints reduce sitemap usefulness. |
| 42 | `og_title_missing` | P1 | Next | Missing OG title weakens social/share presentation. |
| 43 | `og_description_missing` | P1 | Next | Missing OG description weakens social preview quality. |
| 44 | `og_image_missing` | P1 | Next | Missing OG image reduces share visibility and CTR. |
| 45 | `twitter_card_missing` | P1 | Next | Missing Twitter card reduces social rendering quality. |
| 46 | `internal_link_to_noncanonical_url` | P1 | Next | Internal links should reinforce preferred URLs. |
| 47 | `empty_anchor_text` | P1 | Next | Empty anchors waste crawl context and accessibility signals. |
| 48 | `generic_anchor_text_overuse` | P1 | Later | Repeated generic anchors reduce semantic link value. |
| 49 | `page_depth_too_high` | P1 | Next | Deep pages are harder to discover and prioritize. |
| 50 | `important_page_low_internal_link_count` | P1 | Next | Important pages need enough internal support to be found and understood. |
| 51 | `site_search_page_indexable` | P1 | Next | Search-result pages are often weak index candidates. |
| 52 | `indexable_filter_page_without_unique_value` | P1 | Later | Indexable facets without unique value create index bloat. |
| 53 | `parameterized_duplicate_url_candidate` | P1 | Next | Parameter variants often create duplicate inventory. |
| 54 | `crawl_trap_query_pattern_candidate` | P1 | Later | Unbounded URL patterns can explode crawl scope. |
| 55 | `internal_link_anchor_missing_context` | P1 | Next | Weak anchor context reduces page-topic and destination clarity. |
| 56 | `main_landmark_missing` | P2 | Next | Missing main landmark weakens accessibility structure. |
| 57 | `multiple_main_landmarks` | P2 | Next | Multiple mains can confuse assistive tech. |
| 58 | `heading_level_skip_candidate` | P2 | Later | Skipped heading levels may reflect weak document structure. |
| 59 | `image_link_without_accessible_name` | P2 | Next | Image-only links need accessible context. |
| 60 | `button_like_link_without_context` | P2 | Later | Context-poor action links weaken UX and accessibility. |
| 61 | `breadcrumb_markup_missing` | P2 | Next | Breadcrumbs help hierarchy understanding for users and search. |
| 62 | `breadcrumb_schema_missing` | P2 | Next | Breadcrumb schema reinforces hierarchy in search features. |
| 63 | `organization_schema_missing` | P2 | Later | Organization identity markup helps trust/entity understanding. |
| 64 | `website_schema_missing` | P2 | Later | Site-level schema helps entity/site interpretation. |
| 65 | `article_schema_missing_on_article` | P2 | Later | Article pages benefit from explicit content typing. |
| 66 | `product_schema_missing_on_product` | P2 | Later | Product pages benefit from eligibility for richer presentation. |
| 67 | `faq_schema_missing_on_faq_page` | P2 | Later | FAQ typing can improve content understanding. |
| 68 | `local_business_schema_missing` | P2 | Later | Local business pages benefit from explicit business identity data. |
| 69 | `jsonld_invalid` | P2 | Next | Broken JSON-LD weakens structured data reliability. |
| 70 | `schema_org_type_missing_for_template` | P2 | Later | Template-specific schema improves precision and explainability. |
| 71 | `author_info_missing_on_article` | P2 | Later | Missing authorship weakens trust/expertise signals. |
| 72 | `publish_date_missing_on_article` | P2 | Later | Missing publish date reduces freshness clarity. |
| 73 | `modified_date_missing_on_article` | P2 | Later | Missing update date weakens maintenance transparency. |
| 74 | `contact_or_about_page_missing_candidate` | P2 | Later | Missing trust pages can weaken site legitimacy signals. |
| 75 | `slow_response_time` | P2 | Next | Slow pages harm UX and can reduce crawl efficiency. |
| 76 | `html_doc_too_large` | P2 | Next | Huge HTML often indicates bloated or inefficient pages. |
| 77 | `page_size_too_large` | P2 | Next | Large payloads hurt performance and crawl cost. |
| 78 | `render_blocking_asset_count_high` | P2 | Later | Excess blocking resources delay rendering. |
| 79 | `largest_contentful_image_unoptimized_candidate` | P2 | Later | Poor LCP asset practices hurt perceived performance. |
| 80 | `image_missing_dimensions_candidate` | P2 | Later | Missing dimensions increase layout-shift risk. |
| 81 | `layout_shift_risk_candidate` | P2 | Heuristic | Unstable layout hurts UX and CWV quality. |
| 82 | `js_only_content_risk` | P2 | Heuristic | JS-heavy pages may expose weak server-rendered content. |
| 83 | `responsive_image_missing_candidate` | P2 | Later | Non-responsive images waste bandwidth and hurt mobile UX. |
| 84 | `lazy_loading_missing_below_fold_candidate` | P2 | Later | Heavy below-fold media should usually defer. |
| 85 | `tap_target_density_risk_candidate` | P2 | Heuristic | Dense interaction areas hurt mobile usability. |
| 86 | `indexable_tag_page_without_unique_content` | P3 | Later | Weak archive/tag pages often create index bloat. |
| 87 | `programmatic_page_without_unique_value_candidate` | P3 | Heuristic | At-scale templated pages need true unique value. |
| 88 | `boilerplate_ratio_too_high` | P3 | Heuristic | Excess template text can dilute page uniqueness. |
| 89 | `template_near_duplicate_cluster` | P3 | Later | Template-driven near duplicates create governance risk. |
| 90 | `location_page_without_unique_local_content` | P3 | Heuristic | Local pages need locally specific substance. |
| 91 | `title_h1_topic_mismatch_candidate` | P3 | Later | Strong title/H1 mismatch often signals weak page targeting. |
| 92 | `meta_description_title_topic_mismatch_candidate` | P3 | Later | Inconsistent metadata can reflect unclear positioning. |
| 93 | `faq_page_without_question_structure` | P3 | Later | FAQ pages should clearly expose Q/A structure. |
| 94 | `missing_outbound_citation_candidate` | P3 | Later | Some YMYL/explanatory content benefits from references. |
| 95 | `content_freshness_stale_candidate` | P3 | Heuristic | Stale content may underperform even if technically indexable. |
| 96 | `privacy_or_legal_page_noindex_mismatch_candidate` | P3 | Later | Policy pages often need explicit indexability decisions. |
| 97 | `important_template_missing_conversion_or_contact_path_candidate` | P3 | Later | Key pages should not dead-end users. |
| 98 | `query_intent_mismatch_candidate` | P3 | AI/Review | Intent mismatch is important but hard to judge deterministically. |
| 99 | `helpful_content_risk_candidate` | P3 | AI/Review | Helpful-content quality is crucial but rarely a single hard rule. |
| 100 | `entity_identity_ambiguity_candidate` | P3 | AI/Review | Entity clarity matters, but often needs synthesis across signals. |

---

## Best next implementation order for Site Lens

These are the next 20 I would build in roughly this order.

This section is the bridge between research and engineering:

```text
Top-100 ranking
   -> choose a wave
   -> check whether facts already exist
   -> decide deterministic vs heuristic vs AI/review
   -> implement the smallest coherent slice
```

### Wave 1 - easiest high-value wins

1. `html_lang_missing`
2. `viewport_missing`
3. `charset_missing`
4. `og_title_missing`
5. `og_description_missing`
6. `og_image_missing`
7. `twitter_card_missing`
8. `broken_internal_link`
9. `internal_link_to_redirect`
10. `empty_anchor_text`

Why first:

```text
small deterministic checks
+ facts mostly already extracted or nearby
+ high report value
+ easy user explanation
```

### Wave 2 - graph/join-based controls

11. `canonical_target_non_200_url`
12. `canonical_target_non_indexable`
13. `orphan_page_candidate`
14. `internal_link_to_noncanonical_url`
15. `xml_sitemap_contains_non_200_url`
16. `xml_sitemap_contains_redirecting_url`
17. `xml_sitemap_contains_noindex_url`
18. `xml_sitemap_contains_noncanonical_url`
19. `hreflang_to_non_200_url`
20. `hreflang_missing_return_tag`

Why second:

```text
strong SEO value
but needs page-to-page joins / sitemap graph / run-wide reconciliation
```

---

## Rules Site Lens can support now vs next vs later

### Good current deterministic fits

- metadata length/presence
- heading presence/count
- canonical presence/validity/comparison
- duplicate title/description/content
- image alt presence
- lang/viewport/charset presence
- social tag presence
- simple response-size / response-time rules

### Needs a little more stored data or joins

- broken-link rules
- canonical-target state rules
- sitemap consistency rules
- hreflang reciprocity/target rules
- orphan/internal-link-count rules

### Needs broader heuristics or AI/review

- soft 404
- helpful-content risk
- intent mismatch
- programmatic-value assessment
- freshness quality
- boilerplate dominance
- entity ambiguity

---

## Recommendation

If the goal is to keep building the deterministic Site Lens control platform in a
high-confidence way, the next slice should be:

```text
html_lang_missing
viewport_missing
charset_missing
og_title_missing
og_description_missing
og_image_missing
```

Why this slice:

- high value
- very explainable
- low semantic controversy
- minimal new storage work
- strong CLI/report demo value

Practical reading:

```text
Wave candidate looks tempting
  -> ask: are the facts already extracted?
  -> ask: can the rule be explained from stored facts only?
  -> ask: can a user rerun it after a fix?
  -> if yes, it belongs near the front of the roadmap
```

## Completion criteria for this research task

- [x] Produce ranked top 100 catalog
- [x] Split by implementation fit
- [x] Recommend next implementation wave
- [ ] Turn selected next-wave rules into concrete engineering tasks
