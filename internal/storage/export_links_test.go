package storage

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func exportLinksFixture(t *testing.T) (*DB, int64) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "links.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	project, err := db.CreateProject("sample", "Sample", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.test/", "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	id := run.ID
	if err := db.SetRunState(id, "paused"); err != nil {
		t.Fatal(err)
	}
	const source = "https://reader:private@example.test/?token=private"
	const first = "https://example.test/start?api_key=private"
	const final = "https://example.test/end?signature=private"
	const second = "https://example.test/stale"
	const saved = "https://example.test/saved"
	links := []Link{}
	for i, target := range []string{first, second, first, saved, "https://other.example/a", "https://other.example/b"} {
		anchor := "details"
		if i == 2 {
			anchor = "More\nhttps://example.test/events?token=private"
		}
		links = append(links, Link{RunID: id, SourceURL: source, TargetURL: target, AnchorText: anchor, IsInternal: i < 4, Placement: "navigation"})
	}
	if n, err := db.InsertLinks(links); err != nil || n != 5 {
		t.Fatalf("insert links %d: %v", n, err)
	}
	if _, err := db.Conn().Exec(`UPDATE links SET target_status=410 WHERE target_url='https://other.example/a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertPages([]SavedPage{{RunID: id, RawURL: saved, NormalizedURL: saved, StatusCode: 200}, {RunID: id, RawURL: second, NormalizedURL: second, StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAttempts([]URLAttempt{
		{RunID: id, RawURL: first, NormalizedURL: first, FinalURL: final, StatusCode: new(200), Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: first, StatusCode: 301, Termination: "redirect"}, {Sequence: 2, Parent: 1, Try: 1, RequestURL: final, StatusCode: 200, Termination: "success"}}},
		{RunID: id, RawURL: second, NormalizedURL: second, StatusCode: new(200)},
		{RunID: id, RawURL: second, NormalizedURL: second, ErrorType: "timeout", ErrorMessage: "private"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCoverage(id, seo.CrawlCoverage{CompletionReason: "paused", NormalizationVersion: "url-v3", Dispositions: map[string]string{"private": "paused"}}); err != nil {
		t.Fatal(err)
	}
	return db, id
}

func TestStreamLinksOccurrencesStatusAndScope(t *testing.T) {
	db, id := exportLinksFixture(t)
	other, err := db.CreateRun(1, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAttempts([]URLAttempt{{RunID: other.ID, RawURL: "https://example.test/stale", NormalizedURL: "https://example.test/stale", StatusCode: new(404)}}); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var rows []LinkExportRow
	s, err := ro.StreamLinks(t.Context(), id, false, func(r LinkExportRow) error {
		if len(rows) == 0 {
			// A separate writer can progress without changing the exported snapshot.
			if err := db.SetRunState(id, "running"); err != nil {
				return err
			}
			if _, err := db.InsertLinks([]Link{{RunID: id, SourceURL: "https://example.test/next", TargetURL: "https://example.test/added"}}); err != nil {
				return err
			}
		}
		rows = append(rows, r)
		return nil
	})
	if err != nil || s.Type != "summary" || s.Attempts != 3 || s.SavedPages != 2 || s.Rows != 6 || s.Edges != 5 || s.EdgesWithoutPositions != 0 || s.EdgesWithoutStatus != 2 || s.State != "paused" || s.CompletionReason == nil || *s.CompletionReason != "paused" || len(rows) != 6 {
		t.Fatalf("summary %+v, err %v", s, err)
	}
	for i, pos := range []int{1, 3, 2, 4, 5, 6} {
		r := rows[i]
		if r.Version != 1 || r.Type != "link" || r.Position == nil || *r.Position != pos || r.Placement != "navigation" || r.Internal != (i < 4) {
			t.Fatalf("row %d: %+v", i, r)
		}
	}
	if rows[0].EdgeID != rows[1].EdgeID || rows[0].Anchor == rows[1].Anchor || !strings.HasPrefix(rows[1].Anchor, "More\n") {
		t.Fatal("lost repeated anchor")
	}
	first := rows[0]
	if first.StatusSource != "latest_attempt" || first.AttemptID == nil || first.RedirectStatus == nil || *first.RedirectStatus != 301 || first.TargetStatus == nil || *first.TargetStatus != 200 || !strings.Contains(first.FinalURL, "/end?signature=redacted-") {
		t.Fatalf("redirect %+v", first)
	}
	if r := rows[2]; r.TargetStatus != nil || r.StatusSource != "latest_attempt" || r.ErrorType != "timeout" {
		t.Fatalf("stale status %+v", r)
	}
	if r := rows[3]; r.TargetStatus == nil || *r.TargetStatus != 200 || r.StatusSource != "saved_page" {
		t.Fatalf("page evidence %+v", r)
	}
	if r := rows[4]; r.TargetStatus == nil || *r.TargetStatus != 410 || r.StatusSource != "stored_link" {
		t.Fatalf("edge evidence %+v", r)
	}
	if r := rows[5]; r.TargetStatus != nil || r.StatusSource != "unobserved" {
		t.Fatalf("invented result %+v", r)
	}
	if raw, err := json.Marshal(rows); err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "reader:") {
		t.Fatal("sensitive URL or error leaked")
	}
	if empty, err := ro.StreamLinks(t.Context(), other.ID, false, func(r LinkExportRow) error { return errors.New("wrong run") }); err != nil || empty.Edges != 0 || empty.Attempts != 1 || empty.CompletionReason != nil {
		t.Fatalf("empty run %+v, %v", empty, err)
	}
}

func TestStreamLinksLegacy(t *testing.T) {
	db, id := exportLinksFixture(t)
	if _, err := db.Conn().Exec("DROP TABLE link_occurrences; DROP TABLE attempt_history; DROP TABLE crawl_coverage"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	legacy := func() {
		t.Helper()
		s, err := ro.StreamLinks(t.Context(), id, false, func(r LinkExportRow) error {
			if r.Position != nil || r.FinalURL != "" || r.RedirectStatus != nil {
				return errors.New("invented occurrence or history")
			}
			return nil
		})
		if err != nil || s.Rows != 5 || s.EdgesWithoutPositions != 5 || s.CompletionReason != nil || s.NormalizationVersion != nil {
			t.Fatalf("legacy %+v: %v", s, err)
		}
	}
	legacy()
	if _, err := db.Conn().Exec(graphSchema); err != nil {
		t.Fatal(err)
	}
	legacy()
	if _, err := db.Conn().Exec("DROP TABLE link_occurrences; CREATE TABLE link_occurrences(link_id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := ro.StreamLinks(t.Context(), id, false, func(r LinkExportRow) error { return nil }); err == nil {
		t.Fatal("swallowed a malformed table")
	}
}

func TestStreamLinksStopsBeforeSummary(t *testing.T) {
	db, id := exportLinksFixture(t)
	sentinel := errors.New("sink failure")
	calls := 0
	s, err := db.StreamLinks(t.Context(), id, false, func(LinkExportRow) error { calls++; return sentinel })
	if !errors.Is(err, sentinel) || calls != 1 || s.Type != "" {
		t.Fatalf("visitor failure ignored %d, %+v, %v", calls, s, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls = 0
	s, err = db.StreamLinks(ctx, id, false, func(LinkExportRow) error { calls++; cancel(); return nil })
	if err == nil || calls != 1 || s.Type != "" {
		t.Fatalf("cancel ignored %d, %+v, %v", calls, s, err)
	}
	if _, err := db.StreamLinks(t.Context(), id+1, false, func(LinkExportRow) error { return nil }); err == nil {
		t.Fatal("unknown run accepted")
	}
	if _, err := db.Conn().Exec(`UPDATE attempt_history SET hops_json='[{}]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StreamLinks(t.Context(), id, false, func(LinkExportRow) error { return nil }); err == nil {
		t.Fatal("corrupt history accepted")
	}
}

func TestStreamLinksRevalidatedStatus(t *testing.T) {
	db, id := exportLinksFixture(t)
	const target = "https://example.test/stale"
	if err := db.InsertAttempts([]URLAttempt{{RunID: id, RawURL: target, NormalizedURL: target, FinalURL: target, StatusCode: new(200),
		Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: target, StatusCode: 304, Termination: "revalidated", Conditional: true, RevalidatedFrom: 5, InheritedHeaders: []string{"content-type"}}}}}); err != nil {
		t.Fatal(err)
	}
	found := false
	_, err := db.StreamLinks(t.Context(), id, false, func(r LinkExportRow) error {
		if r.Target == target {
			found = true
			if r.TargetStatus == nil || *r.TargetStatus != 200 || r.WireStatus == nil || *r.WireStatus != 304 || r.RedirectStatus != nil || !r.Conditional || r.RevalidatedFrom != 5 || len(r.InheritedHeaders) != 1 || r.InheritedHeaders[0] != "content-type" {
				t.Fatalf("wrong status provenance %+v", r)
			}
		}
		return nil
	})
	if err != nil || !found {
		t.Fatalf("missing revalidation %v", err)
	}
}
