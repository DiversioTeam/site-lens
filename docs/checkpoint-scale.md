# Scheduler checkpoint scale

This local microbenchmark measures one in-memory snapshot and restore
with a queue of synthetic URLs. It checks that the restored scheduler
has the same discovery, scheduled and pending counts and selects the same
first eight [worker candidates](crawl-workers.md). It issues no requests.

```sh
go test ./internal/crawl -run '^$' -bench '^BenchmarkCheckpointRoundTrip$' \
  -benchtime=1x -benchmem -count=3
```

## Local measurements

Observed on 11 December 2026 with Go 1.27.5 on macOS arm64, Apple M4 Pro,
14 logical CPUs, no race detector. Values are medians of three single
round trips with other work running. Bytes are decimal.

| Pending URLs | Scheduler JSON bytes | Median elapsed | Median cumulative allocation |
|---:|---:|---:|---:|
| 1,000 | 226,902 | 14.9 ms | 6.15 MB |
| 10,000 | 2,305,903 | 133.5 ms | 67.19 MB |
| 100,000 | 23,455,904 | 2.26 s | 654.31 MB |

The 100,000-entry trials ranged from 1.60 to 2.59 seconds. Cumulative
allocation counts all Go allocations during the operation, including
temporary objects already collected. The entire benchmark process peaked
at 295,927,808 resident bytes, including initial queue construction,
both scheduler instances, all sizes and test runtime. To measure that
process separately from compilation, use a fresh output path. This is the
macOS command. On Linux, use `/usr/bin/time -v`.

```sh
work="$(mktemp -d)"
go test -c -o "$work/crawl.test" ./internal/crawl
/usr/bin/time -l "$work/crawl.test" -test.run='^$' \
  -test.bench='^BenchmarkCheckpointRoundTrip$' -test.benchtime=1x \
  -test.benchmem -test.count=3
```

## Interpretation

Every item is a short, depth-one catalog path with the same parent URL.
Hosts rotate across eight synthetic origins. Queue construction is outside
the timed operation. Real frontiers include longer URLs, skipped links,
manifest memberships and cached policy records. These can approach the
240 MiB scheduler cap much sooner. The full persisted checkpoint has a
separate 256 MiB cap that includes other run state.

Use these figures to monitor checkpoint size, validation cost and
allocation pressure. This test excludes network latency, extraction,
SQLite writes, locks, reporting, exports and end-to-end crawl throughput.
Measure those independently before selecting production limits.
