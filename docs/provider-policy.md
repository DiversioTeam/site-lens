# Provider policy by URL and purpose

Site Lens checks access, indexing directives and declared content uses for
the seed, priority inventory entries and optional priority URLs. It uses
the [crawl's captured robots policy](crawler-robots.md), the original
page evidence and any settings reported by the owner. It never sends
requests under a provider identity. A decision describes the controls
observed at capture time. Confirm actual visits, indexing, citations and
outcomes independently using the [measurement guide](search-and-ai-measurement.md).

## Configure a review

Add this object to the JSON config, then replace the sample origins,
observations and dates with your own. Owner settings are optional.
Do not put credentials in URLs or in this file.

```json
{
  "provider_policy": {
    "priority_urls": ["https://example.org/guide/start", "https://example.org/pricing/"],
    "preview_date": "2027-03-15",
    "intents": [
      {"prefix": "https://example.org/", "product": "chatgpt", "purpose": "search", "intent": "wanted"},
      {"prefix": "https://example.org/guide/", "product": "chatgpt", "purpose": "training", "intent": "excluded"},
      {"prefix": "https://example.org/", "product": "google_search", "purpose": "grounding", "intent": "wanted"}
    ],
    "controls": [
      {"prefix": "https://example.org/", "source": "google_search_console", "value": "include", "observed_at": "2026-12-10"},
      {"prefix": "https://example.org/guide/", "source": "google_search_console", "value": "inherit", "observed_at": "2026-12-10"}
    ]
  }
}
```

```sh
site-lens --config ./policy.json crawl run https://example.org/ --max-urls 50
site-lens query --run 1 --policy --format json --read-only
site-lens report generate --run 1 --format markdown --read-only
```

Use the run ID printed by the crawl. The JSON output and technical
report include the dated matrix. Human-readable reports show up to 60
rows and put current or preview mismatches first. The complete stored
matrix is in `report.json`. The separate `crawl ai-readiness` command
remains a live single-path robots and guide check.

The combined set permits **250 distinct URLs** per crawl. The seed and
positive-priority inventory URLs count against the same cap. Each URL
and prefix may contain up to 8192 bytes. Intent and control lists each
accept up to 250 entries. The CLI rejects invalid settings before
collection. A priority URL alone never schedules a fetch. Include the
URL through normal crawling or approved sitemap sources if page evidence
is needed.

## Read a decision

An intent applies to a product, purpose and route family. Absolute
prefixes match the same scheme, host and effective port on path segment
boundaries. The longest matching prefix wins. For example, `/guide`
covers `/guide/start` and excludes `/guidebook`. Prefixes cannot include
a query or fragment. The actual escaped path and query participate in
robots matching. Stored provider URLs replace the full query with a
stable opaque digest, and matched rule examples redact the query.

| Product | Purposes | Evidence |
|---|---|---|
| `chatgpt` | `search`, `training`, `user` | [OAI-SearchBot, GPTBot and ChatGPT-User](https://developers.openai.com/api/docs/bots). A user action may fall outside robots conventions and remains unknown even when its robots row is allowed. |
| `claude` | `search`, `training`, `user` | [Claude-SearchBot, ClaudeBot and Claude-User](https://support.claude.com/en/articles/8896518-does-anthropic-crawl-data-from-the-web-and-how-can-site-owners-block-the-crawler). |
| `perplexity` | `search`, `user` | [PerplexityBot and Perplexity-User](https://docs.perplexity.ai/docs/resources/perplexity-crawlers). |
| `google_search` | `search`, `grounding` | [Googlebot and Search Console](https://developers.google.com/search/docs/fundamentals/gen-ai-controls). Search grounding additionally checks snippets and owner evidence. |
| `google_extended` | `training`, `grounding` | [Google-Extended](https://developers.google.com/crawling/docs/crawlers-fetchers/google-common-crawlers) is a policy token for other Google uses. It has no standalone request identity and does not control Search inclusion. |
| `bing` | `search`, `training`, `grounding` | [Bingbot](https://www.bing.com/webmasters/help/bing-webmaster-guidelines-30fba23a) and the dated page and usage preferences described below. |
| `apple` | `search`, `training` | [Applebot and Applebot-Extended](https://support.apple.com/en-us/119829). Applebot can fall back to Googlebot rules. |
| `common_crawl` | `dataset` | [CCBot](https://commoncrawl.org/ccbot) describes collection for a corpus, independently of downstream model use. |

`allowed` means no observed barrier for that purpose. A matching
restriction gives `restricted`. Partial permissions are `limited` and
require review. An unobserved origin, missing page evidence for a
page-dependent decision or unavailable policy gives `unknown`. A known
restriction can still be reported without other evidence. The matrix
does not establish any provider's private cache state.

| Owner intent | Allowed | Restricted |
|---|---|---|
| `wanted` | matches | unexpected_denial |
| `excluded` | unexpected_permission | matches |
| `unspecified` or absent | review | review |

Unknowns retain an unknown verdict. A deliberate training opt-out
and an absent optional `llms.txt` do not reduce health. The matrix is a
separate audit surface and contributes no additional score penalties.

## Account observations and date simulations

- `google_search_console` accepts `include`, `exclude` or `inherit`.
  Use the [property settings](https://support.google.com/webmasters/answer/16908024?hl=en)
  to verify the value. An inherited child requires an observed parent
  on the same origin. If a parent is missing or outside scope, record
  the verified effective setting directly for the relevant origin.
- `bing_webmaster_tools` accepts `allow`, `disallow` or
  `disallowextended` for an eligible temporary transition setting.
  Use `recrawled` only with independent confirmation that the new page
  preference was processed. Record the actual observation date between
  15 December 2026 and 29 September 2027 inclusive.
- All dates are UTC calendar dates. Owner evidence more than 30 days
  old or dated after capture cannot establish permission. This is the
  local freshness policy. Preview holds evidence and freshness fixed at
  capture while changing the preference rules at `preview_date`.
- Google [announced planned support](https://developers.google.com/search/blog/2026/10/ai-training-control)
  for a [shared AI training signal](https://datatracker.ietf.org/doc/html/draft-kelley-aipref-training-preference-signal-01).
  A 2027 or later preview simulates a named `__usage_ai-training`
  opt-out when the site has no explicit Google-Extended group. The
  simulation date is a local scenario, not a confirmed launch date.
  Wildcard groups cannot create a shared training preference.
- The [Microsoft transition](https://blogs.bing.com/search/2026/10/your-content-your-choice-clearer-preferences-for-training-and-grounding/)
  starts 1 February 2027. A new preference observed on the origin
  supersedes the [legacy controls](https://blogs.bing.com/webmaster/2023/9/Announcing-new-options-for-webmasters-to-control-usage-of-their-content-in-Bing-Chat/).
  Until then, `noarchive` restricts use and `nocache` limits use to
  metadata. From 1 March 2027 legacy preferences retire. Page training
  overrides the shared preference. Grounding is independent, with
  `disallowextended` limited to Microsoft-operated experiences. For
  legacy pages, an unverified transition during this period gives an
  unknown result. Temporary settings expire upon verified recrawl or
  30 September 2027. A crawl sample may miss preferences on other pages.

The run stores registry definitions, version, SHA-256 fingerprint,
source references, review date, matched evidence and both decision sets.
Read-only replay preserves them. Runs without this snapshot have no
provider matrix. Recheck upstream guidance by the review date and bump
the registry version for any interpretation change. Update dated
fixtures at the same time.

```sh
go test -race ./pkg/seo ./internal/crawl ./internal/extract ./internal/adapter ./internal/report ./internal/storage
```
