package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func scheduleFixture(t *testing.T) (Plan, Options, *time.Time) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/schedule/audit.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	now, _ := time.Parse(time.RFC3339, p.StartAt)
	p.EveryMinutes = 5
	return p, Options{Dir: filepath.Join(t.TempDir(), "jobs"), Now: func() time.Time { return now }}, &now
}

func emitBundle(_ context.Context, job Job) (Result, error) {
	for _, name := range packageFiles {
		if err := os.WriteFile(filepath.Join(job.Output, name), []byte("fixture:"+name), 0600); err != nil {
			return Result{}, err
		}
	}
	return Result{RunID: job.PreviousRunID + 1, Pages: 2, Findings: 3, Completion: "exhausted"}, nil
}

func TestPlanRejectsUnsafeInstructionsAndLimits(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/schedule/audit.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, patch := range [][2]string{
		{`"version": 1`, `"version": 2`}, {`"version": 1`, `"version": 1,"version":1`}, {`"id":`, `"ID":`},
		{`"id":`, `"command":"sh","id":`}, {`"id":`, `"callback":"https://outside.example","id":`}, {`"id":`, `"report_dir":"../existing","id":`},
		{`weekly-audit`, `../other`}, {`weekly-audit`, `a/b`}, {`https://example.org/`, `https://name:private@example.org/`},
		{`https://example.org/`, `file:///etc/example`}, {`https://example.org/`, `https://example.org/?token=private`},
		{`"latest"`, `"catch_up"`}, {`"retain": 4`, `"retain": 0`}, {`"max_depth": 2,`, ``}, {`"max_urls": 25`, `"max_urls": 0`},
		{`"max_bytes": 33554432`, `"max_bytes": null`}, {`"every_minutes": 10080`, `"every_minutes": 0`},
		{`"max_requests": 75`, `"max_requests": 25000`}, {`"max_duration_seconds": 180`, `"max_duration_seconds": 7200`},
		{`"delay_seconds": 1`, `"delay_seconds": -1`}, {`09:00:00Z`, `09:00:00`},
	} {
		bad := bytes.Replace(raw, []byte(patch[0]), []byte(patch[1]), 1)
		if _, err := Parse(bad); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid plan accepted or exposed: %v", patch)
		}
	}
	if _, err := Parse(append(raw, '{', '}')); err == nil {
		t.Fatal("accepted trailing data")
	}
}

func TestSchedulePreviewAndMissedRuns(t *testing.T) {
	for _, policy := range []string{"latest", "skip"} {
		t.Run(policy, func(t *testing.T) {
			p, o, now := scheduleFixture(t)
			p.Missed = policy
			base := *now
			seen := []Notice{}
			o.Notify = func(n Notice) error { seen = append(seen, n); return nil }
			o.DryRun = true
			*now = base.Add(-time.Second)
			if err := Run(t.Context(), p, o, nil); err != nil || seen[0].Status != "preview_not_due" || seen[0].Next != p.StartAt {
				t.Fatalf("preview %v %+v", err, seen)
			}
			if _, err := os.Stat(o.Dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("preview wrote data")
			}
			o.DryRun = false
			calls := 0
			exec := func(ctx context.Context, job Job) (Result, error) { calls++; return emitBundle(ctx, job) }
			tick := func(d time.Duration) Notice {
				t.Helper()
				*now = base.Add(d)
				if err := Run(t.Context(), p, o, exec); err != nil {
					t.Fatal(err)
				}
				return seen[len(seen)-1]
			}
			if n := tick(0); n.Status != "completed" || n.RunID != 1 {
				t.Fatal(n)
			}
			if n := tick(time.Second); n.Status != "not_due" || calls != 1 {
				t.Fatal(n)
			}
			n := tick(17 * time.Minute)
			if policy == "latest" && (n.Status != "completed" || calls != 2 || n.Missed != 2) || policy == "skip" && (n.Status != "skipped" || calls != 1 || n.Missed != 3) {
				t.Fatalf("backlog %+v", n)
			}
			if n := tick(17 * time.Minute); n.Status != "not_due" {
				t.Fatal(n)
			}
			if n := tick(15 * time.Minute); n.Status != "not_due" {
				t.Fatal("clock rollback repeated a job")
			}
			if n := tick(20 * time.Minute); n.Status != "completed" || n.Missed != 0 {
				t.Fatal(n)
			}
			before := calls
			p.URL = "https://elsewhere.example/"
			*now = base.Add(25 * time.Minute)
			if err := Run(t.Context(), p, o, exec); err == nil || calls != before {
				t.Fatal("changed plan dispatched")
			}
		})
	}
}

func TestScheduleLockContention(t *testing.T) {
	p, o, _ := scheduleFixture(t)
	attempts := 0
	err := Run(t.Context(), p, o, func(ctx context.Context, job Job) (Result, error) {
		attempts++
		err := Run(ctx, p, o, func(ctx context.Context, job Job) (Result, error) { attempts++; return emitBundle(ctx, job) })
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("contention lost: %v", err)
		}
		return emitBundle(ctx, job)
	})
	if err != nil || attempts != 1 {
		t.Fatalf("duplicate run: %v %d", err, attempts)
	}
	if err := Run(t.Context(), p, o, emitBundle); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestScheduleRetentionPreservesUserData(t *testing.T) {
	for _, change := range []string{"none", "added", "edited", "symlink", "replaced directory"} {
		t.Run(change, func(t *testing.T) {
			p, o, now := scheduleFixture(t)
			p.Retain = 1
			dir := filepath.Join(o.Dir, p.ID)
			old := filepath.Join(dir, bundleName(0))
			unrelated := filepath.Join(t.TempDir(), "baseline.db")
			if err := os.WriteFile(unrelated, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			o.Database = unrelated
			var last Notice
			o.Notify = func(n Notice) error { last = n; return nil }
			if err := Run(t.Context(), p, o, emitBundle); err != nil {
				t.Fatal(err)
			}
			var err error
			switch change {
			case "added":
				err = os.WriteFile(filepath.Join(old, "notes.md"), []byte("user notes"), 0600)
			case "edited":
				err = os.WriteFile(filepath.Join(old, "report.json"), []byte("mine"), 0600)
			case "symlink":
				path := filepath.Join(old, "summary.md")
				if err = os.Remove(path); err == nil {
					err = os.Symlink(unrelated, path)
				}
			case "replaced directory":
				if err = os.Rename(old, old+"-saved"); err == nil {
					err = os.Symlink(old+"-saved", old)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			*now = now.Add(5 * time.Minute)
			if err = Run(t.Context(), p, o, emitBundle); err != nil {
				t.Fatal(err)
			}
			_, err = os.Stat(filepath.Join(old, "technical.html"))
			if change == "none" {
				if !errors.Is(err, os.ErrNotExist) || last.Removed != 1 {
					t.Fatal("owned package was not retired")
				}
			} else if err != nil || last.Protected != 1 {
				t.Fatalf("modified bundle touched: %v, %+v", err, last)
			}
			b, err := os.ReadFile(unrelated)
			if err != nil || string(b) != "unchanged" {
				t.Fatal("retention touched database or symlink target")
			}
			if _, err = os.Stat(filepath.Join(dir, bundleName(1), "technical.html")); err != nil || last.RunID != 2 {
				t.Fatal("new report missing")
			}
		})
	}
}

func TestScheduleInterruptedOrFailedSlotNeverRepeats(t *testing.T) {
	for _, status := range []string{"failed", "cancelled", "interrupted"} {
		t.Run(status, func(t *testing.T) {
			p, o, _ := scheduleFixture(t)
			var statuses []string
			o.Notify = func(n Notice) error { statuses = append(statuses, n.Status); return nil }
			path := filepath.Join(o.Dir, p.ID, "state.json")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var claimed []byte
			err := Run(ctx, p, o, func(_ context.Context, job Job) (Result, error) {
				var err error
				claimed, err = os.ReadFile(path)
				if err != nil || !bytes.Contains(claimed, []byte(`"status":"running"`)) {
					t.Fatal("dispatched before durable claim")
				}
				if status == "cancelled" {
					cancel()
				}
				return Result{RunID: 17}, errors.New("sensitive private diagnostic")
			})
			if err == nil {
				t.Fatal("failed run reported success")
			}
			if status == "interrupted" {
				// Simulate process exit after the claim and before final status.
				if err = os.WriteFile(path, claimed, 0600); err != nil {
					t.Fatal(err)
				}
			}
			err = Run(t.Context(), p, o, func(context.Context, Job) (Result, error) { t.Fatal("repeated slot"); return Result{}, nil })
			if err != nil || statuses[len(statuses)-1] != "not_due" || statuses[len(statuses)-2] != status {
				t.Fatalf("bad status sequence %v %v", statuses, err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || bytes.Contains(raw, []byte("sensitive")) {
				t.Fatal("saved a private diagnostic")
			}
			var s state
			if json.Unmarshal(raw, &s) != nil || s.Status != status {
				t.Fatal("interruption evidence lost")
			}
			s.Last++
			changed, _ := json.Marshal(s)
			if err := os.WriteFile(path, changed, 0600); err != nil {
				t.Fatal(err)
			}
			if Run(t.Context(), p, o, emitBundle) == nil {
				t.Fatal("accepted damaged state")
			}
		})
	}
}

// The notice about the last crash is lost. The crawl that is due runs all the same.
func TestLostNoticeAfterACrash(t *testing.T) {
	p, o, _ := scheduleFixture(t)
	path := filepath.Join(o.Dir, p.ID, "state.json")
	var claimed []byte
	_ = Run(t.Context(), p, o, func(context.Context, Job) (Result, error) {
		claimed, _ = os.ReadFile(path)
		return Result{}, errors.New("crash")
	})
	if err := os.WriteFile(path, claimed, 0o600); err != nil {
		t.Fatal(err)
	}
	now := o.Now().Add(time.Duration(p.EveryMinutes) * time.Minute)
	o.Now = func() time.Time { return now }
	gone := errors.New("nobody listens")
	o.Notify = func(Notice) error { return gone }
	runs := 0
	err := Run(t.Context(), p, o, func(ctx context.Context, job Job) (Result, error) { runs++; return emitBundle(ctx, job) })
	if runs != 1 || !errors.Is(err, gone) || strings.Count(err.Error(), gone.Error()) != 1 {
		t.Error(runs, err)
	}
}

func TestForegroundWaitCanBeCancelled(t *testing.T) {
	p, o, _ := scheduleFixture(t)
	synctest.Test(t, func(t *testing.T) {
		o.Now = time.Now
		p.StartAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		o.Foreground = true
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := make(chan error, 1)
		go func() {
			result <- Run(ctx, p, o, func(context.Context, Job) (Result, error) { return Result{}, errors.New("unexpected execution") })
		}()
		synctest.Wait()
		cancel()
		if !errors.Is(<-result, context.Canceled) {
			t.Fatal("foreground wait ignored cancellation")
		}
	})
}

func TestScheduleProtectsDatabasePathsAndWorkspace(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "evidence.db")
	if err := PrepareDatabase(path, true); err == nil {
		t.Fatal("recreated lost evidence")
	}
	if err := PrepareDatabase(path, false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0077 != 0 {
		t.Fatal("new SQLite file readable by others")
	}
	if err := os.Symlink(path, path+"-wal"); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDatabase(path, true); err == nil {
		t.Fatal("accepted a symlink as a database sidecar")
	}
	p, o, _ := scheduleFixture(t)
	if err := os.MkdirAll(o.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(o.Dir, p.ID)
	if err := os.Symlink(tmp, dir); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), p, o, emitBundle); err == nil {
		t.Fatal("followed a symlink workspace")
	}
	p.ID = "other"
	dir = filepath.Join(o.Dir, p.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes"), []byte("user"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), p, o, emitBundle); err == nil {
		t.Fatal("adopted an unrelated directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote outside a recognized workspace")
	}
}
