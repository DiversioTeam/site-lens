# Schedule a local audit

Site Lens checks a single trusted, local plan only when explicitly invoked.
It can check once or run in the foreground. A due job uses the built-in
HTTP crawler and writes an offline report on this machine. It never
installs cron entries, starts a background service, sends notifications
over the network or evaluates commands from a plan.

## Preview without contacting a site

Use the checked-in [weekly example](../testdata/schedule/audit.json)
with a fixed evaluation time.

```sh
site-lens schedule --file testdata/schedule/audit.json --dir ./local-audits \
  --once --dry-run --at 2026-12-21T09:00:00Z
```

With no previous state, this previews the 21 December slot and skips the
two earlier slots. Preview performs no HTTP requests and creates no files
or database. Use `--at` only with `--once --dry-run`. Other invocations
use the system clock.

## Run an authorized job

Make a private copy of the example as `my-audit.json`. Set its URL to
an authorized site, choose a new local ID, review the limits and set the
first due time. Use the same directory each time.

```sh
# Check for a due slot, run at most one crawl and exit.
site-lens schedule --file my-audit.json --dir ./local-audits --once

# Alternatively, hold the job lock, check now and wait for later slots.
site-lens schedule --file my-audit.json --dir ./local-audits --foreground
```

Stop the foreground process with Ctrl+C or SIGTERM. An in-flight request
uses the crawl cancellation context. Local report writes can finish before
the process exits. A failed or cancelled job exits with an error. The slot
stays consumed. Check its recorded run ID and partial evidence before
choosing a separate manual re-crawl.

### Plan fields

Supply one UTF-8 flat JSON object of up to 64 KiB. All fields are required.
Unknown fields, duplicate keys, nulls and nested objects are rejected.

| Field | Meaning |
|---|---|
| `version` | Integer 1 |
| `id` | 1–48 lowercase ASCII letters, digits, hyphens and underscores, beginning with a letter |
| `url` | Absolute HTTP(S) URL up to 4,096 bytes, without credentials, query or fragment |
| `start_at` | RFC 3339 timestamp with zone and whole seconds |
| `every_minutes` | Fixed interval of 1–525,600 minutes from the start instant |
| `missed` | `latest` or `skip` |
| `retain` | 1–365 successful report packages |
| `max_urls` | 1–10,000 logical attempts per run |
| `max_depth` | 0–16 levels. Zero selects the seed alone |
| `max_requests` | 1–20,000 network requests, including redirects and auxiliary lookups |
| `max_bytes` | 1–1,073,741,824 decoded response bytes |
| `max_duration_seconds` | 1–3,600 seconds for crawl requests. Local analysis and report writing can take additional time |
| `delay_seconds` | 0–60 seconds between page attempts. Use a considerate delay on public sites |

The restricted profile uses one worker, default user agent and language,
mandatory robots checks, scoped redirects, no retries and the standard
[request policy](crawler-robots.md). It has no external-host crawling,
browser worker, authenticated session, user-supplied executable, webhook
or automatic sharing. The global `--config` flag is rejected. Review and
approve any external delivery separately.

## Missed slots, locks and recovery

- Slots are fixed UTC instants. A single due slot remains eligible until
  the following interval. If more than one slot is due, `latest` runs
  only the newest and counts all earlier slots as skipped. With `skip`,
  the entire backlog including the newest due slot is consumed without
  crawling. Neither policy replays a series of old requests.
- One process owns an advisory lock on `<dir>/<id>` for the entire
  invocation, including foreground waits. Another invocation targeting
  it fails immediately. Use a trusted local filesystem supporting
  exclusive locks. A second directory or ID is a separate job. Two jobs
  aimed at the same website can overlap, so avoid that arrangement.
- An atomic, synced state update records the current slot before the
  first crawl request. A crash can leave a `running` receipt. The next
  normal start records `interrupted` and never automatically repeats
  that slot. This favors avoiding duplicate requests. It cannot promise
  a report for every slot.
- State is bound to the normalized plan fields and absolute database
  path. Altering them requires a new ID or a fresh workspace. Preserve the
  previous directory and database. A changed checksum or an unrecognized
  nonempty directory prevents execution. The checksum detects accidental
  changes and supplies no authentication.

## Local evidence and retention

The private job directory contains `state.json`, `crawl.db` and a report
folder per completed slot. Use an explicit global `--db` to select a
different database. Only scheduled runs use the project slug
`scheduled-<id>`. Each new report compares to the previous successful
job run when available. A completed report can still describe partial
crawl coverage or unknown scores.

Console notices appear as JSON alongside normal crawl progress. If nobody can
receive them, the command ends with an error after the crawl that was due. The state
file keeps up to 64 recent slot events, including start, skips, completion,
failure, cancellation and interruption. Look for the run ID, next due
instant, saved-page and finding counts, completion reason, report folder,
and any `protected` packages. A preview or an early `not_due` check leaves
the event history untouched.

Retention applies only to the five known files in old successful report
directories recorded by this job. Before retirement, Site Lens compares
the file set and content digest and refuses symlinks. Added files,
modified reports or missing entries leave that package outside automatic
cleanup. A partial report after a crash may also need manual inspection.
No SQLite file, database row or unrelated directory is removed by this
policy. Plan disk space for database growth separately.

## Verification

```sh
go test -race ./internal/schedule ./cmd/site-lens -run 'Schedule|Foreground|PlanRejects'
```

Synthetic tests cover cancellation, contention, clock rollback, both
missed-slot policies, interruption recovery, modified reports and symlinks.
The CLI fixture confirms that an immediate second invocation sends no
requests, disallowed paths stay unvisited and old crawl evidence remains
available after report retirement.
