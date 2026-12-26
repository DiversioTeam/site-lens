package storage

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type pausedFixture struct {
	db       *DB
	id       int64
	cp       seo.CrawlCheckpoint
	metrics  seo.RunMetrics
	coverage seo.CrawlCoverage
}

func checkpointFixture(t *testing.T) pausedFixture {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "checkpoint.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	const first = "https://example.test/"
	const next = first + "next"
	project, err := db.CreateProject("audit", "Audit", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, first, "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{"max_urls":2}`)
	if err != nil {
		t.Fatal(err)
	}
	id := run.ID
	if _, err := db.TransitionRun(id, "queued", "running"); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAttempts([]URLAttempt{{RunID: id, RawURL: first, NormalizedURL: first, StatusCode: new(200), AttemptNumber: 1, FinalURL: first,
		Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: first, StatusCode: 200, Termination: "success"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertPages([]SavedPage{{RunID: id, RawURL: first, NormalizedURL: first, ContentType: "text/html", Title: "Original", StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertLinks([]Link{{RunID: id, SourceURL: first, TargetURL: next, Placement: "main", IsInternal: true}}); err != nil {
		t.Fatal(err)
	}
	return pausedFixture{
		db: db, id: id,
		cp:       seo.CrawlCheckpoint{Version: 1, ConfigHash: strings.Repeat("a", 64), Payload: json.RawMessage(` { "queue": ["https://example.test/next"], "depth": 1 } `)},
		metrics:  seo.RunMetrics{Discovered: 3, Scheduled: 2, Attempted: 1, SavedPages: 1},
		coverage: seo.CrawlCoverage{CompletionReason: "paused", NormalizationVersion: "url-v3", Dispositions: map[string]string{first: "evaluated", next: "paused"}},
	}
}

func (f pausedFixture) pause(t *testing.T) {
	t.Helper()
	if err := f.db.PauseRun(f.id, f.cp, f.metrics, f.coverage); err != nil {
		t.Fatal(err)
	}
}

func (f pausedFixture) check(t *testing.T, db *DB, paused bool) {
	t.Helper()
	run, err := db.GetRun(f.id)
	if err != nil || run == nil {
		t.Fatalf("get run: %+v, %v", run, err)
	}
	c, err := db.LoadCheckpoint(f.id)
	if err != nil {
		t.Fatal(err)
	}
	v, err := db.RunCoverage(f.id)
	if err != nil {
		t.Fatal(err)
	}
	if paused {
		if run.State != "paused" || run.PausedAt == nil || run.Discovered != 3 || run.Scheduled != 2 || run.Attempted != 1 || run.SavedPages != 1 ||
			!reflect.DeepEqual(c, &f.cp) || !reflect.DeepEqual(v, f.coverage) {
			t.Fatalf("inconsistent pause: %+v, %+v, %+v", run, c, v)
		}
	} else if run.State != "running" || c != nil || !reflect.DeepEqual(v, seo.CrawlCoverage{}) {
		t.Fatalf("running with stale pause: %+v, %+v, %+v", run, c, v)
	}
	attempts, err := db.ListAttempts(f.id)
	if err != nil || len(attempts) != 1 || len(attempts[0].Hops) != 1 {
		t.Fatalf("attempt history changed: %+v, %v", attempts, err)
	}
	pages, err := db.ListPages(f.id)
	if err != nil || len(pages) != 1 || pages[0].Title != "Original" {
		t.Fatalf("saved page changed: %+v, %v", pages, err)
	}
	links, err := db.ListLinks(f.id)
	if err != nil || len(links) != 1 || links[0].TargetURL != "https://example.test/next" {
		t.Fatalf("link evidence changed: %+v, %v", links, err)
	}
}

func TestCheckpointLifecycle(t *testing.T) {
	f := checkpointFixture(t)
	f.check(t, f.db, false)
	f.pause(t)
	if err := f.db.PauseRun(f.id, f.cp, f.metrics, f.coverage); err == nil {
		t.Fatal("accepted repeated pause")
	}
	ro, err := OpenReadOnly(f.db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	f.check(t, ro, true)
	if err := ro.ResumeRun(f.id, f.cp); err == nil {
		t.Fatal("read-only connection resumed run")
	}
	for _, mutate := range []func(*seo.CrawlCheckpoint){
		func(c *seo.CrawlCheckpoint) { c.ConfigHash = strings.Repeat("b", 64) },
		func(c *seo.CrawlCheckpoint) { c.Payload = json.RawMessage(`{"queue":[]}`) },
		func(c *seo.CrawlCheckpoint) { c.Payload = json.RawMessage(strings.TrimSpace(string(c.Payload))) },
	} {
		other := f.cp
		mutate(&other)
		if err := f.db.ResumeRun(f.id, other); err == nil {
			t.Fatal("consumed stale checkpoint")
		}
	}
	f.check(t, ro, true)
	loaded, err := ro.LoadCheckpoint(f.id)
	if err != nil || loaded == nil {
		t.Fatalf("resume missing %v", err)
	}
	if err := f.db.ResumeRun(f.id, *loaded); err != nil {
		t.Fatal(err)
	}
	f.check(t, ro, false)
	run, err := ro.GetRun(f.id)
	if err != nil || run == nil || run.ResumedAt == nil || run.Attempted != 1 || run.Discovered != 3 {
		t.Fatalf("bad progress %+v, %v", run, err)
	}
	if err := f.db.ResumeRun(f.id, *loaded); err == nil {
		t.Fatal("consumed checkpoint twice")
	}
	f.cp.Payload = json.RawMessage(`{"queue":["https://example.test/two"]}`)
	f.pause(t)
	if err := f.db.ResumeRun(f.id, *loaded); err == nil {
		t.Fatal("consumed next pause with old payload")
	}
	f.check(t, ro, true)
	if err := f.db.ResumeRun(f.id, f.cp); err != nil {
		t.Fatal(err)
	}
	f.coverage.CompletionReason = "exhausted"
	if err := f.db.SaveCoverage(f.id, f.coverage); err != nil {
		t.Fatalf("final coverage blocked: %v", err)
	}
}

func TestCheckpointRollback(t *testing.T) {
	f := checkpointFixture(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := f.db.Conn().Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER interrupt_pause BEFORE INSERT ON crawl_checkpoints
	BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := f.db.PauseRun(f.id, f.cp, f.metrics, f.coverage); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("pause not interrupted: %v", err)
	}
	f.check(t, f.db, false)
	old, err := f.db.GetRun(f.id)
	if err != nil || old.Attempted != 0 || old.PausedAt != nil {
		t.Fatalf("partial metrics %+v %v", old, err)
	}
	exec("DROP TRIGGER interrupt_pause")
	f.pause(t)
	exec(`CREATE TRIGGER interrupt_resume BEFORE DELETE ON crawl_checkpoints
	BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := f.db.ResumeRun(f.id, f.cp); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("resume not interrupted: %v", err)
	}
	f.check(t, f.db, true)
	exec("DROP TRIGGER interrupt_resume")
	if err := f.db.ResumeRun(f.id, f.cp); err != nil {
		t.Fatal(err)
	}
	f.check(t, f.db, false)
}

func TestCheckpointInvalidInputs(t *testing.T) {
	f := checkpointFixture(t)
	for _, mutate := range []func(*pausedFixture){
		func(v *pausedFixture) { v.cp.ConfigHash = strings.Repeat("A", 64) },
		func(v *pausedFixture) { v.cp.ConfigHash = "xyz" },
		func(v *pausedFixture) { v.cp.Version = 2 },
		func(v *pausedFixture) { v.cp.Payload = json.RawMessage(`null`) },
		func(v *pausedFixture) { v.cp.Payload = json.RawMessage(`[]`) },
		func(v *pausedFixture) { v.cp.Payload = json.RawMessage(`{} {}`) },
		func(v *pausedFixture) { v.cp.Payload = json.RawMessage(`{"missing":}`) },
		func(v *pausedFixture) { v.metrics.SavedPages = 0 },
		func(v *pausedFixture) { v.metrics.Attempted = 2 },
		func(v *pausedFixture) { v.metrics.DepthReached = -1 },
		func(v *pausedFixture) { v.metrics.FailedAttempts = 1 },
		func(v *pausedFixture) { v.metrics.Scheduled = 0 },
		func(v *pausedFixture) { v.coverage.CompletionReason = "completed" },
		func(v *pausedFixture) { v.coverage.NormalizationVersion = "" },
	} {
		bad := f
		mutate(&bad)
		if err := f.db.PauseRun(f.id, bad.cp, bad.metrics, bad.coverage); err == nil {
			t.Fatalf("accepted invalid pause %+v", bad)
		}
	}
	f.check(t, f.db, false)
}

func TestCheckpointRejectsCorruption(t *testing.T) {
	for _, stmt := range []string{
		`UPDATE crawl_checkpoints SET payload_json='{"queue":[]}'`,
		`UPDATE crawl_checkpoints SET version=2`,
		`UPDATE crawl_checkpoints SET digest='changed'`,
		`UPDATE runs SET config_json='{}'`,
		`UPDATE runs SET discovered=4`,
		`UPDATE runs SET state='running'`,
		`UPDATE crawl_coverage SET dispositions_json='{}'`,
		`DELETE FROM crawl_coverage`,
		`DELETE FROM url_attempts`,
		`DELETE FROM saved_pages`,
	} {
		t.Run(stmt, func(t *testing.T) {
			f := checkpointFixture(t)
			f.pause(t)
			if _, err := f.db.Conn().Exec(stmt); err != nil {
				t.Fatal(err)
			}
			if c, err := f.db.LoadCheckpoint(f.id); err == nil || c != nil {
				t.Fatalf("loaded damaged checkpoint %+v", c)
			}
			if err := f.db.ResumeRun(f.id, f.cp); err == nil {
				t.Fatal("resumed damaged run")
			}
		})
	}
}

func TestCheckpointLegacyReadOnly(t *testing.T) {
	f := checkpointFixture(t)
	if _, err := f.db.Conn().Exec("DROP TABLE crawl_checkpoints"); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(f.db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	f.check(t, ro, false)
	if _, err := f.db.Conn().Exec("CREATE TABLE crawl_checkpoints(run_id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := ro.LoadCheckpoint(f.id); err == nil {
		t.Fatal("malformed checkpoint table treated as absent")
	}
}

func TestCheckpointCompetingResumes(t *testing.T) {
	f := checkpointFixture(t)
	f.pause(t)
	second, err := Open(f.db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	finished := make(chan error, 2)
	for _, db := range []*DB{f.db, second} {
		go func() { <-start; finished <- db.ResumeRun(f.id, f.cp) }()
	}
	close(start)
	a, b := <-finished, <-finished
	if (a == nil) == (b == nil) {
		t.Fatalf("expected one owner, got %v and %v", a, b)
	}
	f.check(t, f.db, false)
}

func accept(c seo.CrawlCheckpoint, _ Recovery) (seo.CrawlCheckpoint, error) { return c, nil }

func TestRecoveryUsesOneConnection(t *testing.T) {
	f := checkpointFixture(t)
	if err := f.db.RecoveryPoint(f.id, f.cp, f.metrics, f.coverage); err != nil {
		t.Fatal(err)
	}
	if got, err := f.db.RecoverRun(f.id, accept); err != nil || got != nil {
		t.Fatal(got, err)
	}
	if n := f.db.conn.Stats().OpenConnections; n != 1 {
		t.Fatalf("owner check opened %d connections", n)
	}
}

// A rejected recovery keeps every saved page. An accepted one names its cost.
func TestRecoveryAsksFirst(t *testing.T) {
	f := checkpointFixture(t)
	if err := f.db.RecoveryPoint(f.id, f.cp, f.metrics, f.coverage); err != nil {
		t.Fatal(err)
	}
	const later = "https://example.test/later"
	if err := f.db.InsertAttempts([]URLAttempt{{RunID: f.id, RawURL: later, NormalizedURL: later, StatusCode: new(200), AttemptNumber: 1, FinalURL: later,
		Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: later + "?1", StatusCode: 503, Termination: "retry"}, {Sequence: 2, Parent: 1, Try: 2, RequestURL: later, StatusCode: 200, Termination: "success"}}}}); err != nil {
		t.Fatal(err)
	}
	// robots.txt refused this one, so nobody asked for it.
	if err := f.db.InsertAttempts([]URLAttempt{{RunID: f.id, RawURL: "https://example.test/closed", NormalizedURL: "https://example.test/closed", AttemptNumber: 1, ErrorType: string(seo.AttemptRobotsDenied)}}); err != nil {
		t.Fatal(err)
	}
	// The redirect was asked for, its destination on another site was not.
	const social = "https://example.test/social"
	if err := f.db.InsertAttempts([]URLAttempt{{RunID: f.id, RawURL: social, NormalizedURL: social, AttemptNumber: 1, FinalURL: social, ErrorType: string(seo.AttemptOutOfScope),
		Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: social, StatusCode: 301, Termination: "redirect"}, {Sequence: 2, Parent: 1, Try: 1, RequestURL: "https://other.test/", Termination: string(seo.AttemptOutOfScope)}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.InsertPages([]SavedPage{{RunID: f.id, RawURL: later, NormalizedURL: later, ContentType: "text/html", StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.TransitionRun(f.id, "running", "failed"); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("other settings")
	if _, err := f.db.RecoverRun(f.id, func(c seo.CrawlCheckpoint, _ Recovery) (seo.CrawlCheckpoint, error) { return c, refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	pages, err := f.db.ListPages(f.id)
	run, runErr := f.db.GetRun(f.id)
	if err != nil || runErr != nil || len(pages) != 2 || run.State != "failed" {
		t.Fatal(len(pages), run, err, runErr)
	}
	// The plan changes nothing. A write that fails while the run resumes keeps
	// every page too, and the same plan works once the disk does.
	cp, plan, err := f.db.PlanRecovery(f.id, accept)
	if err != nil || plan == nil || plan.Pages != 1 || plan.Answers != 3 || plan.Attempts != 1 || !reflect.DeepEqual(plan.Requests, []string{later + "?1", later, social}) {
		t.Fatal(plan, err)
	}
	if _, err := f.db.conn.Exec("CREATE TRIGGER full BEFORE UPDATE OF resumed_at ON runs BEGIN SELECT RAISE(ABORT,'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.ResumeRun(f.id, *cp); err == nil {
		t.Fatal("resumed on a full disk")
	}
	pages, err = f.db.ListPages(f.id)
	run, runErr = f.db.GetRun(f.id)
	if err != nil || runErr != nil || len(pages) != 2 || run.State != "failed" {
		t.Fatal(len(pages), run, err, runErr)
	}
	if _, err := f.db.conn.Exec("DROP TRIGGER full"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.ResumeRun(f.id, *cp); err != nil {
		t.Fatal(err)
	}
	if err := f.db.ResumeRun(f.id, *cp); err == nil {
		t.Fatal("resumed twice")
	}
	if _, err := f.db.TransitionRun(f.id, "running", "failed"); err != nil {
		t.Fatal(err)
	}
	got, err := f.db.RecoverRun(f.id, accept)
	if err != nil || got == nil || got.Pages != 0 || got.Answers != 0 || len(got.Requests) != 0 {
		t.Fatal(got, err)
	}
	f.check(t, f.db, true)
}
