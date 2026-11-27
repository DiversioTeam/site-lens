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

### Provider Interfaces & Offline Ingestion

Live API connectors implement `analytics.GSCProvider` and `analytics.GA4Provider`
using configured environment credentials (never hardcoded secrets). Any external
cron job, MCP connector, or service-account script can also pipe normalized JSON
snapshots straight into Site Lens:

```bash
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

# 1. Run crawl + automatic AI readiness check + deterministic issue analysis
site-lens --db "$DB_PATH" crawl run --project "$PROJECT_SLUG" "$SITE_URL"

# 2. Resolve latest completed run ID and emit dated report package + Markdown digest
LATEST_RUN="$(sqlite3 "$DB_PATH" "SELECT id FROM runs WHERE state='completed' ORDER BY id DESC LIMIT 1;")"
site-lens --db "$DB_PATH" report generate --run "$LATEST_RUN"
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
| Query broken URLs | `site-lens --db <db> query --run <id> --status broken --format json --read-only` | 4xx/5xx/network failures |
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
