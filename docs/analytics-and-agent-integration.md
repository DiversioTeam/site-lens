# Analytics Ingestion & AI Agent CLI Contract

Site Lens is designed to run cleanly as a lightweight local or scheduled CLI
binary for **any website**, with zero company-specific configuration, zero
required web daemon, and strict read-only query support.

## 1. Longitudinal Search, Web & AI Referral Analytics (`internal/analytics`)

Site Lens stores normalized, provider-agnostic analytics windows in the
`analytics_snapshots` SQLite table so crawl health can be tracked alongside
real organic search, backlink, web traffic, and AI/LLM referral outcomes
throughout the year.

### Supported Sources

- `gsc`: Google Search Console clicks, impressions, average CTR/position,
  external backlinks, and referring domains.
- `ga4`: Web analytics views, sessions, active users, key events (conversions),
  and organic conversion rate.
- `ai_referrals`: Traffic and conversions attributed to AI answer engines
  (ChatGPT, Perplexity, Claude, Gemini, Copilot, Meta AI, DeepSeek, Grok,
  You.com, Phind, Kagi, plus custom host mappings in `config.json`).
- `combined`: Joined window merging GSC + GA4 + AI/LLM referrals.

A snapshot may leave out any number. The summary lists the numbers it has in
`measured`. A trend appears only when both periods have the number and are of
similar length without an overlap. Periods of two different properties are never compared. An
import with impossible numbers, such as more clicks than impressions, is refused.
If a period of one source was imported twice, the summary uses the newest import.

### Provider Interfaces & Offline Ingestion

Live API connectors implement `analytics.GSCProvider` and `analytics.GA4Provider`
using configured environment credentials (never hardcoded secrets). Any external
cron job, MCP connector, or service-account script can also pipe normalized JSON
snapshots straight into Site Lens:

```bash
# Once, before the first import. Use the same database everywhere.
site-lens --db ./site-lens.db project init --slug example --url https://example.com

site-lens --db ./site-lens.db analytics import \
  --site example.com \
  --source combined \
  --file ./snapshot-2026-06.json

site-lens --db ./site-lens.db analytics summary \
  --site example.com \
  --format json \
  --read-only
```

### Snapshot JSON Schema

```json
{
  "source": "combined",
  "property_id": "sc-domain:example.com",
  "period_start": "2026-06-01",
  "period_end": "2026-06-30",
  "metrics": {
    "clicks": 2150,
    "impressions": 68400,
    "average_ctr": 0.0314,
    "average_position": 14.2,
    "external_backlinks": 340,
    "referring_domains": 92,
    "views": 11200,
    "sessions": 7800,
    "active_users": 6400,
    "key_events": 28,
    "organic_sessions": 4200,
    "organic_key_events": 6,
    "ai_referral_sessions": 245,
    "ai_referral_key_events": 3,
    "ai_unique_landing_urls": 41
  },
  "ai_engines": [
    { "engine": "ChatGPT", "sessions": 160, "key_events": 2 },
    { "engine": "Perplexity", "sessions": 52, "key_events": 1 },
    { "engine": "Claude", "sessions": 21, "key_events": 0 },
    { "engine": "Gemini", "sessions": 12, "key_events": 0 }
  ],
  "top_pages": [
    {
      "url": "/pricing/",
      "clicks": 310,
      "views": 1450,
      "external_backlinks": 14,
      "ai_referral_sessions": 38,
      "ai_key_events": 2,
      "top_ai_engines": ["ChatGPT", "Perplexity"]
    }
  ]
}
```

### Configuration (`~/.site-lens/config.json`)

```json
{
  "analytics": {
    "gsc_property": "sc-domain:example.com",
    "ga4_property_id": "123456789",
    "credentials_env": "GOOGLE_APPLICATION_CREDENTIALS",
    "schedule_cron": "0 7 * * 1",
    "ai_referrer_host_labels": {
      "chatgpt.com": "ChatGPT",
      "perplexity.ai": "Perplexity"
    }
  }
}
```

## 2. Weekly Scheduling Pattern

Run Site Lens from any host cron, `systemd` timer, `launchd` plist, or CI
workflow:

```bash
#!/usr/bin/env bash
set -euo pipefail

DB_PATH="${SITE_LENS_DB:-$HOME/.site-lens/site-lens.db}"
SITE_URL="${SITE_LENS_URL:?Set SITE_LENS_URL}"
PROJECT_SLUG="${SITE_LENS_PROJECT:?Set SITE_LENS_PROJECT}"

# 1. Crawl, check AI readiness and find issues. Keep the ID of this very run.
# Another site can use the same database, so the newest run may not be yours.
OUTPUT="$(site-lens --db "$DB_PATH" crawl run --project "$PROJECT_SLUG" "$SITE_URL")"
printf '%s\n' "$OUTPUT"
RUN_ID="$(printf '%s\n' "$OUTPUT" | sed -n 's/^Created run \([0-9][0-9]*\)$/\1/p')"

# 2. Write the report package of that run
site-lens --db "$DB_PATH" report generate --run "$RUN_ID"
```

## 3. Generic AI Agent / Automation CLI Contract

Any AI assistant, Slack bot, or CI script can inspect Site Lens data reliably
using read-only, deterministic commands:

| Goal | Command | Output |
|---|---|---|
| Executive summary for chat/digest | `site-lens --db <db> report generate --run <id> --format markdown --read-only` | Chat-ready Markdown |
| Full structured report | `site-lens --db <db> report generate --run <id> --format json --read-only` | `report.ReportData` JSON |
| Compare two runs | `site-lens --db <db> compare --base <id1> --target <id2> --format json --read-only` | `report.RunDiff` JSON |
| Query specific issue code | `site-lens --db <db> query --run <id> --issue missing_h1 --limit 25 --format json --read-only` | `adapter.QueryResult` JSON |
| Query by category | `site-lens --db <db> query --run <id> --category AI/GEO --format markdown --read-only` | Filtered Markdown table |
| Query broken URLs | `site-lens --db <db> query --run <id> --status broken --format json --read-only` | 4xx, 5xx, network or redirect failures, and pages that could not be read |
| Query redirects including followed hops | `site-lens --db <db> query --run <id> --status 3xx --format json --read-only` | Logical attempts with redacted hop history |
| Query access restrictions | `site-lens --db <db> query --run <id> --status blocked --format json --read-only` | Denials, deferrals and scope or budget stops |
| Query all attempts | `site-lens --db <db> query --run <id> --status all --format json --read-only` | Latest attempt per URL, default limit 50 |
| Live AI crawler & `/llms.txt` check | `site-lens crawl ai-readiness https://example.com --format json` | Live `robots.txt` + `/llms.txt` JSON |
| List rule definitions & fixes | `site-lens crawl rules --rule <code >` | GRC remediation guidance |
| Longitudinal analytics summary | `site-lens --db <db> analytics summary --site <domain> --format json --read-only` | Latest + delta JSON |

### Contract Guarantees

- **Zero side effects on reads:** Passing `--read-only` opens SQLite with
  `mode=ro` and never executes migrations or writes.
- **Deterministic rule evaluation:** Passing `--re-eval` applies the latest
  compiled rule engine in memory over stored facts without mutating the DB.
- **Clean exit codes:** `0` on success; non-zero with a concise error on
  `stderr` for invalid flags, missing runs, or I/O failures.
- **Clear trust separation:** Confirmed crawl facts, deterministic rule
  findings, and analytics snapshots are stored and rendered in separate typed
  fields.


## Compatibility with v2

Check the [report and comparison contract](reporting-and-longitudinal-tracking.md)
before using scores in automation. A missing observation is distinct from
a measured zero. Resolve analytics site references using the exact host
(including a leading `www.`) or numeric site ID. Use an ID when the same
host belongs to multiple projects. Ambiguous domain lookups are rejected.
If no site has the exact host, `example.com` also finds `www.example.com` when
you read, and the other way round. An import or a fetch needs the exact host or
the number of the site. If `example.com` forwards to `www.example.com`, the first
crawl can give the site that name, and later imports need `--site www.example.com`.

## 4. Search visibility observations

Use `analytics import-observations` for provider-specific exports. The
legacy `analytics import` and `analytics summary` paths retain their
existing snapshot format. Observation sets stay separate from those
unscoped totals. In particular, an overall Google performance observation
already includes the generative AI subset. Never add the two.

### A first offline import

Create the local site first or select an existing numeric site ID. Save this
example as `search.json`.

```json
{
  "version": 1,
  "source": "gsc",
  "property_id": "sc-domain:example.com",
  "scope": "generativeAi",
  "type": "web",
  "grain": "page",
  "timezone": "America/Los_Angeles",
  "period_start": "2026-10-01",
  "period_end": "2026-10-07",
  "revision": 1,
  "retrieved_at": "2026-10-12T10:00:00Z",
  "completeness": "partial",
  "filters": {"device": "MOBILE"},
  "rows": [
    {"page": "https://example.com/guide/", "clicks": 3, "impressions": 30},
    {"page": "https://example.com/pricing/", "clicks": 0, "impressions": 0},
    {"page": "https://example.com/archive/", "clicks": null}
  ]
}
```

```bash
site-lens project init --slug example --url https://example.com
site-lens analytics import-observations --site example.com --file search.json
site-lens analytics observations --site example.com --source gsc --scope generativeAi --read-only
```

Each import returns a JSON receipt with a local observation ID. Use an
inclusive start and end date, the provider's named timezone, an RFC 3339
retrieval time, a positive revision and one completeness value from
`complete`, `partial`, `suppressed` or `unknown`. Missing and null measurements
are unavailable and are omitted on output. A measured zero survives. With
both counts present, CTR is clicks divided by impressions. Zero impressions
leave CTR unavailable.

For version 1, `property_id` is the site's public URL prefix with a trailing
slash or a covering domain property. Use this binding for web and Bing
exports too. Page keys are absolute URLs within the property. Inspection
canonicals may point elsewhere. The URL normalizer redacts known credential
parameters and keeps the declared and Google-selected canonical separate.
Optional filters describe exact page, country, device or query matches
where supported. The manifest supplies the export's context. Verify its
property, dimensions, requested filters and period against the provider.

| Source | Scope and type | Grain | Available measurements |
|---|---|---|---|
| `gsc` | `overall` with `web`, `webMultimodal`, `image`, `video`, `news`, `googleNews` or `discover` | `property`, `page` or `query` | clicks, impressions, CTR and position where available |
| `gsc` | `generativeAi` with `web`, `webMultimodal` or `discover` | `property` or `page` | clicks, impressions and CTR from 18 May 2026. Query grouping, query filters and position are unavailable. |
| `inspection` | `indexed` and `index` | `page` | One day's inspection of the manifest's `inspection_url`. Indexed verdict, coverage, robots, indexing and page fetch states, last crawl, declared and Google-selected canonical. |
| `bing` | `ai` and `citations` | `property`, `page` or `query` | citations, query-level citation share, property-level average cited pages |
| `web` | `visits` and `aggregate` | `property`, `page` or `page_source` | sessions, views, active users and key events. Use `session_source` with `page_source`. |

Google Search Analytics uses Pacific dates. The optional Google
`aggregation` is `byPage` or `byProperty`. The importer records the response's
aggregation when provided and rejects conflicts with the requested grain.
The importer requires
`America/Los_Angeles` and omits query and position for Discover and Google
News. Google documents [search scopes and available types](https://developers.google.com/webmaster-tools/v1/searchanalytics/query)
and [generative search measurement limits](https://developers.google.com/search/blog/2026/12/search-console-api-ai-platforms).
[URL Inspection](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect)
describes the indexed version, which may predate a release.
[Bing citation counts and sampled grounding queries](https://blogs.bing.com/webmaster/2026/2/Introducing-AI-Performance-in-Bing-Webmaster-Tools-Public-Preview/)
and [query-specific citation share](https://blogs.bing.com/search/2026/6/New-AI-Visibility-Insights-in-Bing-Webmaster-Tools-Intents-Topics-Citation-Share-Compare/)
measure appearances. Keep [visit and key-event metrics](https://developers.google.com/analytics/devguides/reporting/data/v1/api-schema)
separate. Never sum unique users across page rows.

### Provider exports and optional API reads

For a separate export omit `rows` from the manifest and pass `--data`.
Google inputs accept the Search Analytics JSON response (one key per
page or query, no key for property totals) or an inspection response with
`inspectionResult.indexStatusResult`. Bing and web exports use UTF-8 CSV,
one dataset per file. Normalize localized or extra columns before import.
For example, the Bing query CSV can contain

```csv
Grounding Query,Total Citations,Citation Share
how does the service work,12,7.5%
```

For Bing page exports use `Page URL,Citations`. Property exports can use
`Citations,Avg Cited Pages`. The web adapter accepts `Landing Page,Session Source,Sessions,Active Users,Views,Key Events`.
Omit dimensions outside the grain. Leave suppressed numbers blank and use
fractional rates or an explicit percent suffix on CSV citation share.

```bash
site-lens analytics import-observations --site example.com --file google-manifest.json --data response.json
site-lens analytics import-observations --site example.com --file bing-manifest.json --data citations.csv
site-lens analytics import-observations --site example.com --file visits-manifest.json --data visits.csv
```

For a single live Google read, also omit `retrieved_at`. Live inspection
requires today's date in the selected timezone because Google cannot
return a historical inspection. For older observations use a saved response.
Supply the name
of an environment variable containing a short-lived OAuth access token
with the `webmasters.readonly` scope. The CLI never discovers credentials,
refreshes tokens, follows redirects or accepts a custom endpoint. The
Google query and inspection methods use POST for reads. The CLI saves the
validated result locally, so `--read-only` rejects this command and all
imports before database access.

```bash
site-lens analytics fetch --site example.com --file fetch-manifest.json --token-env SITE_LENS_SEARCH_TOKEN
```

One invocation makes at most one provider request with a 20-second timeout.
Responses and local files have a 16 MiB limit and a set holds up to 25,000
rows. Search requests ask for finalized data and no pagination. Grouped
reads are marked partial because the API may return only top rows. Recent
days can lag. Check [provider quotas](https://developers.google.com/webmaster-tools/limits)
before scheduling. As of December 2026, Search Analytics allows up to
1,200 queries per minute per user and per site, subject to additional load
limits. URL Inspection limits each site to 600 per minute and 2,000 per day. The client never retries automatically. After a quota
or transient failure, respect provider backoff guidance and retry later.
An unsuccessful provider response creates no observation set.

### Revisions and comparison

```bash
site-lens analytics observations --site example.com --history --read-only
site-lens analytics compare --site example.com --base 1 --target 2 --read-only
```

Use IDs from two successive comparable windows. A set is identified by
site, version, source, property, scope, type, grain, aggregation, timezone, filters,
URL mapping version, inspection URL where applicable and dates. Reimporting identical data at
the same revision retains the original ID and retrieval time. Conflicting
data at that revision is rejected. Supply a higher revision for a complete
replacement of the window. The default list selects the highest revision
and `--history` includes older versions.

Overlapping windows remain separate. Comparisons require ordered, disjoint,
equal-length windows with matching series. Deltas use only matched row
keys and measures available on both sides. Unmatched keys are marked
`base_only` or `target_only`. Rates change in fractional units. Index
observations retain before and after values. Imported revisions remain in
the local database until removed with the site or database. Keep exports
aggregated and de-identified before import. Redacting URL credentials
cannot remove personal data from arbitrary search queries or labels.


## 5. Compare site changes and answer evidence

Select observation receipts explicitly. [Search intent reviews](intent.md)
use one provider set filtered to the exact query. [Release outcomes](outcomes.md)
use paired windows with compatible series and independent outcome
measurements. Neither mode joins an unrelated query total to page totals.

[Claim history](claims.md) applies dated owner input to the saved page
evidence. [Answer reviews](answers.md) require the frozen question panel
and an authorized recording. Simulations, actual observations and human
assessments remain distinct. For local examples, see the
[review walkthrough](review-demo.md) and [recording guide](answers-data.md).
