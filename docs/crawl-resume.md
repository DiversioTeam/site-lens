# Pause and resume a crawl

Use a deliberate pause to split a large job into small invocations on one
machine. The same SQLite run keeps its start time, original evidence, queue
order, rule inputs and remaining limits. A pause never authorizes extra
requests. Keep the database and all checkpoint data private.
Older pauses call a request limit `budget`. Resume reads it as `request_limit` and counts the address as left out.

## When an audit pauses

If you interrupt the first address lookup, run the original command again.
There is no confirmed starting address to resume yet.

After the first saved page, a pause writes an unfinished report. Open the
printed path now or use the printed command in the same folder to continue.
Keep the report folder in place. Resume updates the files if they are unchanged
and writable. Otherwise it prints a new folder.
A second Ctrl+C exits immediately and can leave the report incomplete.

HTTP 429 or 503 with a valid Retry-After means the site asked for a slower
pace. A 429 without a wait time also gets a short delay. The countdown
shows the next try. After two such refusals in a row on the same host,
the audit pauses only if it can still read another address. An audit tries a
refused address once more. A crawl uses its `retries` setting. Give the site
time before resuming. The two
refused addresses have their own count beside the failed ones. Resume continues with the waiting list.
Use a new audit to check those two addresses again.
After a redirect, a robots.txt refusal counts against the destination. A successful redirect clears the earlier host’s error count.

## Run in chunks

Choose an authorized URL. Substitute the run ID printed by the first
invocation. Use the same database and original settings file throughout.
If no file is needed, omit `--config` on every invocation.

```sh
site-lens --db audit.db --config settings.json crawl run https://example.org/ \
  --revision deploy-123 --max-urls 1000 --depth 4 --pause-after 100
site-lens --db audit.db crawl status --run 1
site-lens --db audit.db --config settings.json crawl resume --run 1 \
  --revision deploy-123 --pause-after 200
site-lens --db audit.db --config settings.json crawl resume --run 1
site-lens --db audit.db report generate --run 1 --read-only --out review
```

- Each `--pause-after N` allows **N additional logical attempts** in the
  current invocation. Failed requests and denials count. The original
  `--max-urls` is a ceiling across the entire run. Reaching it or draining
  the queue ends collection. Check `crawl status` before resuming.
- The first Ctrl-C or SIGTERM cancels waits and outstanding requests.
  An unfinished page goes back in the queue. Interrupted sitemap setup
  starts again with the remaining request allowance. Run the printed
  command from the same folder. Open the report at the printed path.
  Older scripts can keep using `--pause-on-interrupt`.
- A successful pause returns exit code zero and reports `paused` plus
  the remaining queue size. Reports mark incomplete coverage and withhold
  health scores. Final provider checks and the saved issue evaluation run
  only after the crawl loop finishes. If interrupted during final checks, resume keeps the saved site
  and provider checks and finishes the analysis without reading pages again. Run IDs remain local to their database.
- A paused run may span a deployment or a change in responses. The
  optional `--revision` on resume checks an expected identifier against
  the stored one. It cannot check the live deployment. Start a new run
  if you need clean before and after captures.

## What gets saved

The scheduler snapshot includes pending request spellings and comparison
keys, priorities, first parents, depth, previously seen identities, skips,
discovery inputs, owner seeds and parsed reusable robots directives.
Remaining global and per-origin requests, decoded bytes and active duration
carry forward. Idle time while paused does not consume active duration.
Robots freshness, crawl delay, Retry-After, domain backoff and the next
admission time use absolute timestamps. Expired or unsafe policies require
a new robots check and spend the original budget. [URL family caps](crawl-growth.md)
are reconstructed from admitted URLs and owner seeds.

The crawler reaches a completed attempt boundary before requesting a
checkpoint. The storage layer checks attempt and page counts and commits
the new state, counters, partial coverage and checkpoint together. Resume
validates the stored digest, source, configuration, scope, queue and budgets
before a single transaction consumes the exact paused record. Two callers
cannot claim the same checkpoint. A failed validation leaves the paused
run available. Digests detect accidental drift. Use trusted databases and
files because the digests are not signatures.

The configuration fingerprint covers crawl settings and defaults,
filters, policies, entity and locale configuration, recorded render plan,
extractor and URL versions, and any supplied worker's contents. It excludes
local output paths and chunk size. The inventory and manifest inputs are
already frozen. Do not supply them again. For an original render job,
supply the same trusted `--render-worker` explicitly on each resume.
Already selected pages, including unknown outcomes, count toward the
original browser limit.

## Limits and recovery

Resume needs a valid pause or recovery point.
A killed process, power failure, stopped or failed run may lack a
recovery point. Its saved pages stay in the database. To continue, the
addresses after the recovery point must be read again. The site can refuse
them the second time, or a limit can end the crawl first, and then they are
missing from the run. So the resume stops, says how many there are, and
changes nothing. Add `--read-again` to go on, or make a report of what is
saved. If the request limit leaves no room to read them again, the resume is
refused in any case. Going back and starting again are
one step in the database, so a full disk cannot leave half of it. Requests
that were open when the process ended count as sent, one for each worker at
most. If a sitemap address holds a key, an interrupted preparation cannot
continue, because the key is never saved. Start a new crawl. When the recorded process on this computer is gone,
list and status show the run as stopped. They leave the database unchanged.
Older runs and runs from other computers may lack this evidence.
Use the original executable and settings to resume an older checkpoint.

The scheduler snapshot is limited to 240 MiB, the enclosing checkpoint
and paused coverage to 256 MiB each. Waiting addresses with sign-in parameters such as `code`, `key`, `sid`
or `token` are left out. Only a masked address stays in the list of skipped links.
Pause and resume show the count. The run ends with `budget` even if all
other pages were read. Start a new crawl to read those links.
Invalid records and large queues can still prevent a safe pause. Prefer a limited inventory of public URLs and a private
working directory. A checkpoint failure is reported as an error. See the
[checkpoint measurements](checkpoint-scale.md) and [SQLite storage
benchmark](crawl-scale.md) before choosing a large sample.

## Verification

```sh
go test -race ./internal/crawl ./internal/storage ./cmd/site-lens \
  -run 'Checkpoint|Resume|Batch|Conditional'
```

Tests compare the ordered HTTP requests, documents, findings and graph
of a two-pause crawl to an uninterrupted control. They also cover competing
resumers, changed configuration, an aborted transaction, request limits,
robots expiry, redirected URLs, unavailable renderers and denied requests.

## Recovering a write error

Fix the write error, then use the printed resume command. It asks for
`--read-again` when saved work must be read once more. A resumed crawl
keeps its last checkpoint. A first crawl tries to save a recovery point
after its first attempt, then every 10 attempts, or every 50 while 5,000 or
more addresses wait.
A queue containing private addresses or too much data can prevent this.
Only a complete checkpoint can be restored. Work since that point can be
requested again. Those requests count towards the request limits. The report
counts the retained attempts once.

When all remaining hosts ask for more than a minute, an audit pauses
and prints the earliest time to continue in UTC. Resume after that time.
Two refusals only pause an audit with work and requests left.
A changed, occupied or unwritable report folder sends the new report to
a fresh folder. Open the last path printed by the command.

Recovery records the first completed batch and then the first batch
boundary at least 50 attempts after the last point. Before final checks
the crawler leaves out pending sign-in links. Recovery checks the writer
in the same transaction that restores the run.
