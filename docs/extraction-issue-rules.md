# Extraction issue rules

Issue rules turn saved crawl facts into explainable findings.

They do **not** fetch pages, parse HTML, call AI, or mutate the crawl frontier.
They only answer:

```text
"Given the facts we already stored for this run, which deterministic issues exist?"
```

## How this doc fits with the other extraction docs

Think of the three docs in this area as one mini-guide:

```text
1. docs/extraction-pipeline.md
   -> where issue rules sit in the full crawl/extract/store flow

2. docs/extraction-issue-rules.md
   -> which deterministic findings exist and how reruns behave

3. docs/storage-json-payloads.md
   -> how stored rich payloads and additive DB backfills work
```

If a rule uses stored facts you do not recognize yet, jump back to
`docs/extraction-pipeline.md` first.

## Product model: SEO controls with evidence

Site Lens issue rules should feel like controls in a GRC product such as Vanta,
Drata, or Secureframe:

```text
rule definition
  -> what this control checks
  -> why it matters
  -> how to fix it
  -> which stored facts are evidence

issue row
  -> this specific page failed this control in this run

rerun
  -> retest all controls, one control, one page, or one control for one page
```

That model keeps findings actionable. A report should not just say
`missing_h1`; it should be able to explain what failed, why it matters, and what
the user should change before rerunning the control.

## First principle

A page problem should be reproducible from stored facts.

```text
HTTP bytes ──▶ extraction facts ──▶ issue rules ──▶ persisted findings
             (what is true)       (what matters)   (what reports show)
```

Why this order matters:

- Fetching can fail or return non-HTML.
- HTML extraction can be partial on malformed pages.
- Issue rules should be deterministic and re-runnable.
- Reports need to explain **which rule version** produced a finding.
- Future AI analysis should build on confirmed facts, not replace them.

## Boundary shape

Crawling and issue analysis are adjacent steps, not one tangled package:

```text
cmd/site-lens
    │
    ├─ crawl.Orchestrator
    │     └─ adapter.CrawlStore ──▶ storage saved_pages / links
    │
    └─ adapter.IssueRunner
          ├─ pages, links, attempts and optional site check from this run
          ├─ extract.IssueRuleEngine.AnalyzeRun
          │     └─ page and site facts ──▶ []seo.DetectedIssue
          └─ storage replace helper
                ├─ exact version replace
                └─ family replace for extraction-issues-v*
                       │
                       ▼
                  issues + issue_evaluations
```

The important boundary rule is:

```text
internal/extract does not import internal/storage
internal/crawl does not import internal/extract or internal/storage
```

The adapter maps storage rows into `extract.IssuePage` outside the rule engine.
That keeps rules easy to test and avoids hidden database reads.

## Stored results and replay

The crawl refresh and read-only replay use the same evaluator, with the
original run year as the freshness reference. A site observation must match
both the site and run. A standalone check or a check from a different run
cannot fill a missing snapshot. A run with no saved HTML pages may still
have site findings.

- A full refresh writes findings and evaluation metadata in one transaction,
  including when all rules pass. An empty result with recorded metadata keeps
  its original version in reports.
- A URL selector retests page findings only, even when the same URL identifies
  the origin. Use `--rule llms_txt_missing` without `--url` to retest a site
  control. A site-specific retest requires a matching site snapshot.
- A scoped refresh alone produces `partial (...)` provenance. A refresh
  covering different versions produces `mixed (...)` until a full refresh
  replaces the family.
- A legacy database may have neither findings nor evaluation metadata.
  In that case reports evaluate the available facts in memory. Explicit
  `--re-eval` always uses current rules. Both paths avoid network requests and
  database writes. Use `--read-only` to skip migrations when opening the file.

## How callers use it

Most callers should use the adapter runner:

```go
result, err := adapter.NewIssueRunner(db).Run(ctx, runID)
if err != nil {
    return err
}
fmt.Printf("%d issues stored with %s\n", result.IssuesInserted, result.RuleVersion)
```

The runner does the boundary mapping for you:

```text
storage.SavedPage ──▶ extract.IssuePage ──▶ seo.DetectedIssue ──▶ storage
```

Do **not** put that logic in `internal/crawl`: crawl owns fetching/scheduling,
not concrete extraction or storage imports.

## CLI usage

A successful `crawl run` now refreshes deterministic issues automatically after
crawl completion:

```bash
site-lens crawl run --max-urls 25 --depth 1 https://example.com
```

The post-crawl path is:

```text
crawl completed
      │
      ▼
saved_pages already stored
      │
      ▼
adapter.IssueRunner.Run(run_id)
      │
      ├─ load saved pages, links, attempts and any run-bound site check
      ├─ run extraction-issues-v27
      └─ replace stored deterministic findings
```

Inside that final step, the storage behavior is now intentionally split into
two ideas:

```text
exact replace
  ReplaceIssuesForRunVersion(run_id, rule_version, issues)
  -> good for "rerun this exact version"

family replace
  ReplaceIssuesForRunVersionFamily(run_id, "extraction-issues-v", current_version, issues)
  -> good for "show one current extraction issue set for this run"
```

The `"extraction-issues-v"` input is a literal family prefix, not a raw SQL
pattern. In other words, callers describe the family in domain language and the
storage helper adds the SQL wildcard behavior itself.

Why run it automatically:

- A completed crawl immediately has report-facing findings.
- The issue rows are reproducible from stored facts.
- Replacing by rule version means reruns do not duplicate rows.
- When the extraction issue family version changes (for example v4 → v5),
  the runner replaces the whole `extraction-issues-v*` family atomically for
  that run so current surfaces do not accumulate stale deterministic
  duplicates.

To refresh all deterministic issues for an existing run:

```bash
site-lens crawl issues --run 1
```

To retest one control, one page, or one control for one page:

```bash
site-lens crawl issues --run 1 --rule missing_h1
site-lens crawl issues --run 1 --rule missing_image_alt
site-lens crawl issues --run 1 --rule html_lang_missing
site-lens crawl issues --run 1 --url https://example.com/about
site-lens crawl issues --run 1 --rule missing_h1 --url https://example.com/about
```

Scoped reruns still evaluate stored facts, not live HTML. Re-crawl first if the
page changed on the site and the saved facts need to be refreshed. A scoped
`--url` must match a saved page in the run; Site Lens refuses unknown page URLs
instead of deleting evidence for a typo.

Example output shape:

```text
Deterministic issue analysis for run 1
  State:          completed
  Rule version:   extraction-issues-v27
  Pages scanned:  12
  Issues found:   7
  By severity:
    warning  2
    info     5
  By category:
    SEO             5
    Content         2
  By issue code:
    canonical_missing                3
    missing_meta_description         2
    thin_content                     2
```

Inspect stored rows directly while developing:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, severity, category, rule_version from issues where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select rule_version, count(*) from issues where run_id = 1 group by rule_version order by rule_version;"
```

That second query is especially useful after a rule-version bump. It answers a
very practical question:

```text
Did this run keep exactly one current extraction-issues-v* family version?
```

## Eligibility gate

Not every URL belongs in metadata/content issue rules.

The engine evaluates only pages that pass this gate:

```text
IssuePage
  ├─ run_id > 0
  ├─ url is not empty
  ├─ status_code is 2xx
  └─ content_type is HTML
       ├─ text/html
       └─ application/xhtml+xml
```

Skipped inputs include:

- DNS failures
- timeouts
- robots-denied URLs
- 404/500 responses
- PDFs/images/CSS/JS
- rows without a URL or run ID

This avoids noisy findings like "missing title" on a failed URL attempt or a PDF.

## Rule catalog

The rule catalog lives in `internal/extract/issues.go` as typed
`seo.IssueRuleDefinition` values. Each rule has:

```text
code             stable identifier stored on issues.issue_code
title            short human-readable name
severity/category report grouping fields
summary          what failed
why_it_matters   user-facing reason
how_to_fix       remediation checklist
evidence_fields  saved facts used to explain/retest the rule
```

Version 27 looks at more of a page: a link with an empty address, an element
with `role="button"` and old `http://` links of an HTTPS site. Names from
scripts and style rules count, invisible characters do not, and 401 and 403 are
no longer broken. See the [rule lifecycle](rule-lifecycle.md#version-27).

Use the CLI to inspect available controls:

```bash
site-lens crawl rules
site-lens crawl rules --rule missing_h1
```

Why this matters:

```text
adding a detector without remediation text
  -> creates an issue users cannot confidently resolve

adding a catalog entry with evidence fields
  -> creates a control that can be shown, explained, fixed, and rerun
```

## Current rule set

Version 26 adds `meta_refresh_redirect`. When the first valid HTML refresh
sends visitors elsewhere within ten seconds, the saved page gets one warning.
Replace the refresh with a 301 or 308 redirect. Crawl again to check the
destination. A reload or a change of fragment alone keeps the usual checks.
Old captures without a recorded target keep their page checks.

The table gives the default severity. The following checks use page evidence.

- `template_variable_leak` is an error only in the title, description,
  `og:title` or `og:description`. A match in a heading is a warning.
  A sign of a script template, such as `v-show`, `ng-model`, `x-data` or
  an app root, suppresses `{{…}}` in headings if a script runs on the page.
  Metadata stays in view.
  Body text is not checked, because a page may explain the syntax.
- `main_landmark_missing` is informational without navigation. Look for
  a navigation element or role, header links, or a list with more than
  five links before the content starts.
- A search exclusion is informational unless it affects the starting page
  or more than half the saved content pages. Check both the page and its
  response headers before removing an intentional exclusion.
- `page_alias` counts addresses open to search that show the same page. The full
  body text, title, description and images must agree. Addresses that each name
  a different preferred address stay separate. Text shorter than 20 words is no
  evidence, because pages built by a script often share a short notice.
  It lists up to ten. Directory indexes and agreed preferred addresses
  still count as one page without an extra warning.

- `script_only_content` reports a page that arrives with scripts but without
  text, links or images. Findings about its text, title or headings are left
  out, because scripts can add them later. If this is true of most pages,
  the report gives no score. Site Lens does not run scripts by default.
- An image of at most one pixel, or a fixed and fully transparent one, needs
  no text description. A missing main area is information when one of the
  first five links skips to the content or no more than five links form a menu.
- `meta_refresh_loop` is an error for pages that forward in a circle.
- `ai_search_crawler_blocked` is information when robots.txt has a group for
  each blocked service. A block that comes from the wildcard group is a warning.
- `multiple_titles` replaces `missing_title` and the length checks when a page
  head holds different titles.
- `answer_readiness_weak` counts words in the main area, or in the body without
  menus, site headers, footers, sidebars and cookie notices. Several main
  headings count as subheadings.
- An unnamed checkbox that only opens a menu is not a form field. An empty link
  that a sharing service fills in needs no name.
- `template_variable_leak` also reads image descriptions that hold nothing else.
- `missing_image_alt` covers images that load late, such as `data-lazy-src`.

Version 23 reads names from text, image descriptions and ARIA labels.
The first named main heading supplies the saved H1. Hidden headings do
not change the outline. Check the result in a browser if scripts or
stylesheets change the page. Links starting with the path
`/cdn-cgi/l/email-protection` count alongside ordinary mail links in
`accessibility.email_links`. They need a script to open the email address.

A generic `noindex` instruction in the page or response excludes it from
search checks and duplicate groups. These include preferred addresses,
title length, descriptions, short text, answer readiness, structured data
and link previews. Missing titles still affect browser tabs. Restrictions,
accessibility problems and broken links remain visible.

Version 15 uses `unlabelled_link_element` alone when the page has a link
name check. It accepts link text, image alt text, a title, an ARIA label,
a reference to text on the page or an SVG title. A missing or blank label
target does not count. Give each unnamed link a name and crawl again.
Rechecking saved counts cannot resolve old references or test visibility.
For older pages without a name check, `empty_anchor_text` still flags
internal text links with no stored text. Check those by hand.

Rule version `extraction-issues-v27`

| Code | Category | Severity | Check |
|---|---|---|---|
| `missing_title` | SEO | warning | Missing title tag |
| `title_too_short` | SEO | info | The title is short |
| `title_too_long` | SEO | info | The title is long |
| `template_variable_leak` | SEO | error | Unfinished template text |
| `stale_year_in_title` | SEO | info | Stale guide year in title tag |
| `missing_meta_description` | SEO | warning | Missing meta description |
| `meta_description_too_short` | SEO | info | The description is short |
| `meta_description_too_long` | SEO | info | The description is long |
| `missing_h1` | SEO | warning | Missing H1 |
| `multiple_h1` | SEO | warning | Multiple H1 headings |
| `html_lang_missing` | Accessibility | warning | HTML lang attribute is missing |
| `viewport_missing` | Mobile | warning | Viewport meta tag is missing |
| `charset_missing` | Technical | warning | Character encoding is missing |
| `og_title_missing` | Social | info | Open Graph title is missing |
| `og_description_missing` | Social | info | Open Graph description is missing |
| `og_image_missing` | Social | info | Open Graph image is missing |
| `twitter_card_missing` | Social | info | Twitter card is missing |
| `broken_internal_link` | SEO | warning | Broken internal link |
| `internal_link_to_redirect` | SEO | info | Internal link points to a redirecting URL |
| `empty_anchor_text` | Accessibility | warning | Internal link has empty anchor text |
| `internal_link_to_noncanonical_url` | SEO | info | Internal link points to a non-canonical URL |
| `missing_image_alt` | Accessibility | warning | Image alt attribute is missing |
| `noindex_robots_meta` | SEO | warning | Page is marked noindex |
| `x_robots_noindex` | SEO | warning | HTTP response prevents indexing |
| `nosnippet` | SEO | info | Search snippets are restricted |
| `canonical_cycle` | SEO | warning | Canonical loop |
| `canonical_target_chain` | SEO | warning | The preferred address names another page |
| `canonical_target_redirect` | SEO | warning | The preferred address redirects elsewhere |
| `canonical_target_return` | SEO | warning | The preferred address redirects back to this page |
| `canonical_target_broken` | SEO | warning | Broken canonical destination |
| `invalid_hreflang` | SEO | warning | Invalid language tag |
| `canonical_missing` | SEO | info | Missing canonical URL |
| `canonical_invalid` | SEO | warning | Invalid canonical URL |
| `canonical_conflict` | SEO | warning | Conflicting canonical destinations |
| `canonical_points_to_different_url` | SEO | info | Canonical URL points to a different page URL |
| `canonical_host_differs` | SEO | info | Canonical URL uses a different host |
| `thin_content` | Content | info | Thin content |
| `meta_refresh_redirect` | Technical | warning | The page forwards with an old method |
| `meta_refresh_loop` | Technical | error | The page forwards in a circle |
| `page_alias` | SEO | warning | The same page has several addresses |
| `duplicate_title` | Content | warning | Duplicate title |
| `duplicate_meta_description` | Content | warning | Duplicate meta description |
| `duplicate_content_normalized` | Content | warning | Duplicate normalized content |
| `structured_data_missing` | AI/GEO | info | Structured data is missing |
| `jsonld_invalid` | AI/GEO | warning | Invalid JSON-LD structured data |
| `raw_markup_pollution` | AI/GEO | warning | Unrendered shortcode or encoded markup in visible text |
| `answer_readiness_weak` | AI/GEO | info | Weak answer-engine structure |
| `main_landmark_missing` | Accessibility | warning | Main landmark is missing |
| `multiple_main_landmarks` | Accessibility | warning | Multiple main landmarks |
| `heading_level_skip` | Accessibility | warning | Heading hierarchy skips a level |
| `multiple_titles` | SEO | warning | The page has more than one title |
| `script_only_content` | SEO | warning | The page shows no content without scripts |
| `unnamed_button` | Accessibility | warning | Button has no accessible name |
| `placeholder_only_field` | Accessibility | info | A field has only a hint |
| `unlabelled_form_field` | Accessibility | warning | Form field has no label |
| `unlabelled_link_element` | Accessibility | warning | Link element has no accessible name |
| `search_crawler_blocked` | SEO | warning | Search crawler blocked by robots.txt |
| `ai_search_crawler_blocked` | AI/GEO | warning | AI search crawler blocked by robots.txt |
| `ai_training_crawler_blocked` | AI/GEO | info | AI training crawler blocked by robots.txt |
| `llms_txt_missing` | AI/GEO | info | /llms.txt file is missing |

### Check a successful response for HTML fallbacks

Run `site-lens crawl ai-readiness https://example.org/ --format json`
with an authorized origin. An application may send the home page for
every unknown path. The HTTP status and byte count can look healthy.
Read `llms_txt_status` for the original address. A redirect to a path
other than another `llms.txt` counts as missing, as does an HTML response.
Check `llms_txt_kind` for `html`, `empty`, `non_text` or `partial`.
Only a successful, nonempty `text` observation can verify a previous
missing-guide repair. This heuristic checks the opening document markup
and text encoding. It does not validate the guide's accuracy or usefulness.

If `robots_has_html` is true, inspect the origin fallback and any proxy
that prepends directives. The crawler still evaluates the recorded rules.
The optional guide does not affect scores. A historical byte count alone cannot confirm a repair.

### Length checks

Length rules use display width after whitespace cleanup. Wide and full-width
letters count twice. Combining accents add no width. When spaces cannot
identify words reliably, the report says words were not counted. The
database stores a null word count for these pages. Show the median only when at least half
the pages were counted. A length detail can read
`length 248 (129 characters, wide ones count double)`. Empty fields are handled by `missing_title` / `missing_meta_description` and do not
also emit length issues.

Default thresholds:

```text
DefaultTitleTooShortMin = 12
DefaultTitleTooLongMax = 70
DefaultMetaDescriptionTooShortMin = 20
DefaultMetaDescriptionTooLongMax = 180
DefaultDuplicateContentMinWordCount = 50
```

## Metadata and social presence rules

### Index and preview restrictions

Site Lens evaluates generic `robots` meta tags and the final successful
response's `X-Robots-Tag` fields. It uses the first stored HTML response for
each destination. Redirects and prior retries keep their own headers in
history. An agent prefix applies through the end of that header field. Named
agent rules remain available in the original evidence for separate review.
See the [robots directives reference](https://developers.google.com/search/docs/crawling-indexing/robots-meta-tag).

- `noindex` and `none` exclude indexing. A repeated `index` cannot undo
  those restrictions. `max-image-preview: none` affects images only.
- `nosnippet` and `max-snippet:0` exclude text snippets. The rule reports
  one finding with all matching source types. A page excluded from indexing
  by both sources has one `noindex_robots_meta` finding with both sources.
- The report counts HTML and non-HTML resources separately. For a PDF or
  another asset, inspect `query --run 1 --status 2xx --format json`. The
  attempt flags describe the terminal headers only. An absent or failed
  observation has `directives_observed=false`. A blocked URL has no verdict.
- Older runs without response history can still supply meta restrictions.
  A lack of observed exclusions cannot prove that a search engine indexed
  the page.

### Per-URL decisions

```bash
site-lens query --run 1 --indexing --url-contains /guide --format json --read-only
```

The JSON view includes all matched documents up to the requested limit.
Each decision has the original run timestamp in UTC, the observed crawl
outcome, generic index and preview controls, canonical declarations,
passage ranges and separate Googlebot, Googlebot-News and Bingbot results.
A page-level decision is independent of the publisher's account settings
or the provider's actual index. A blocked or failed fetch leaves both
directive states unknown. Old snapshots with incomplete evidence can
establish an observed restriction but cannot prove unrestricted access.

- A directive carries its source, one-based position in `meta_tags_json` or the
  last response's `X-Robots-Tag` list, agent and parsed token. Invalid limits,
  dates and preferences carry an error. Generic restrictions apply alongside
  named restrictions. Site Lens uses the smallest nonnegative text limit.
  `-1` requests an unlimited snippet, a positive limit gives `limited` and
  zero gives `restricted`.
- [Google search directives](https://developers.google.com/search/docs/crawling-indexing/robots-meta-tag)
  include `unavailable_after`. The generic and Google views mark a restriction
  from the earliest valid expiry, evaluated against the run's creation time.
  Date-only input starts at midnight UTC. Explicit time offsets take priority.
  The Bing view leaves this Google-specific expiry out. The news view applies
  Googlebot restrictions and additional Googlebot-News restrictions.
- `data-nosnippet` contributes a `partial` preview when a nonempty marked
  range exists without a stronger document limit. Generic and Google views
  use span, div and section. [Bing supports additional elements](https://blogs.bing.com/webmaster/2025/10/Bing-Introduces-Support-for-the-data-nosnippet-HTML-Attribute/).
  The attribute's presence counts even with value `false`. Ranges reference
  UTF-8 bytes in the full cleaned text before storage truncation, including
  the start and excluding the end. No excerpt is copied into the decision.
- The Bing view records `noarchive`, `nocache` and the declared page-level
  [training and grounding controls](https://blogs.bing.com/search/2026/10/your-content-your-choice-clearer-preferences-for-training-and-grounding/).
  The provider policy view handles activation dates and owner intent.

### Other metadata

The newest Wave-1 rules follow a simple first principle:

```text
if the extractor already stored a page-level fact
  -> the rule should evaluate that stored fact directly
  -> not reparse HTML
  -> not read loose JSON inside the rule engine
```

Current examples:

```text
saved_pages.lang              -> html_lang_missing
saved_pages.viewport          -> viewport_missing
saved_pages.charset           -> charset_missing
saved_pages.og_tags_json      -> og_title_missing / og_description_missing / og_image_missing
saved_pages.twitter_tags_json -> twitter_card_missing
links + url_attempts + saved_pages.canonical_url
                            -> broken_internal_link / internal_link_to_redirect / empty_anchor_text / internal_link_to_noncanonical_url
```

Why these rules are good early controls:

- high value across almost every site
- easy to explain to non-technical users
- deterministic from stored facts
- easy to rerun after a page fix

The social rules intentionally ask one simple question:

```text
does this stored key have at least one meaningful value?
```

That matters because social payloads are stored as typed maps of string arrays,
not one scalar string per key. For example:

```text
og:image -> may contain more than one value
```

The lookup is intentionally case-insensitive:

```text
og:title
OG:TITLE
Og:Title
  -> all count as the same stored key for presence checks
```

Why do that at all if the extractor already lowercases keys?

```text
current extractor payloads are normalized
but older local DB rows or imported payloads may drift
```

A deterministic presence rule should still answer the user-facing question
correctly:

```text
"Is there a meaningful stored value for this social key?"
```

not:

```text
"Did the payload use the exact preferred key casing?"
```

Quick inspection commands:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, lang, charset, viewport, og_tags_json, twitter_tags_json from saved_pages where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, severity, details from issues where run_id = 1 and issue_code in ('html_lang_missing','viewport_missing','charset_missing','og_title_missing','og_description_missing','og_image_missing','twitter_card_missing') order by id;"
```

## Wave 2A link-health rules

The first link-health slice is still deterministic, but it is not page-local in
storage shape. The adapter now hydrates link edges with exact target-state facts
before the rule engine runs:

```text
links.target_url
  + latest exact url_attempts outcome for that target URL
  + exact saved_pages.canonical_url for that target URL when present
  -> IssuePage.OutboundLinks
  -> page-level link-health findings on the source page
```

Current Wave 2A rules:

```text
broken_internal_link
  -> internal target has a known broken outcome in this run
     (an old http:// link of an https:// page counts by its https:// address)
     (HTTP 4xx except 401, 403 and 429, HTTP 5xx except 503 with a valid Retry-After, or a stored fetch error)

internal_link_to_redirect
  -> internal target returned 3xx in this run (old http:// links as above)

empty_anchor_text
  -> non-image internal link has no meaningful stored anchor text

internal_link_to_noncanonical_url
  -> exact target saved page exists and its own canonical points elsewhere
```

Important fail-closed semantics:

- unknown/unattempted internal targets are not called broken yet
- image-placement links are excluded from `empty_anchor_text` until richer
  image-link accessibility evidence exists
- noncanonical-link checks use URL identity rules that preserve distinct
  subdomains and query order while ignoring host case and fragments

Quick inspection commands:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select source_url, target_url, anchor_text, placement, is_internal from links where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, status_code, error_type, redirect_chain_json from url_attempts where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, severity, details from issues where run_id = 1 and issue_code in ('broken_internal_link','internal_link_to_redirect','empty_anchor_text','internal_link_to_noncanonical_url') order by id;"
```

## Image alt rule

`missing_image_alt` uses stored `saved_pages.images_json` facts that already come
from deterministic extraction.

What it checks:

```text
image URL present
  + alt attribute explicitly known to be missing
  -> missing_image_alt
```

Why the rule is written that way:

```text
<img alt="">   -> explicit empty alt, often intentional for decorative images
<img>          -> alt attribute missing
old payload    -> unknown whether alt existed at all
```

A deterministic rule should not guess. So Site Lens stores both:

```text
image.Alt      -> the extracted alt text value
image.HasAlt   -> whether the alt attribute was present in HTML
```

Then the rule becomes simple and reproducible:

```text
HasAlt=true   -> do not call it missing_image_alt here
HasAlt=false  -> missing_image_alt
HasAlt=nil    -> skip legacy/unknown payloads
```

The finding details include the count of affected images plus a few example
image URLs so a user can verify the exact stored evidence before rerunning the
control. Explicit decorative images with `alt=""` are not flagged; older stored
image payloads without alt-presence metadata also fail closed and are skipped.

Quick inspection commands:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, images_json from saved_pages where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, details from issues where run_id = 1 and issue_code = 'missing_image_alt' order by id;"
```

## Canonical comparison rule

HTML links resolve against the document base. HTTP Link references resolve
against the response URL. Each declaration records its source, redacted
input, resolved URL or reason for rejection. See [canonical guidance](https://developers.google.com/search/docs/crawling-indexing/consolidate-duplicate-urls)
and [HTTP web linking](https://www.rfc-editor.org/rfc/rfc8288.html).
A later valid value never hides an earlier malformed declaration. Multiple
valid destinations produce a single `canonical_conflict` without selecting a
winner. Otherwise a malformed declaration produces `canonical_invalid`.
Only a complete absence of declarations can produce `canonical_missing`.
Repeated equivalent values are retained as corroborating evidence.

`canonical_points_to_different_url` is intentionally conservative.

It does **not** say the canonical is wrong. It says:

```text
stored page URL != stored canonical URL
after shared normalization
on the same host
```

Current URL identity ignores host case, default ports and fragments. It
preserves `www.`, repeated slashes, encoded separators and query parameter
order because these may identify distinct destinations.

So this rule is best read as:

```text
"Review this canonical choice; it points to a different preferred URL."
```

That keeps the rule explainable without overclaiming on cases such as deliberate
canonicalization, syndicated content, or variant pages.

There is also a narrower companion rule:

```text
canonical_host_differs
  -> page URL host != canonical URL host
  -> after shared normalization
```

Why split it out:

```text
different path on same host     -> useful review signal
same path on different host     -> bigger ownership/preference signal
```

So Site Lens emits these as separate informational findings instead of stacking
both controls on the cross-host case.

That separation makes future reporting and prioritization clearer.

Quick inspection commands:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, canonical_url from saved_pages where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, severity, details from issues where run_id = 1 and issue_code = 'canonical_points_to_different_url' order by id;"
```

## H1 rules

H1 rules use two stored facts:

```text
saved_pages.h1        -> first non-empty H1 text
saved_pages.h1_count  -> number of non-empty H1 elements found during extraction
```

Why store both?

```text
reports need a display heading        -> h1
rules need to know if there were many -> h1_count
```

The rules stay separate:

```text
h1 == ""        ──▶ missing_h1
h1_count > 1    ──▶ multiple_h1
h1_count == 0   ──▶ do not infer multiple headings from old/unknown data
```

Older local databases get `h1_count` through the same small additive backfill
path used for `content_signals_json`, so current code can read/write the field
without manual SQLite edits.

Debugging H1 findings is intentionally simple because the rule uses scalar
stored facts:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, h1, h1_count from saved_pages where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, issue_code, details from issues where run_id = 1 and issue_code in ('missing_h1', 'multiple_h1') order by id;"
```

Expected mental model:

```text
h1=""                 -> missing_h1
h1="Pricing", count=1 -> no H1 issue
h1="Pricing", count=2 -> multiple_h1 with details h1_count=2
```

## Thin-content fallback

Text extraction may return no usable body text. That can mean several things:

```text
empty page
JS-only page
malformed HTML
content hidden in unsupported markup
extractor limitation
```

An observed empty body on a page open to search is a warning. Otherwise
the short text hint requires evidence of text:

```text
word_count > 0 OR text_hash != ""
```

Version 14 skips this check for unsupported word segmentation and
character-based token counts. For eligible pages, [locale and template
thresholds](locales.md) can override the default. A zero template
threshold disables this review. Without an override the default is

```text
DefaultThinContentWordThreshold = 300
```

This means:

```text
no text signal       ──▶ do not call it thin yet
42 extracted words   ──▶ thin_content (info)
500 extracted words  ──▶ no thin_content
```

Future rules can add a separate "text extraction unavailable" issue if we store
an explicit extraction status.

## Duplicate detection is grouped, not pairwise

Duplicate title/meta-description/content rules should not compare every page to
every other page.

Instead, they normalize a comparable key and group pages once:

```text
" Shared   Title " ──▶ "shared title"
"shared title"     ──▶ "shared title"
"Unique"           ──▶ "unique"

content_signals_json.normalized_token_hash ──▶ "abc123..."
```

Visual model:

```text
eligible saved pages
      │
      ├─▶ title key                ─▶ map[key][]pages
      ├─▶ meta description key     ─▶ map[key][]pages
      └─▶ normalized content hash  ─▶ map[key][]pages
                                      │
                                      ▼
                             groups with count > 1
                                      │
                                      ▼
                         emit issues back in page order
```

Then any group with more than one eligible page emits a duplicate issue for each
page in that group.

The normalized-content duplicate rule has extra preconditions:

```text
eligible HTML page
  + text signal exists (word_count > 0 OR text_hash != "")
  + word_count >= DefaultDuplicateContentMinWordCount
  + content_signals_json.normalized_token_hash is a SHA-256 hex value
```

Those gates keep empty pages, tiny shared boilerplate, and malformed stored
fingerprints from being reported as full-page duplicate content.

Why this matters:

```text
O(n) grouping beats O(n²) pairwise string similarity
```

This keeps the deterministic duplicate pass cheap and predictable while still
using the stored content-signal payload produced during extraction.

### Debugging duplicate-content findings

The finding details include the fingerprint and a few example URLs. If you need
to reproduce a group, inspect the stored page facts directly:

```bash
sqlite3 ~/.site-lens/site-lens.db \
  "select normalized_url, word_count, text_hash != '', content_signals_json from saved_pages where run_id = 1 order by id;"

sqlite3 ~/.site-lens/site-lens.db \
  "select url, details from issues where run_id = 1 and issue_code = 'duplicate_content_normalized' order by id;"
```

What you should see conceptually:

```text
same valid normalized_token_hash
  + enough words
  + text_hash or word_count signal
  -> duplicate_content_normalized rows for every page in the group
```

## Storage semantics

Issues are stored as report facts:

```text
issues
  ├─ run_id
  ├─ page_id (optional, points at saved_pages)
  ├─ url
  ├─ severity
  ├─ category
  ├─ issue_code
  ├─ issue_title
  ├─ details
  └─ rule_version
```

For deterministic reruns, prefer the helper that matches the storage policy
you want:

```go
inserted, err := db.ReplaceIssuesForRunVersion(runID, engine.RuleVersion, issues)

inserted, err := db.ReplaceIssuesForRunVersionFamily(
    runID,
    "extraction-issues-v",
    engine.RuleVersion,
    issues,
)
```

That operation does this atomically:

```text
DELETE existing issues for (run_id, rule_version)
INSERT replacement issues
RECORD evaluation scope and rule version, even for zero rows
COMMIT
```

Why replace by rule version:

- Re-running the same deterministic rules should not duplicate findings.
- The storage helper is exact by version and stays reusable for callers that
  want that behavior.
- The higher-level `adapter.IssueRunner` upgrades that to a family-level
  replace for `extraction-issues-v*`, because current CLI/admin/report surfaces
  are meant to show one current deterministic issue set per run.
- The family-level replace is atomic, so a failed insert does not leave the run
  with both the old family rows deleted and the new rows missing.

Visual summary:

```text
ReplaceIssuesForRunVersion
  -> exact key replacement
  -> useful when multiple versions should coexist intentionally

ReplaceIssuesForRunVersionFamily
  -> family replacement
  -> useful when one current family version should own the run view
  -> family prefix is literal application text, not a caller-supplied SQL pattern

ReplaceIssuesForRunVersionFamilyScope
  -> scoped family replacement
  -> useful when a user reruns one control/page after a fix
  -> deletes only matching issue_code and/or url evidence before inserting results
```

## Storage validation

`internal/storage/issue.go` validates issue payloads before insert.

Required fields:

```text
run_id > 0
url != ""
issue_code != ""
issue_title != ""
severity is one of: error, warning, info
category is one of: SEO, Technical, Content, Mobile, Accessibility, Social, Performance, AI/GEO
page_id is nil or > 0
```

This is intentionally strict. Invalid issue rows become confusing report data,
so storage rejects them early.

## Fixtures for rule tests

Issue-rule fixtures live beside extractor fixtures in `testdata/html/`; see
`testdata/html/README.md` for the fixture map and naming guidance:

```text
missing-title.html
noindex.html
canonical-invalid.html
```

Use these when the rule depends on real extraction behavior:

```text
HTML fixture ──▶ extractor facts ──▶ IssuePage ──▶ issue rule
```

Use small inline `IssuePage` values when the test is only about rule-engine
grouping or eligibility logic.

## How to add a new rule

Use this checklist:

1. Decide eligibility first.
2. Add or reuse a stable issue-code constant in `internal/extract/issues.go`.
3. Add a `seo.IssueRuleDefinition` catalog entry with:
   - severity/category
   - plain-language summary
   - why it matters
   - remediation steps
   - evidence fields
4. Add or map the stored facts needed by the detector (`IssuePage`, adapter
   mapping, storage/backfill if needed).
5. Make the issue detail string specific and measurement-based.
6. Add tests for:
   - catalog metadata exists
   - rule fires
   - rule does not fire
   - non-eligible pages are skipped
   - scoped reruns behave correctly if the rule has special grouping behavior
7. Update this doc and `docs/extraction-pipeline.md` if behavior changes.
8. Bump `DefaultIssueRuleVersion` if reports would change meaningfully.

Example shape:

```go
const IssueCodeStableCheck = "stable_check"

var issueRuleDefinitions = []seo.IssueRuleDefinition{
    {
        Code:         IssueCodeStableCheck,
        Title:        "Stable check failed",
        Severity:     seo.IssueWarning,
        Category:     seo.IssueCategorySEO,
        Summary:      "The page failed the stable check.",
        WhyItMatters: "Explain the user/search/AI visibility impact.",
        HowToFix:     []string{"Give one concrete remediation step."},
        EvidenceFields: []string{"saved_pages.some_fact"},
    },
}

if precondition && page.SomeFact == "" {
    issues = append(issues, e.issue(page, IssueCodeStableCheck, "some_fact=empty"))
}
```

And if the new rule changes the meaning of the extraction issue family in a way
reviewers will notice, the storage/update story should also be explicit:

```text
rule logic changed meaningfully
   ├─ bump DefaultIssueRuleVersion
   ├─ update this doc and docs/extraction-pipeline.md
   └─ let IssueRunner replace the current extraction-issues-v* family for future runs/reruns
```

Avoid rules that:

- re-fetch URLs
- parse raw HTML again
- read from SQLite internally
- rely on AI/LLM inference
- need O(n²) whole-corpus comparisons

## How to verify changes

Use this quick flow when you add or change a rule:

```text
fixture / inline IssuePage test   -> does the rule fire when expected?
storage rerun                     -> does issue replacement behave correctly?
sqlite3 inspection                -> do the stored rows and rule_version look right?
```

Focused checks:

```bash
go test ./internal/extract ./internal/storage -count=1
```

Full project checks:

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
```

Boundary checks:

```bash
rg --glob '*.go' '^\s*(import\s+)?["`]\.\.?' . || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/storage"' internal/crawl || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/extract"' internal/crawl || true
go list ./... >/dev/null && echo "import graph ok"
```

Expected:

```text
import graph ok
```

With v16, HTTP 429 means the site limited requests. Page fetches use the
configured retries and wait for Retry-After (at least one second).
A final 429 keeps its status and records rate_limited. Try again later.
It no longer counts as a broken link when you rerun rules on saved data.

Rule set v16 uses url-v4 to compare canonical URLs. A tilde and %7E now match. Request spelling stays separate. Start a new baseline after crawling again.

### Static checks in version 16

On successful HTML pages, unnamed_button and unlabelled_form_field are
accessibility warnings. Each counts affected pages among pages with that
kind of control. Give buttons a clear action. Use a label wrapped around a
field or match its for attribute to the field ID. Check that each
aria-labelledby points to text. A placeholder alone does not count.
The checks also consider titles, aria-label, button text, image alt text,
SVG titles and native input button names. Hidden controls are skipped.
An image with only srcset contributes one image to missing_image_alt.

These checks stay silent when the saved HTML cannot settle the question. That
covers a button or link with words in a `hidden` child, a control whose own
class is `hidden`, `is-hidden`, `d-none` or `display-none` on every screen size,
and a field named as a spam trap, such as `honeypot`. Check those in a browser.

A page's own `<style>` blocks can hide a popup or a menu until a script opens it.
If they hide every unnamed button, link or field on a page, the finding is a
note, and its details end with `hidden_by_style=N`. Hidden headings below the
first level leave the outline. Any doubt counts as visible: a rule that hides is
ignored inside a condition such as `@media (max-width: 600px)`, and a rule that
shows is always used. Linked stylesheets are not read.

The accessibility score covers only the static checks that ran. It cannot
prove WCAG conformance. Check the rendered page with a keyboard and screen
reader. Older captures lack control counts. Crawl again to add these checks.

Version 17 resolves names from referenced SVG titles, text and ARIA labels.
Inert content cannot supply a name. New snapshots record unnamed destinations.
Older snapshots lack this detail, so a newly observed target is first seen.

Version 18 includes an observed empty body in `thin_content` on indexable
HTML pages. Check the source before scripts run. A page can still show
text in a browser. Older captures without the `empty_body` flag keep
their previous treatment.

Version 19 adds three SEO warnings. Each counts once per saved HTML page.
Check the preferred URL on every page in a `canonical_cycle`. For
`canonical_target_broken`, check the actual response. Redirect failures
and HTTP errors other than 429 count. Unvisited addresses stay unknown.
`invalid_hreflang` checks language tags on alternate links in HTML and
response headers. Sitemap declarations stay in the locale report.

A scalar JSON-LD block such as `null` now triggers `jsonld_invalid`.
The stored `valid` field still describes JSON syntax. A short type name
needs a recognized context. An explicit vocabulary URL also works.
This checks the declaration only. Reports on earlier rule versions retain
their old structured data counts. Recheck a new baseline before comparing.

Version 20 counts links by scheme, host and port. A missing redirect
destination is a broken link. Failed redirects no longer prompt advice
to link directly to the destination. Crawl again to refresh link counts.

Version 21 uses URL comparison version 6. It removes dot segments from
comparison keys and keeps escaped slashes. A base address in the body
is ignored. A stray percent sign in a link becomes `%25`.

Version 24 follows canonical links through excluded pages to find loops.
The finding stays on searchable pages. Search advice skips excluded pages.
When only some pages opt out, the score still measures the same content
across the sample so removing pages from search cannot earn points.
When all pages opt out, there is no search or overall score.

Version 25 adds `search_crawler_blocked`. Check the web search rules in
robots.txt. Blocking the starting page or more than half the pages raises
the warning to an error. A training restriction alone adds no finding on
a new crawl. Earlier single-path observations keep their original meaning.

Generic `unavailable_after` dates use the saved run time. A deadline
that has passed has the same effect as noindex. Dates may include a comma.
A temporary 503 with Retry-After is not evidence of a broken destination.

Short text and a missing preferred address are hints. An observed empty
body still earns a warning. When identical pages have different addresses,
`page_alias` already covers them. An unnamed link is a hint if another
link on the page names the same destination. A section address such as
`#prices` is a destination of its own. A bare `#` never counts as named. All unnamed links on that
page must have a named alternative. Missing target evidence keeps the
warning. Wide characters count twice for title and description limits.
These changes share the `extraction-issues-v26` revision, released in 0.4.0.
Saved findings keep their original severities until re-evaluation.

Version 26 counts a text field with only a placeholder separately. Give
it a label that remains visible while typing. A group name alone does
not name a field. The first matching ID gets the label. Hidden labels
can supply names. This checks saved HTML and inline styles only.

Version 26 groups identical full body text once for duplicate checks.
A canonical within the group or a directory index needs no rewrite.
Otherwise redirect the extra address or set a preferred address.
Saved page totals still count each address. Similar words without
identical text are still reviewed separately.

The unfinished template check also matches “Your Custom Text Here”,
“Add Your Heading Text Here”, “Your Title Here” and “Lorem ipsum dolor sit amet”.
The whole title, description or main heading must match, ignoring case and
extra spaces. Other text is not checked: website builders often keep such
texts in the page and hide them with a style sheet.
