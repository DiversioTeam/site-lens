package crawl

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// BenchmarkCheckpointRoundTrip measures the cost of preserving a pending
// frontier. It excludes setup and makes no HTTP requests or SQLite writes.
// The same ordered worker prefix must be selected after every round trip.
func BenchmarkCheckpointRoundTrip(b *testing.B) {
	for _, n := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprintf("%d", n), func(b *testing.B) {
			cfg := seo.RuntimeConfig{SeedURL: "https://seed.example/", MaxDepth: 1, Concurrency: maxBatchWorkers, CrawlExternal: true}
			s := NewScheduler(cfg, nil)
			for i := range n {
				raw := fmt.Sprintf("https://site-%d.example/catalog/%d", i%maxBatchWorkers, i)
				if err := s.AddDiscovered(raw, cfg.SeedURL, 0, false); err != nil {
					b.Fatal(err)
				}
			}
			o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: NewFetcher(FetcherConfig{MaxFileSize: defaultMaxFileSize}), Progress: ProgressOptions{ClosedFrontier: true}})
			want := o.batchPrefix(0)
			if len(want) != maxBatchWorkers {
				b.Fatalf("initial batch size %d", len(want))
			}
			var size int
			b.ReportAllocs()
			for b.Loop() {
				raw, err := s.Snapshot()
				if err != nil {
					b.Fatal(err)
				}
				size = len(raw)
				fresh := NewScheduler(cfg, nil)
				if err := fresh.Restore(raw); err != nil {
					b.Fatal(err)
				}
				o.scheduler = fresh
				if !slices.Equal(want, o.batchPrefix(0)) || fresh.Metrics() != s.Metrics() {
					b.Fatal("replayed frontier differs")
				}
			}
			b.ReportMetric(float64(size), "checkpoint-bytes")
		})
	}
}
