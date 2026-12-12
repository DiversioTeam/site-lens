# Compare source HTML with a browser

Use this optional check when templates depend on JavaScript. Start with a
known route on an authorized site. Check the title, canonical and robots
changes first. A missing link, empty main region or new restriction can
justify a closer look at a deployment. See Google's [JavaScript search
guide](https://developers.google.com/search/docs/crawling-indexing/javascript/javascript-seo-basics)
for examples of links, metadata and rendering. This experiment cannot tell
you what a particular search engine indexed.

## Run one small sample

The regular CLI, stored reports and rule evaluation require only the Go
binary. To collect new browser evidence, use a trusted local checkout and
Node 24. Setup downloads the locked dependencies and associated
[Chromium build](https://playwright.dev/docs/browsers). The worker checks
Playwright 1.66.0 and Chromium 160.0.8195.19 at runtime. A system browser
with another version cannot silently replace them.

```sh
go build -o ./site-lens ./cmd/site-lens
npm ci --prefix tools/render --ignore-scripts --no-audit --no-fund
tools/render/node_modules/.bin/playwright install chromium --only-shell

cat > render.json <<'JSON'
{
  "version": 1,
  "path_prefixes": ["/guides/"],
  "max_pages": 2,
  "max_resources": 12,
  "max_bytes": 5242880,
  "timeout_ms": 20000,
  "settle_ms": 300,
  "ready_selector": "main"
}
JSON

# Replace the example origin and paths with the approved sample.
./site-lens --db ./audit.db crawl run https://example.org/guides/ \
  --max-urls 4 --depth 1 --render-plan render.json \
  --render-worker ./tools/render/worker.mjs
# Substitute the printed run ID.
./site-lens --db ./audit.db query --run 1 --render --format json --read-only
./site-lens --db ./audit.db report generate --run 1 --out ./review --read-only
```

Set `"axe": true` and install the [experience dependencies](experience.md)
for optional initial-state checks. Results from inconclusive browser
observations remain available in their detail rows. Only observed pages
contribute automatic scans to the experience summary. An absent worker,
browser or axe installation never creates a passing check.

### Plan v1

| Setting | Default | Meaning |
|---|---|---|
| `path_prefixes` | Required | 1–64 absolute paths, matched on segment boundaries of the final URL. Both UTF-8 and escaped paths work. The prefix `/app` excludes `/apple`. |
| `data_prefixes` | Empty | Up to 64 same-origin path prefixes for GET fetch and XHR requests. Add only known public, read-only endpoints. |
| `max_pages` | 3 | 1–20 different saved pages in first-save order. Skipped paths consume no slots. |
| `max_resources` | 30 | 0–100 broker requests per page. Zero permits inline execution only. |
| `max_bytes` | 5 MiB | Per-page resource budget, 1 byte to 32 MiB. Each asset is capped at 2 MiB. A response with unknown length that fills the limit is incomplete. |
| `timeout_ms` | 12000 | 500–30000 ms per page including startup and resource requests. Shutdown has a separate one-second grace period. |
| `settle_ms` | 250 | 0–5000 ms after DOM readiness and any selector, below the timeout. |
| `ready_selector` | None | Wait until the first matching simple tag, class or ID becomes visible. No clicks, form input, scrolling or scripted workflows. |
| `width`, `height` | 1280 × 800 | Viewport in CSS pixels. Width 320–2560, height 320–2160. |
| `locale` | Preferred request language | If supplied it must match the highest-weight supported tag in Accept-Language. Use [regional profiles](locales.md) for paired runs. |
| `axe` | false | Run a single accessibility scan on the main document after the snapshot. |

A plan is a single JSON object of at most 64 KiB. Unknown fields fail before
the run starts. A plan alone selects pages and records `worker_unavailable`.
Always pass the trusted worker path explicitly for execution. Selecting a
worker without a plan is an error.

## Network and storage boundaries

1. Go stores the original HTTP extraction and links first. A new process
   and nonpersistent, offline Chromium context then replay the response at
   its final URL. Rendering never re-fetches the initial document or adds
   links to the crawl. Browser state is discarded after each page.
2. The [context route](https://playwright.dev/docs/api/class-browsercontext#browser-context-route)
   fulfills permitted requests through Go. Service workers, WebSockets,
   additional navigations, child frames, non-GET requests, downloads,
   cookies from the network and third-party resources are excluded. An
   original content security policy remains in effect with additional
   restrictions. Attachment responses cannot become executable documents.
3. The broker rechecks origin, credential-like parameters, crawl filters,
   robots permission, delay and shared crawl limits. It accepts a single
   successful response without following redirects. Scripts, stylesheets,
   images, fonts and media can load. Fetch and XHR additionally require
   an explicit data prefix. A restrictive include filter can block the site's
   own scripts. Adjust a sample's filters only for approved assets.
4. Protocol v1 uses newline-delimited JSON over private pipes. Go sends the
   plan, URL, content type, CSP and base64 source. The worker asks for
   numbered assets, then sends one result or bounded error code. Source
   HTML and serialized DOM are each limited to 4 MiB. The Go reader caps a
   message at 8 MiB, checks versions and extracts the DOM in memory.
   SQLite stores the effective URL, counts, digests, changes, diagnostic
   codes and optional reduced axe results. It does not store screenshots,
   raw DOM, browser profiles, console output or subrequest bodies.
   The original crawl and detailed reports still contain private data.

Run the worker only on authorized sites where GETs are safe. A worker is
local executable code with the operator's permissions. These controls
limit normal browser traffic and retained evidence. They cannot bound
the browser's total CPU or memory or replace operating system isolation.
Use a disposable environment with separate resource and network controls
when required. Allow shared request budget and time for dependencies and
robots revalidation, or run a small browser sample separately.

## Interpret the result

The same extractor compares title, canonical declarations, meta robots,
main text, links, media attributes and JSON-LD. Hashes reveal differences
without including the original values. Main text uses the extractor's
capture limits. JSON-LD whitespace is compacted, while object key order can
still change a digest. HTTP headers remain source evidence.

- `observed` includes `unchanged`, `enhanced`, `changed`, `metadata_changed`,
  `possible_loss` and `empty_shell`. Check the individual changes before
  treating a difference as a problem. Extra bytes alone cannot establish
  content quality.
- `unknown` includes timeouts, missing or mismatched tools, blocked
  dependencies, exhausted budgets, navigation changes, script and hydration
  errors, consent overlays and unsupported documents. Check diagnostics and
  resource counters. Some partial rows still have both fingerprints.
- A fresh context reports offline state to scripts. It has no login, consent
  history or location permissions. Consent and hydration detection use
  limited English cues. Deferred content, shadow roots and alternate
  device states can escape a single snapshot. A missing optional image
  can leave the HTML unchanged. Broker counts exclude requests rejected
  inside Chromium.
- Opening a report or using `--re-eval` only reads existing browser
  evidence. Health scores and release checks use the original source.

## Reproduce locally

```sh
go test -race ./internal/render ./internal/crawl ./internal/storage ./cmd/site-lens
npm --prefix tools/render test
# Include the optional accessibility assertions.
npm ci --prefix tools/experience --ignore-scripts --no-audit --no-fund
SITE_LENS_TEST_AXE=1 npm --prefix tools/render test
npm --prefix tools/experience test
```

The optional tests serve synthetic pages on loopback. They cover a
server-rendered control, JavaScript-only directives and content, useful
enhancement, consent, hydration, blocked dependencies, downloads,
resource limits, MIME enforcement, timeouts and missing workers. Both
report pages are opened offline at four viewport widths.
