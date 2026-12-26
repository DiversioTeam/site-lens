# Bounded multi-origin workers

The CLI defaults to one page request at a time. Use `crawl run --workers N`
to allow up to eight page workers when several independent, authorized
hosts are already queued. The setting is an upper bound. A crawl of a
single host still runs serially. This option grants no additional network
permissions and never changes crawl scope, filtering or robots policy.

For example, on an existing authorized multi-origin audit, add a worker
limit to the normal crawl command. Replace the URL, inventory, settings
file and printed run ID as appropriate.

```sh
site-lens --config settings.json crawl run https://example.org/ \
  --inventory routes.json --workers 3 --pause-after 100
site-lens --config settings.json crawl resume --run 1
```

The original worker setting is stored with the run. The CLI's explicit
`--workers` option controls concurrency. The legacy configuration field
`crawl.concurrency` does not opt a site into parallel requests.

## Eligibility

The scheduler checks the next consecutive queue entries in order. Each
host can occur at most once in a batch, even across different ports or
schemes. It stops at the first repeated or ineligible entry. It never
jumps ahead to find a faster host. With fewer than two eligible entries
the ordinary serial path runs.

- Use a profile with `crawl.follow_redirects` false and `crawl.retries`
  zero for batching. The normal defaults follow redirects and retry
  failures, so those runs stay serial. Keep them enabled if the audit
  needs the full redirect chain or retry history.
- Rendering, validator capture, conditional revalidation, priority queues
  and an open queue with additional producers use the serial path.
- With robots checks enabled, each origin must have an allowed cached
  policy that remains fresh for the entire request timeout. A cold
  origin first goes through normal single-page dispatch. A pending
  crawl delay, backoff or Retry-After also blocks parallel admission.
  Keep robots checks enabled.
- The scheduler verifies that every candidate has per-origin capacity
  and the shared budget can cover every possible page request and body.
  It includes the extra byte used to detect oversized pages. Tight
  limits fall back to serial collection. Reservations still happen in
  the shared [request transport](crawler-robots.md).
- Logical URL and pause limits apply before launching any work. A batch
  can never exceed the remaining slots. For example, a pause after five
  attempts with four workers allows at most four followed by one.

## Ordering and interruptions

Only HTTP fetching runs concurrently. A bounded set of responses waits
for the slowest member. The orchestrator then records attempts, extracts
HTML, saves facts and admits newly discovered links in queue order. The
configured delay applies before the next batch or serial page. Network
completion order and elapsed times can vary between runs.

A pause requested while workers are active waits for the admitted batch
to finish. The remaining queue, charged requests, retry deadlines and
next admission time carry into the checkpoint. A hard cancellation stops
dispatch through the request context and ends the run without taking a
new checkpoint.

## Verification

```sh
go test -race ./internal/crawl -run '^TestBatch' -count=10
```

The tests use synthetic transports with explicit synchronization to
exercise concurrent fetches, ordered storage, same-host and budget
fallbacks, rate limits, cancellation and a pause followed by resume.

At startup the CLI shows how many pages can start together and why. With the default retries and redirects, it reads one page at a time.
