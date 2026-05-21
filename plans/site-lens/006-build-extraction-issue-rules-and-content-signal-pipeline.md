# 006 - Build extraction, issue rules, and content-signal pipeline

## Goal

Create a clean extraction and issue-analysis subsystem that powers technical SEO findings, content analysis, duplicate detection, and later AI enrichment.

## Dependencies

- Requires: 004, 005
- Blocks: 007, 009, 010, 011

## Scope

**In scope:**
- Metadata extraction
- Headings / links / images / analytics / schema extraction
- Technical issue rules
- Content-signal extraction (hashes, n-grams, text payloads)
- Versioned issue rules and severity logic

**Out of scope:**
- LLM-driven inference
- Full remediation automation

## Checklist

- [ ] Define extraction outputs for titles, descriptions, headings, canonical, robots, lang, viewport, OG/Twitter, analytics markers, images, structured data, and links.
- [ ] Define how main text extraction is stored for later AI analysis.
- [ ] Define fallback behavior when main-text extraction fails or returns partial data; downstream AI and issue logic must not assume extracted text always exists.
- [ ] Add content hashes and lightweight deterministic signals such as n-grams or topic inputs inspired by python-seo-analyzer.
- [ ] Build a versioned issue-rule engine with explicit severities, categories, eligibility rules, and preconditions.
- [ ] Define how broken-image detection, link issues, canonical issues, and metadata issues are produced without hidden side effects.
- [ ] Ensure issue rules explicitly restrict which page/result types they apply to (for example, HTML pages only, successful pages only, or canonical candidates only).
- [ ] Define duplication heuristics that combine extracted signals without relying on shallow O(n²) string similarity across the whole corpus.

## Tests

- [ ] Validate extraction on representative HTML pages with expected metadata and structured data.
- [ ] Validate main-text extraction failure cases and ensure downstream analysis degrades gracefully.
- [ ] Validate issue rules on known problem pages from the Diversio crawl package.
- [ ] Validate issue eligibility so non-HTML pages and known failure pages are not incorrectly passed through rules meant for successful HTML pages.
- [ ] Validate that content hashes and deterministic signals can be reused by later AI analysis without re-fetching pages.

## Completion Criteria

- [ ] The extraction layer is reusable and side-effect-light.
- [ ] Issue detection is rule-versioned, explainable, and explicit about eligibility.
- [ ] Content signals needed for AI/GEO analysis are available even when no LLM provider is configured.

## Notes

- This task should preserve the most useful deterministic analysis ideas from python-seo-analyzer while avoiding its looser page-local utility style.
- The current Python utilities expose a cautionary lesson: content extraction and page analysis should never assume every page yields valid extractable main text.
