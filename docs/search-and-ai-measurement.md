# Search and AI measurement

**Research snapshot · 11 December 2026** · [Product review](search-intelligence-review.md) · [Engineering plan](../plans/search-intelligence/PLAN.md)

## What a report should say

> A product guide is in the sitemap. The server returned 200. Googlebot can fetch the URL according to the observed robots policy. A response header excludes the entire page from snippets. The search index has not been checked. An approved training opt-out is in force. The page owner should review the header, retest it and then check the indexed version.

That example needs five independent facts. A single AI readiness number hides the distinction between an intentional choice and an accidental barrier.

| Question | Evidence that answers it | Evidence that is insufficient |
|---|---|---|
| Can a crawler discover the URL? | A source edge, sitemap entry, feed or submitted URL with timestamp and depth | An entry alone cannot show that a bot visited. |
| Does policy permit this use? | Matched origin, path and agent rules, response controls, owner settings, policy version | A root check or a successful Site Lens request |
| Did the provider fetch it? | Attributed request and response logs with verification method and time | A declared user-agent string on its own |
| Is it indexed or eligible? | Search engine observation for indexed status, combined with current live and owner settings for possible barriers | Raw 200 or a self-canonical alone |
| Can a person or retriever find a supported answer? | A reviewed question, selected page, answer passage, version and evidence | Word count, a heading or syntactically valid JSON |
| Was it actually surfaced? | Platform-recorded impressions, citations or a captured answer from a named surface | Successful crawl, bot volume, model opinion or a simulation |
| Did the visit matter? | First-party referral, agreed key event and qualified outcome in a defined window | A mention alone or a change in aggregate score |

### Provider policies to model separately

Store a versioned registry with provider, product, token, control type, purpose, scope, precedence, source URL, verified date, effective date, retirement date and tests. Represent many purposes per token. Save the registry hash with every run. Display published, planned, experimental and retired controls distinctly. Preserve unknown directives and verify provider changes monthly and before releases. Never infer that two providers interpret a token alike.

| Surface | Current interpretation and implementation consequence |
|---|---|
| Google Search, AI Overviews and AI Mode | Assess Googlebot, indexed status, snippet eligibility and Search Console's Search generative AI control. The control may be inherited. Ask for a timestamped owner observation if unavailable publicly. `Google-Extended` concerns training and grounding in certain other products. Blocking it alone is no Search failure. [Eligibility](https://developers.google.com/search/docs/fundamentals/ai-optimization-guide) · [Controls](https://developers.google.com/search/docs/fundamentals/gen-ai-controls) · [Property settings](https://support.google.com/webmasters/answer/16908024?hl=en) |
| ChatGPT | `OAI-SearchBot` concerns search. `GPTBot` concerns model training. `ChatGPT-User` handles user actions, may operate outside robots conventions and does not decide search inclusion. Distinguish navigational links from being a source in an answer. [OpenAI crawler reference](https://developers.openai.com/api/docs/bots) |
| Claude | Evaluate `Claude-SearchBot`, `Claude-User` and `ClaudeBot` independently. Use the provider's stated policy for user retrieval. [Anthropic crawler guide](https://support.claude.com/en/articles/8896518-does-anthropic-crawl-data-from-the-web-and-how-can-site-owners-block-the-crawler) |
| Perplexity | Distinguish automated `PerplexityBot` from `Perplexity-User` requests. Store observations by purpose and check current verification guidance. [Crawler documentation](https://docs.perplexity.ai/docs/resources/perplexity-crawlers) |
| Bing and Copilot | Keep Bing search, grounding and training independent. Support legacy `NOARCHIVE` and `NOCACHE` in historical evaluation. Simulate the 2027 transition described below. [Webmaster guidelines](https://www.bing.com/webmasters/help/bing-webmaster-guidelines-30fba23a) · [New preferences](https://www.bing.com/webmasters/help/new-ai-preferences-2t1cc16d) |
| Apple | Separate Applebot discovery from Applebot-Extended training control. Verify actual crawler observations independently. [Applebot](https://support.apple.com/en-us/119829) |
| Other providers and regions | Label dataset crawlers separately and allow publishers to add reviewed profiles. Test regional conventions against sources such as [Naver](https://searchadvisor.naver.com/guide/seo-basic-robots) and [Yandex](https://yandex.com/support/webmaster/en/robot-workings/clean-param.html). Keep provider-specific parameter rules out of global URL identity. |

**Time-sensitive work for the first quarter of 2027.** The [shared training signal](https://datatracker.ietf.org/doc/draft-kelley-aipref-training-preference-signal/) and [AIPREF vocabulary](https://datatracker.ietf.org/doc/html/draft-ietf-aipref-vocab/) are evolving. Google [plans support](https://developers.google.com/search/blog/2026/10/ai-training-control) for `__usage_ai-training` in [early 2027](https://developers.google.com/crawling/docs/crawlers-fetchers/google-common-crawlers), subject to explicit Google-Extended choices. Keep it in preview until support is verified.

[Microsoft announced](https://blogs.bing.com/search/2026/10/your-content-your-choice-clearer-preferences-for-training-and-grounding/) new training and page-level grounding preferences starting **1 February 2027**. Grounding can also restrict use to Microsoft-operated experiences. Flag sites relying on legacy controls for review **before 1 March 2027**. Account for the temporary Webmaster Tools preference until recrawl or **30 September 2027**, whichever comes first. Show the current and proposed outcome side by side. Do not apply a future interpretation retroactively or assume an unseen account setting.

### The evaluator

- Fetch with the identified Site Lens agent. Cache one dated policy snapshot per origin and use the same evidence for the scheduler and the analysis. Simulate named providers offline. Never impersonate them. Compare actual traffic only against verified logs or explicitly label it unverified. [Verified bots](https://developers.cloudflare.com/bots/concepts/bot/verified-bots/)
- For Site Lens, distinguish missing policy from unreachable policy. Follow [RFC 9309](https://www.rfc-editor.org/rfc/rfc9309.html) for grouping, escaping, redirects, freshness and failure semantics. On server or network failure without a usable cache, pause crawling. For rate limits, back off. Simulate [Google-specific status and cache handling](https://developers.google.com/crawling/docs/robots-txt/robots-txt-spec) separately. Never assert an external crawler's cache state.
- Retain repeated headers, HTTP Link declarations, raw and resolved canonical values, meta robots and named bot tags, `none`, `noindex`, `nofollow`, `nosnippet`, `max-snippet`, image/video limits, expiry and `data-nosnippet` ranges. Combine directives according to each product. A section exclusion leaves other passages available. A crawl block can prevent a bot seeing a noindex instruction. [Directive reference](https://developers.google.com/search/docs/crawling-indexing/robots-meta-tag)
- Distinguish a requested preferred URL, a declared canonical, a redirect destination and a provider-selected canonical. The [canonical guidance](https://developers.google.com/search/docs/crawling-indexing/consolidate-duplicate-urls) gives redirects and canonical annotations stronger weight than sitemap presence. Keep conflicts visible instead of declaring a winner from a crawl.
- For every control record `allowed / restricted / unknown / not applicable` and the owner's `wanted / excluded / unspecified` intent. An expected opt-out passes policy review. A disallowed purpose observed as permitted is also a mismatch. Missing intent invites review. Unknown evidence stays unknown. Store original response status, collection time, matching input and a redacted evidence pointer.
- Optional `llms.txt`, Markdown and agent endpoints should be tested only as channels a publisher chooses to support. Validate content type, soft-404 responses, links, canonical targets, language, stale prices and parity. Google explicitly disclaims special AI files, mandatory chunking and special AI schema in its [optimization guide](https://developers.google.com/search/docs/fundamentals/ai-optimization-guide).

## Quality beyond syntax

**Retire three shortcuts.** Remove blanket score penalties for training exclusions and absent optional files. Replace the 300-word minimum with a locale and template review. Separate JSON validity from the ability to answer a question. Search documentation favors [useful, original material](https://developers.google.com/search/docs/fundamentals/creating-helpful-content). Fixed lengths are editorial budgets for [titles](https://developers.google.com/search/docs/appearance/title-link) and [descriptions](https://developers.google.com/search/docs/appearance/snippet).

1. Extract headings, paragraphs, lists, table headers and cells, captions, transcripts, footnotes, bylines, publication and revision dates. Preserve the source section, locale, link targets, visibility and exclusions with a stable text hash. Keep boilerplate available but distinct from primary text.
2. Build typed entities with canonical IDs, aliases, subject, attribute, value, unit, qualifying language, source and valid time. Start with exact rules for currencies, billing periods, service areas, versions and dated counts. Compare only like units and effective dates. A monthly per-person price and an annual contract can both be true.
3. Parse JSON-LD arrays, graphs, lists and references. Add Microdata and RDFa where observed. Test Schema.org structure separately from the current [search feature gallery](https://developers.google.com/search/docs/appearance/structured-data/search-gallery) and [visible content policy](https://developers.google.com/search/docs/appearance/structured-data/sd-policies). Keep useful entity markup even when a rich result is unavailable. Never promise a display.
4. Evaluate answer evidence by intent. A comparison needs explicit criteria, scope and trade-offs. A statistic needs a population, timeframe, source, limitations and method. A price needs currency, unit, period and conditions. A how-to needs prerequisites and verifiable steps. A local listing needs an accurate location, hours or service area. These are editorial contracts chosen by the publisher.
5. Queue human review for unsupported claims, missing methodology, contradictory versions, content decay, citation quality, misleading updates and many near-identical pages. Compare query overlap, distinct purpose, conversions and internal paths before recommending consolidation. Do not manufacture statistics, authorship, testimonials, freshness or keyword variants. Review [spam policies](https://developers.google.com/search/docs/essentials/spam-policies).

### Example rule record

Proposed interchange format. The current binary does not consume this file.

```json
{
  "code": "sitemap_noncanonical_member",
  "version": 1,
  "subject": "https://example.org/old/",
  "scope": "url",
  "profile": "public-product-v1",
  "intent": "preferred",
  "state": "fail",
  "confidence": "observed",
  "facts": [
    {"source": "sitemap.xml", "value": "/old/"},
    {"source": "response", "status": 200},
    {"source": "head/link[rel=canonical]", "value": "/new/"},
    {"source": "target", "status": 200, "self_canonical": true}
  ],
  "priority": "review",
  "owner": "publishing",
  "retest": "Check that only the approved destination remains in the sitemap."
}
```

A conflicting signal is observed. Whether to redirect the source depends on editorial purpose. A template-level report should group all instances by emitting component, show affected and tested counts, list any excluded variants, and present one retest. Use deterministic ordering by policy severity, priority cohort, unique reach, observed demand and stable URL. Missing traffic data must never downgrade a critical route.

## Real measurement before simulated answers

| Import | Store and compute | Interpretation guard |
|---|---|---|
| Google Search Console | Ingest the [Search Analytics API](https://developers.google.com/webmaster-tools/v1/searchanalytics/query) with `scope=generativeAi` alongside total performance. The [9 December announcement](https://developers.google.com/search/blog/2026/12/search-console-api-ai-platforms) covers `web`, `webMultimodal` and `discover`, data from 18 May 2026, clicks, impressions and CTR. Keep search type explicit. | No query breakdown or average position for that scope. Leave absent values null. AI observations are [included in total performance](https://developers.google.com/search/blog/2026/06/gen-ai-performance-reports). Never add the subset to the total or infer a query-to-answer link. Rows may be incomplete. |
| Google URL Inspection | Import [indexed version](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect), last crawl, index coverage, robots verdict and selected canonical for a rotating priority sample. | An observation of the indexed copy can predate a deployment. Preserve lag. Do not report a live check from this API. |
| Bing Webmaster Tools | Start with owner exports or recorded observations. Keep [citations, cited pages and sampled grounding queries](https://blogs.bing.com/webmaster/2026/2/Introducing-AI-Performance-in-Bing-Webmaster-Tools-Public-Preview/), [intent and citation share](https://blogs.bing.com/search/2026/6/New-AI-Visibility-Insights-in-Bing-Webmaster-Tools-Intents-Topics-Citation-Share-Compare/) and optional [topic portfolio](https://blogs.bing.com/webmaster/2026/10/introducing-topics-portfolio-beta-in-ai-performance/) separate. | Preserve availability and each provider denominator. Grounding terms are samples. A citation is neither a click nor a rank. Never infer market share across engines. |
| Web analytics and business outcomes | [GA4](https://developers.google.com/analytics/devguides/reporting/data/v1/api-schema) or equivalent landing page, session source, campaigns, sessions, key events and aggregated qualified outcomes. Distinguish branded, unbranded and unclassified where available. | Preserve unknown and direct attribution. Referral stripping, consent, shared links and self-referrals limit inference. A source domain cannot prove citation. Avoid raw user records. |
| Edge and origin logs | Per day, verified provider, route family, status, content type, bytes and freshness lag. Compare policy permission with actual successes, denials, challenge pages, errors and recrawl delay. | Aggregate and redact before storage. Distinguish unverified user agents. A 200 challenge page is not delivered content. |
| Experience | [CrUX](https://developer.chrome.com/docs/crux/api) or first-party field observations, URL/origin, mobile/desktop, coverage and dates. [Good p75 targets](https://web.dev/articles/vitals) are LCP ≤ 2.5 s, INP ≤ 200 ms and CLS ≤ 0.1. | Keep the rolling 28-day window, origin fallback and missing samples explicit. Lab diagnostics and server times cannot establish field INP. |

Use an idempotent key containing property, provider, surface, scope, search type, dataset grain, time window, dimensions, filters and snapshot revision. Keep source timezone, collection date, freshness, completeness and URL mapping version. Store raw provider-level totals separately from page rows, never sum unique users across pages and compute CTR as summed clicks divided by summed comparable impressions. A zero denominator yields unavailable. Keep the local import route when API access is absent.

## A repeatable experiment

**Hypothesis.** Adding a sourced, dated explanation to pages with ambiguous facts improves correct retrieval and downstream usefulness. The [original GEO study](https://arxiv.org/abs/2311.09735) motivates testing. A [critical survey](https://arxiv.org/abs/2607.14035) and [controlled citation study](https://arxiv.org/abs/2605.25517) highlight the limits of fixed contexts, source order and transferable gains. Use these findings to design tests, with provider documentation governing eligibility.

1. Freeze a panel of 30 real, de-identified questions across discovery, comparison, commercial, support and intentionally unanswerable intents. Use three paraphrases per question, a target language/market, acceptable sources, evidence spans, disallowed claims and a reviewer. Hold out a third for validation. Maintain separate locale panels.
2. First run offline against saved content and a publisher-provided search interface when available. Compare an exact keyword baseline to BM25 and then optional hybrid retrieval. Keep retrieval order, citation support and answer accuracy distinct. Compare against hand-labeled answers without generation first.
3. For external estimates use authorized interfaces or human observations with product, model, geography, language, date, search activation, citation URLs and evidence. A model API and its consumer UI are different surfaces. Pre-set a cost ceiling. For example, 30 × 3 phrasings × 3 repeats × 2 surfaces gives 540 observations per wave. Keep failed and rate-limited trials visible. Never silently substitute another model. Treat crawled content as [untrusted model input](https://cheatsheetseries.owasp.org/cheatsheets/LLM_Prompt_Injection_Prevention_Cheat_Sheet.html).
4. Randomize comparable topic clusters where possible, or match on template, locale and pre-period demand. Freeze the primary outcome and guardrail. Check baseline trends. Measure at least four weeks before and after as a starting design, extend for low volume or crawl lag. Record releases, seasonality and provider changes. Never delay a known harmful technical fix to preserve a control.
5. Calculate change for the intervention minus change for the matched group. Report absolute counts, effect, uncertainty resampled by independent question or topic cluster, missing observations and overlapping windows. Treat uncontrolled changes as associations. Require a second reviewer on disputed judgments. Stop if unsupported claims or conversion harm rises.

| Metric | Reproducible denominator |
|---|---|
| Preferred source hit at 3 | Answerable successful retrieval trials with any approved source in the first three / all successful answerable retrieval trials. Report availability over all scheduled trials too. |
| Mean reciprocal rank | Average 1 / rank of the first acceptable source over those trials, using zero for no hit. |
| Observed citation rate | Completed answers citing an owned URL / all completed answers on that surface. Also show search-enabled subset, mentions without links, source URLs and other cited domains. |
| Citation support | Reviewed claim–citation pairs where the page substantiates the claim / all reviewed pairs. Report missing citations separately. |
| Factual accuracy | Correct material claims / reviewed material claims, with contradicted, stale and unverifiable counts. Score correct abstention separately on unanswerable questions. |
| Qualified conversion rate | Attributable sessions with a qualified action / comparable attributed sessions, segmented by channel and landing cohort. Keep the unattributed share visible. |

**A decision rule.** If retrieval improves while factual accuracy drops, stop the rollout. If accuracy improves without search exposure, inspect discovery, indexing and demand. If exposure improves but qualified outcomes do not, inspect intent and the next action. Repeat before claiming durable gains.

## Watch list

- [Search for Agents](https://developers.cloudflare.com/ai-search/how-to/search-for-agents/) and content negotiation merit opt-in retrieval and parity tests. Test that a Markdown response to one client cannot replace HTML for another. Keep authentication, cache variation and language boundaries intact.
- [WebMCP](https://developer.chrome.com/docs/modern-web-guidance/guides/webmcp/webmcp) is experimental. Inspect declarations and test mock journeys only. [IndexNow](https://www.indexnow.org/documentation) can be audited for readiness and submission receipts. Any submission belongs to a separately authorized publishing workflow.
- Version each experiment. Promote a signal into a default only after documented support, reproducible evidence and reviewed false positives. Remove an obsolete rule without losing the original report's meaning.
