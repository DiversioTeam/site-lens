# Experience and accessibility evidence

A saved crawl can have several independent sources of evidence. Site Lens
keeps field percentiles, repeated Lighthouse measurements, automated
accessibility scans and manual checks separate. None replaces a missing
measurement or changes the core crawl score. Reading a report never launches
a browser or contacts an analytics provider.

## Import and replay

Use an existing run and a local JSON file. The example assumes a crawl of
`https://example.com/`.

```bash
site-lens experience import --run 1 --file experience.json
site-lens experience summary --run 1 --format json --read-only
site-lens experience summary --run 1 --format markdown --read-only
site-lens experience summary --run 1 --format html --read-only > experience.html
```

The two summary commands `experience summary` and `report generate --read-only`
use the same stored observations. The dedicated summary always opens SQLite
read-only. JSON returns `null` when there are no observations. A repeated
import of the identical normalized file does nothing. Different files append
dated evidence to that run. Preserve timestamps and avoid including the same
samples in multiple files. Keep detailed outputs private. The [redacted
export](shareable-reports.md) excludes this evidence.

### Field data and human review

```json
{
  "version": 1,
  "collected_at": "2026-10-01T12:00:00Z",
  "field": [
    {
      "url": "https://example.com/guide/",
      "scope": "url",
      "source": "rum",
      "form_factor": "mobile",
      "period_start": "2026-09-01",
      "period_end": "2026-09-30",
      "availability": "available",
      "sample_count": 1200,
      "lcp_p75_ms": 2700,
      "inp_p75_ms": 180,
      "cls_p75": 0.07
    },
    {
      "url": "https://example.com/",
      "scope": "origin",
      "fallback_for": "https://example.com/guide/",
      "source": "crux",
      "form_factor": "desktop",
      "period_start": "2026-09-01",
      "period_end": "2026-09-28",
      "availability": "partial",
      "lcp_p75_ms": 1500,
      "inp_p75_ms": null,
      "cls_p75": 0.06
    }
  ],
  "manual": [
    {
      "url": "https://example.com/guide/",
      "state": "modal-open",
      "check": "focus",
      "result": "fail"
    }
  ]
}
```

- Inputs use version 1, an RFC 3339 collection timestamp and up to 10,000
  observations in a file up to 16 MiB. Field, lab, axe and manual sections
  are optional. At least one observation is required. URLs must use the
  run's origin. A field sample does not establish crawl coverage of that URL.
- Import an owner-produced real user measurement aggregate as `rum`, or use
  `crux` with its inclusive 28-day collection window. Alternatively, put
  the `record` objects from saved [CrUX query responses](https://developer.chrome.com/docs/crux/api)
  into a `crux_records` array in the same envelope. It reads `key.url` or
  `key.origin`, `PHONE` or `DESKTOP`, the two collection dates and the
  three p75 metrics. CLS can be a decimal string. No API key is needed.
- Use `availability` of `available` for all three p75 values, `partial` for
  one or two, or `unavailable` for none. Omit an unknown sample count.
  Preserve a measured zero. An origin fallback never replaces a URL sample.
- [Core Web Vitals](https://web.dev/articles/vitals) use p75 per device.
  A good result needs LCP at most 2,500 ms, INP at most 200 ms and CLS at most
  0.1. An observed breach is reported even when another metric is missing.
  Otherwise an incomplete sample remains unknown.
- Human checks use `keyboard`, `focus`, `zoom`, `screen_reader` and `forms`.
  Record `pass`, `fail`, `needs_review` or `not_applicable` per URL, check
  and state. Follow the checklist in the report for tab order, focus return,
  200% text, reflow, announcements, labels, errors and recovery. Review
  [WCAG 2.2](https://www.w3.org/TR/WCAG22/) and test with users.

## Import archived PageSpeed Insights v5 data

Prefer the dedicated [CrUX API](https://developer.chrome.com/docs/crux/api)
and the `crux_records` input above for new measurements. Google
[plans to stop embedding CrUX in PageSpeed responses](https://developers.google.com/speed/docs/insights/v5/get-started).
Use `pagespeed_records` to replay an already saved, authorized response
that contains field evidence. The import makes no remote requests.

```json
{
  "version": 1,
  "collected_at": "2026-10-01T12:00:00Z",
  "pagespeed_records": [
    {
      "form_factor": "mobile",
      "period_start": "2026-09-01",
      "period_end": "2026-09-28",
      "response": {
        "id": "https://example.org/guide/",
        "analysisUTCTimestamp": "2026-10-01T11:55:00Z",
        "loadingExperience": {
          "id": "https://example.org/guide/",
          "metrics": {
            "LARGEST_CONTENTFUL_PAINT_MS": {"percentile": 2700},
            "INTERACTION_TO_NEXT_PAINT": {"percentile": 180},
            "CUMULATIVE_LAYOUT_SHIFT_SCORE": {"percentile": 8}
          }
        }
      }
    }
  ]
}
```

Provide the **measured device** (`mobile` or `desktop`) and the exact
**28-day inclusive field window** for every saved response. Use the
original request and collection records. If these are unavailable,
obtain a dated CrUX record. The [v5 response](https://developers.google.com/speed/docs/insights/rest/v5/pagespeedapi/runpagespeed)
contains an analysis timestamp, which cannot establish the field window.
When present, it must be on or after the period end and no later than
`collected_at`. The importer never reads Lighthouse scores, simulated
device settings or lab dates as field evidence.

- Put the response under `response` with the final document `id` and at
  least one of `loadingExperience` or `originLoadingExperience`. A full
  saved response or its field-only projection works. Keep only the field
  projection where possible. All supplied field IDs and initial URLs must
  use the run origin. Pattern IDs and ambiguous page identities are rejected.
- A normal URL block uses its explicit document URL. Origin blocks always
  remain aggregate observations. A URL block marked `origin_fallback: true`
  or identified by a bare origin produces an unavailable URL row and an
  origin row with `fallback_for`. Matching duplicate origin data in a
  single response is stored once. Conflicting values reject the import.
- For [28-day p75 data](https://developers.google.com/speed/docs/insights/v5/about),
  the integer LCP and INP percentiles are milliseconds. The former
  [experimental INP key](https://developers.google.com/speed/docs/insights/release_notes)
  is also accepted when the two spellings agree. PSI's
  [integer CLS representation](https://progressivewebapps.com/performance/measuring/)
  uses hundredths, so 8 becomes 0.08. Standalone CrUX values retain
  their original scale. Missing percentiles stay unknown, including INP.
  Site Lens keeps an incomplete sample unknown unless a measured value
  exceeds its target. This can differ from the PageSpeed interface.
- Use up to 128 archives per file, 32 metrics per field block and 16
  distribution buckets per metric, within the overall 16 MiB limit.
  The database stores normalized `pagespeed` observations. Distribution
  details, overall grades, diagnostic metrics and lab results are discarded.
  Do not count the same CrUX sample from several exports independently.

The [synthetic example](../testdata/experience/pagespeed.json) uses
`https://example.org/`. With a matching saved run, execute
`site-lens experience import --run 1 --file testdata/experience/pagespeed.json`.
The four rows demonstrate a slow mobile URL, a good mobile origin with
measured zero CLS, an unavailable desktop URL and a partial desktop
origin fallback. No measured URL performance can be inferred from the
origin fallback.

## Optional local fixture lab

The Go CLI requires no Node installation. The separate lab uses a pinned
npm lockfile, Playwright 1.66.0, Chromium 160.0.8195.19, axe-core 4.14.1 and
Lighthouse CI 0.17.0. Use Node 24. Run the following from the repository
root on macOS or Linux. Package and browser setup may download dependencies.
The test and lab use only two synthetic pages served on loopback.

```bash
go build -o ./site-lens ./cmd/site-lens
cd tools/experience
npm ci --ignore-scripts --no-audit --no-fund
./node_modules/.bin/playwright install --only-shell chromium
npm test

# Locate the pinned headless shell in Playwright's configured browser cache.
SHELL_ROOT="$(./node_modules/.bin/playwright install --only-shell --dry-run chromium | awk '/Install location:/ {print substr($0,index($0,$3));exit}')"
export CHROME_PATH="$(find "$SHELL_ROOT" -type f -name chrome-headless-shell -print -quit)"
mkdir -p results
npm run lab -- results/sample ../../site-lens
../../site-lens --db results/sample/fixture.db experience import --run 1 --file results/sample/experience.json
../../site-lens --db results/sample/fixture.db experience summary --run 1 --format markdown --read-only
```

Use a fresh output name for each invocation. The optional final argument is
the path to a trusted local Site Lens binary. It captures the two fixture
pages in a new database while their ephemeral origin is active. The lab runs
[Lighthouse CI collect](https://googlechrome.github.io/lighthouse-ci/docs/configuration.html)
locally with the Node runner, three navigations per page and no upload step.
It retains reduced measurements and discards temporary browser artifacts.
No arbitrary website URL is accepted by the fixture runner.

The control reserves image dimensions and labels its form. The shifted page
has a delayed image without dimensions, blocking CSS, a layout change and
an unassociated hidden label. Opening its dialog exposes an unnamed button.
The test checks browser states directly. Timing varies between machines,
so the Go test suite uses synthetic numeric measurements for budget checks.

### Reading the lab and axe outputs

- A `lab` entry includes `url`, `template`, `form_factor`,
  `lighthouse_version`, `browser_version`, `budgets` and 3–15 `runs`.
  Each budget or run contains `lcp_ms`, `tbt_ms` and `cls`. The lab compares
  each metric's median with its own declared budget. The fixture's 200 ms
  total blocking time budget is a proposed lab limit. It cannot establish
  real user INP. Compare only equivalent devices and test configurations.
- Diagnostic tags identify audits to review for images, scripts, layout shifts
  and blocking resources. Optional same-origin resource examples show peak
  transfer bytes across navigations. Inspect the trace before attributing a
  regression to an individual file.
- Each `axe` state contains its URL, state, axe version, passed-rule count
  and findings. The [axe-core](https://github.com/dequelabs/axe-core/blob/develop/doc/API.md)
  helper runs WCAG A and AA tags through 2.2 in the main document. It discards
  markup and hashes selector paths. Matching fingerprints suggest a shared
  component. Confirm its identity across templates. The report keeps
  `violation` separate from `needs_review`, with criteria, impact and
  zero-based scan references.
- To add initial-state scans to selected pages in the optional renderer,
  install the experience dependencies and set `"axe": true` in the render
  plan. An unavailable worker is not a passing scan. Interactive modal tests
  run only in the synthetic lab. Automated checks have [known limits](https://playwright.dev/docs/accessibility-testing).
  They cannot establish full accessibility conformance.
