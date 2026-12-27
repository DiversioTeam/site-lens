package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// BenchmarkCrawlScale runs only when requested. One operation creates a new
// disk database, fills a fixed graph, then exercises joins and page loading.
// Fixture construction, schema setup and cleanup are outside the timer.
func BenchmarkCrawlScale(b *testing.B) {
	for _, fixture := range []struct{ size, batch int }{{1000, 1}, {1000, 250}, {10000, 250}, {100000, 250}} {
		b.Run(fmt.Sprintf("n%d/batch%d", fixture.size, fixture.batch), func(b *testing.B) {
			b.StopTimer()
			b.ReportAllocs()
			totals := map[string]float64{}
			for i := 0; i < b.N; i++ {
				scaleGraph(b, fixture.size, fixture.batch, totals)
			}
			for unit, total := range totals {
				b.ReportMetric(total/float64(b.N), unit)
			}
		})
	}
}

func scaleURL(i int) string { return fmt.Sprintf("https://example.test/guides/%06d/", i) }

// Every page links to its successor in a ring and one further target. Every
// twentieth second target is absent. Every tenth page repeats its first link.
func scaleBatch(id int64, n, start, count int) ([]URLAttempt, []SavedPage, []Link) {
	attempts := make([]URLAttempt, 0, count)
	pages := make([]SavedPage, 0, count)
	links := make([]Link, 0, 3*count)
	for i := start; i < start+count; i++ {
		source := scaleURL(i)
		title := fmt.Sprintf("Guide %06d", i)
		text := title + " explains a recurring question about the service."
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
		attempts = append(attempts, URLAttempt{RunID: id, RawURL: source, NormalizedURL: source, FinalURL: source, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html",
			Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: source, StatusCode: 200, Termination: "success"}}})
		next := scaleURL((i + 1) % n)
		other := scaleURL((i + 17) % n)
		if i%20 == 0 {
			other = scaleURL(n + i)
		}
		before := len(links)
		add := func(target, anchor string) {
			links = append(links, Link{RunID: id, SourceURL: source, TargetURL: target, IsInternal: true, Placement: "body", AnchorText: anchor})
		}
		add(next, "Next guide")
		add(other, "Further reading")
		if i%10 == 0 {
			add(next, "Continue")
		}
		pages = append(pages, SavedPage{RunID: id, RawURL: source, NormalizedURL: source, CanonicalURL: source, IsInternal: true,
			Title: title, H1: title, H1Count: 1, StatusCode: 200, ContentType: "text/html", Lang: "en", InternalLinksCount: len(links) - before,
			MainText: text, TextHash: hash, WordCount: 9,
			Passages: &seo.PassageSet{Items: []seo.Passage{{Order: 1, Kind: "p", Section: title, Text: text, Hash: hash, Locale: "en"}}}})
	}
	return attempts, pages, links
}

func scaleDiskBytes(b *testing.B, db *DB) int64 {
	b.Helper()
	var busy, log, done int
	if err := db.conn.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done); err != nil || busy != 0 {
		b.Fatalf("WAL checkpoint busy=%d: %v", busy, err)
	}
	info, err := os.Stat(db.Path())
	if err != nil {
		b.Fatal(err)
	}
	return info.Size()
}

func scaleMS(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func scaleGraph(b *testing.B, n, batch int, totals map[string]float64) {
	b.Helper()
	db, err := Open(filepath.Join(b.TempDir(), "sample.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("sample", "Sample", "")
	if err != nil {
		b.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, scaleURL(0), "example.test", "")
	if err != nil {
		b.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		b.Fatal(err)
	}
	id := run.ID
	if _, err = db.TransitionRun(id, "queued", "running"); err != nil {
		b.Fatal(err)
	}
	initial := scaleDiskBytes(b, db)
	durations := make([]time.Duration, 0, 3*n/batch)
	var writeTime time.Duration
	var peak uint64
	for i := 0; i < n; i += batch {
		attempts, pages, links := scaleBatch(id, n, i, batch)
		b.StartTimer()
		t0 := time.Now()
		if err := db.InsertAttempts(attempts); err != nil {
			b.Fatal(err)
		}
		t1 := time.Now()
		if saved, err := db.InsertPages(pages); err != nil || saved != batch {
			b.Fatalf("saved %d pages: %v", saved, err)
		}
		t2 := time.Now()
		if saved, err := db.InsertLinks(links); err != nil || saved != 2*batch {
			b.Fatalf("saved %d edges: %v", saved, err)
		}
		t3 := time.Now()
		b.StopTimer()
		writeTime += t3.Sub(t0)
		durations = append(durations, t1.Sub(t0), t2.Sub(t1), t3.Sub(t2))
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		peak = max(peak, mem.HeapAlloc)
	}
	slices.Sort(durations)
	totals["write-ms"] += scaleMS(writeTime)
	totals["pages/s"] += float64(n) / writeTime.Seconds()
	totals["tx-p95-ms"] += scaleMS(durations[(len(durations)*95-1)/100])
	totals["write-heap-MiB"] += float64(peak) / (1 << 20)
	totals["db-growth-MiB"] += float64(scaleDiskBytes(b, db)-initial) / (1 << 20)
	if attempts, pages, _, err := db.AttemptPageStats(id); err != nil || attempts != n || pages != n {
		b.Fatalf("counts %d / %d: %v", attempts, pages, err)
	}
	scaleWriterProbe(b, db, id, totals)

	b.StartTimer()
	start := time.Now()
	var edges, resolved int
	err = db.conn.QueryRow(`SELECT count(*),count(p.id)
		FROM links l LEFT JOIN saved_pages p ON p.run_id=l.run_id AND p.normalized_url=l.target_url
		WHERE l.run_id=? AND l.is_internal=1`, id).Scan(&edges, &resolved)
	totals["target-join-ms"] += scaleMS(time.Since(start))
	if err != nil || edges != 2*n || resolved != 2*n-n/20 {
		b.Fatalf("join %d / %d: %v", edges, resolved, err)
	}

	start = time.Now()
	anchors, repeats := 0, 0
	found, err := db.VisitGraphAnchors(id, func(a seo.GraphAnchor, _ bool) {
		anchors++
		if a.Position == 3 && a.Text == "Continue" {
			repeats++
		}
	})
	totals["anchor-stream-ms"] += scaleMS(time.Since(start))
	if err != nil || !found || anchors != 2*n+n/10 || repeats != n/10 {
		b.Fatalf("occurrences %d / %d: %v", anchors, repeats, err)
	}
	b.StopTimer()

	// Isolate the retained memory cost of the materializing reader from
	// temporary allocations made while inserting rows and scanning anchors.
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	b.StartTimer()
	start = time.Now()
	pages, err := db.ListPages(id)
	totals["list-ms"] += scaleMS(time.Since(start))
	b.StopTimer()
	if err != nil || len(pages) != n || pages[0].NormalizedURL != scaleURL(0) || pages[n-1].NormalizedURL != scaleURL(n-1) {
		b.Fatalf("page order or count %d: %v", len(pages), err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(pages)
	totals["list-live-MiB"] += (float64(after.HeapAlloc) - float64(before.HeapAlloc)) / (1 << 20)
}

// Use two independent handles to exercise WAL visibility and SQLite's
// single-writer behavior. No timeouts, sleeps or latency pass thresholds.
func scaleWriterProbe(b *testing.B, db *DB, id int64, totals map[string]float64) {
	b.Helper()
	ctx := b.Context()
	other, err := db.conn.Conn(ctx)
	if err != nil {
		b.Fatal(err)
	}
	defer other.Close()
	if _, err = other.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		b.Fatal(err)
	}
	tx, err := db.conn.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	const sql = `UPDATE runs SET attempted=1 WHERE id=?`
	if _, err := tx.Exec(sql, id); err != nil {
		b.Fatal(err)
	}
	var visible int
	if err := other.QueryRowContext(ctx, "SELECT attempted FROM runs WHERE id=?", id).Scan(&visible); err != nil || visible != 0 {
		b.Fatalf("dirty read %d: %v", visible, err)
	}
	start := time.Now()
	_, err = other.ExecContext(ctx, sql, id)
	totals["busy-us"] += float64(time.Since(start)) / float64(time.Microsecond)
	var se *sqlite.Error
	if !errors.As(err, &se) || se.Code()&0xff != sqlite3.SQLITE_BUSY {
		b.Fatalf("competing write: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		b.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, "UPDATE runs SET attempted=0 WHERE id=?", id); err != nil {
		b.Fatal(err)
	}
}
