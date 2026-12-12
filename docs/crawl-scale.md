# SQLite crawl storage benchmark

The [scale benchmark](../internal/storage/scale_test.go) measures the cost
of storing a synthetic crawl, joining its edges to destination pages,
streaming its anchor occurrences and loading all its page records. It
runs locally on temporary disk databases with no HTTP requests.

## Reproduce

Run from the repository root with the Go toolchain and modules installed.
Allow space for a separate database, write-ahead log and build cache.

```sh
go test -run '^$' -bench '^BenchmarkCrawlScale$' -benchmem \
  -benchtime=1x -count=1 -timeout=6m ./internal/storage
```

An ordinary test run skips the benchmark. Use `-count=5` or more for
performance comparisons. Keep the hardware, filesystem, Go and SQLite
versions, batch size, and concurrent work comparable across samples.
The checks enforce row counts, order, transaction isolation and repeated
anchors. They impose no time or memory threshold.

## Fixture

Each run starts with an empty file-backed SQLite database in WAL mode.
A numbered page on a reserved example domain links to its successor and
a page 17 steps ahead, wrapping around the graph. Every twentieth page
replaces the second target with an unsaved URL. Every tenth page links
to its successor a second time with different text.

Each input page carries one successful HTTP attempt, its response hop, a
short English sentence, a hash and a single passage. The benchmark uses
the storage package's regular `InsertAttempts`, `InsertPages` and
`InsertLinks` methods. Each call runs its own transaction. A batch of
250 pages therefore spans three transactions. The one-page case models
the serial adapter's call frequency. The batched cases explore the
storage APIs directly.

| Pages | Unique edges | Anchor occurrences | Edges with saved targets |
|---:|---:|---:|---:|
| 1,000 | 2,000 | 2,100 | 1,950 |
| 10,000 | 20,000 | 21,000 | 19,500 |
| 100,000 | 200,000 | 210,000 | 195,000 |

## Local baseline

A single rehearsal on 11 December 2026 used Go 1.27.5, macOS 27.3 on arm64,
an Apple M4 Pro, 14 logical processors available to Go and
`modernc.org/sqlite` v1.50.1. Values are rounded. These are synthetic
storage measurements. They exclude polite delays, network transfers,
parsing, scheduling, checkpoint persistence, rule evaluation, report
building, browser execution and exports.

| Pages | Batch | Write ms | Pages/s | Transaction p95 ms | DB growth MiB | Busy reply µs |
|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 1 | 412.5 | 2,425 | 0.263 | 1.555 | 17.00 |
| 1,000 | 250 | 45.48 | 21,989 | 6.821 | 1.555 | 13.88 |
| 10,000 | 250 | 575.2 | 17,387 | 10.11 | 15.43 | 13.29 |
| 100,000 | 250 | 6,348 | 15,753 | 11.22 | 155.4 | 13.25 |

| Pages | Batch | Target join ms | Anchor stream ms | List pages ms | Write heap MiB | List retained MiB | Allocations |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 1 | 1.352 | 2.138 | 3.876 | 3.871 | 0.990 | 269,408 |
| 1,000 | 250 | 1.407 | 1.884 | 3.628 | 4.708 | 0.991 | 227,546 |
| 10,000 | 250 | 15.25 | 21.27 | 35.32 | 4.757 | 9.164 | 2,272,905 |
| 100,000 | 250 | 181.8 | 240.5 | 409.7 | 4.893 | 90.72 | 22,726,141 |

### Reading the measurements

- **Writes and disk.** Throughput divides pages by the combined duration
  of the three write methods across batches. The p95 measures whole call
  latency, including statement preparation and commit. The 1,000-page
  batched case has only 12 such calls. Database growth is the main file
  size difference after explicit WAL checkpoints on both ends. Transient
  WAL, temporary files and filesystem allocation are outside that number.
- **Writers.** A first connection holds an uncommitted update to a run.
  A second connection verifies that the old value is still visible and
  attempts a write with zero busy timeout. Busy reply measures how long
  that call takes to return `SQLITE_BUSY`. The second connection must be
  able to write after the first rolls back. This tests contention
  behavior. Long-running lock waits and writer fairness remain unmeasured.
- **Reads.** An aggregate left join matches internal targets by run and
  normalized page URL. The streaming measurement uses `VisitGraphAnchors`
  to join stored edges and occurrences, decode each row and count the
  repeated labels. `ListPages` materializes the full ordered slice. Reads
  follow writes on the same machine and can benefit from warm caches.
- **Memory.** Write heap is the highest sampled Go `HeapAlloc` after a
  completed batch, including any still-live fixture data. List retained
  measures the heap difference across a full page read, with garbage
  collection before and after and the result kept alive. Neither value
  is peak process memory. Go's `B/op` and `allocs/op` cover the timed
  storage calls and reads across one graph. They exclude fixture
  construction, database setup, the lock probe and explicit GC.

The 1,000-page comparison suggests testing bounded write batches against
the pause and rollback guarantees. At 100,000 pages, the full page list
held about 91 MiB even with very short bodies. Measure streaming report
generation on richer fixtures before setting a large-site memory budget.
