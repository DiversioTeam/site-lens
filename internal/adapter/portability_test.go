package adapter

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"testing"
)

// Use the topology from BenchmarkCrawlScale without the HTTP documents.
// Vertex i denotes https://example.test/guides/%06d/ with i substituted.
// Deduplication collapses repeated anchors. Unsaved targets have no vertex.
func portabilityGraph(n int) (out, in [][]int) {
	if n < 1000 || n > 1_000_000 || n%20 != 0 {
		panic("unsupported portability fixture size")
	}
	out, in = make([][]int, n), make([][]int, n)
	// Fixed-degree adjacency with flat backing arrays avoids two million
	// tiny allocations in the million-node input generator.
	targets, sources := make([]int, n*2), make([]int, n*2)
	for i := 0; i < n; i++ {
		out[i] = targets[2*i : 2*i : 2*i+2]
		in[i] = sources[2*i : 2*i : 2*i+2]
	}
	link := func(i, j int) {
		out[i] = append(out[i], j)
		in[j] = append(in[j], i)
	}
	for i := 0; i < n; i++ {
		link(i, (i+1)%n)
		if i%20 != 0 {
			link(i, (i+17)%n)
		}
	}
	return out, in
}

// Every route reaches its successor. The seed has only one outgoing link,
// so the first guide is required to reach the rest. Every twentieth vertex
// lacks its +17 shortcut and that destination requires its predecessor.
func portabilityDigest(tb testing.TB, counts []int) string {
	tb.Helper()
	hash := sha256.New()
	var b [8]byte
	for i, observed := range counts {
		want := 0
		switch {
		case i == 0:
			want = len(counts) - 1
		case i == 1:
			want = len(counts) - 2
		case i%20 == 16:
			want = 1
		}
		if observed != want {
			tb.Fatalf("vertex %d: got %d dominated pages, expected %d", i, observed, want)
		}
		binary.BigEndian.PutUint64(b[:], uint64(observed))
		hash.Write(b[:])
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func TestPortabilityTopology(t *testing.T) {
	out, in := portabilityGraph(1000)
	edges := 0
	for i := range out {
		edges += len(out[i])
	}
	if edges != 1950 || len(in[17]) != 1 || len(in[18]) != 2 {
		t.Fatal("fixture topology changed")
	}
	portabilityDigest(t, graphDominated(0, out, in))
}

// The ordinary test suite never allocates the large graphs. Explicitly opt
// in and use one iteration per size, repeating with -count if needed.
func BenchmarkPortabilityGraph(b *testing.B) {
	if os.Getenv("SITE_LENS_PORTABILITY_SCALE") != "1" {
		b.Skip("opt in using scripts/portability.py --scale")
	}
	for _, n := range []int{1000, 10000, 100000, 1000000} {
		b.Run(fmt.Sprintf("n%d", n), func(b *testing.B) {
			if b.N != 1 {
				b.Fatal("use -benchtime=1x")
			}
			runtime.GC()
			var initial, ready runtime.MemStats
			runtime.ReadMemStats(&initial)
			out, in := portabilityGraph(n)
			runtime.GC()
			runtime.ReadMemStats(&ready)
			b.ReportAllocs()
			b.ResetTimer()
			counts := graphDominated(0, out, in)
			b.StopTimer()
			runtime.KeepAlive(out)
			runtime.KeepAlive(in)
			b.ReportMetric(float64(n)/b.Elapsed().Seconds(), "vertices/s")
			b.ReportMetric(float64(2*n-n/20), "edges")
			b.ReportMetric((float64(ready.HeapAlloc)-float64(initial.HeapAlloc))/(1<<20), "input-MiB")
			b.Logf("n=%d sha256=%s", n, portabilityDigest(b, counts))
		})
	}
}
