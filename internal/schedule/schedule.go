package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrLocked = errors.New("another process owns this local schedule")

type Job struct {
	Plan          Plan
	Database      string
	Output        string
	PreviousRunID int64
}

type Result struct {
	RunID      int64  `json:"run_id,omitempty"`
	Pages      int    `json:"pages,omitempty"`
	Findings   int    `json:"findings,omitempty"`
	Completion string `json:"completion,omitempty"`
}

// Execute is supplied by the application, never by the JSON document.
type Execute func(context.Context, Job) (Result, error)

type Notice struct {
	ID        string `json:"id"`
	At        string `json:"at"`
	Status    string `json:"status"`
	Due       string `json:"due,omitempty"`
	Next      string `json:"next,omitempty"`
	Missed    int64  `json:"skipped_slots,omitempty"`
	Report    string `json:"report,omitempty"`
	Removed   int    `json:"removed,omitempty"`
	Protected int    `json:"protected,omitempty"`
	Result
}

type Options struct {
	Dir        string
	Database   string
	Foreground bool
	DryRun     bool
	Now        func() time.Time
	Notify     func(Notice) error
}

func (o Options) notify(n Notice) error {
	if o.Notify == nil {
		return nil
	}
	return o.Notify(n)
}

// Run holds an exclusive lock throughout execution, including during a
// foreground wait. A one-shot invocation considers at most one due slot.
func Run(ctx context.Context, p Plan, o Options, execute Execute) error {
	if err := p.validate(); err != nil {
		return err
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(o.Dir) == "" || o.Foreground && o.DryRun || execute == nil && !o.DryRun {
		return errors.New("invalid schedule invocation")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	path, err := filepath.Abs(filepath.Join(o.Dir, p.ID))
	if err != nil {
		return err
	}
	database := filepath.Join(path, "crawl.db")
	if o.Database != "" {
		database, err = filepath.Abs(o.Database)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(path, database)
		if err != nil || filepath.IsLocal(relative) && relative != "crawl.db" {
			return errors.New("database cannot occupy the schedule's report or state paths")
		}
	}
	if strings.ContainsAny(database, "?#") {
		return errors.New("use a local database path without query or fragment")
	}
	w, err := openWorkspace(path, o.DryRun)
	if err != nil {
		return err
	}
	if w != nil {
		defer w.close()
	}
	s, err := w.load(p.digest(database), p.Retain)
	if err != nil {
		return err
	}
	start, _ := time.Parse(time.RFC3339, p.StartAt)
	if s.Last > (time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC).Unix()-start.Unix())/(int64(p.EveryMinutes)*60) {
		return errors.New("invalid schedule slot")
	}
	// A lost notice ends the command, but it must not cost a crawl that is due.
	var lost error
	tell := func(n Notice) {
		if err := o.notify(n); lost == nil {
			lost = err
		}
	}
	if s.Status == "running" && !o.DryRun {
		n := Notice{ID: p.ID, At: o.Now().UTC().Format(time.RFC3339), Status: "interrupted", Due: s.Notices[len(s.Notices)-1].Due}
		if err = w.save(&s, n); err != nil {
			return err
		}
		tell(n)
	}
	for {
		if err = context.Cause(ctx); err != nil {
			return err
		}
		now := o.Now().UTC()
		d := p.due(now, s.Last)
		n := Notice{ID: p.ID, At: now.Format(time.RFC3339), Next: d.Next.Format(time.RFC3339), Status: d.Action, Missed: d.Missed}
		if !d.Due.IsZero() {
			n.Due = d.Due.Format(time.RFC3339)
		}
		switch {
		case o.DryRun:
			n.Status = "preview_" + n.Status
			return o.notify(n)
		case d.Action == "not_due":
			tell(n)
		case d.Action == "skipped":
			s.Last = d.Slot
			if err = w.save(&s, n); err != nil {
				return err
			}
			tell(n)
		default:
			s.Last = d.Slot
			n.Status = "running"
			if err = w.save(&s, n); err != nil {
				return err
			}
			tell(n)
			n, err = w.dispatch(ctx, p, o, database, &s, n, execute)
			if n.Status != "" {
				tell(n)
			}
		}
		if err = errors.Join(err, lost); err != nil {
			return err
		}
		if !o.Foreground {
			return nil
		}
		timer := time.NewTimer(max(0, d.Next.Sub(o.Now())))
		select {
		case <-ctx.Done():
			timer.Stop()
			return context.Cause(ctx)
		case <-timer.C:
		}
	}
}

func (w *workspace) dispatch(ctx context.Context, p Plan, o Options, database string, s *state, n Notice, execute Execute) (Notice, error) {
	task := Job{Plan: p, Database: database}
	if len(s.Reports) > 0 {
		task.PreviousRunID = s.Reports[len(s.Reports)-1].RunID
	}
	err := context.Cause(ctx)
	if err == nil {
		task.Output, err = w.createBundle(s.Last)
	}
	if err == nil {
		n.Result, err = execute(ctx, task)
		if err == nil && n.RunID <= 0 {
			err = errors.New("schedule execution did not return a run ID")
		}
	}
	var digest string
	if err == nil {
		digest, err = w.bundleDigest(s.Last)
	}
	n.At = o.Now().UTC().Format(time.RFC3339)
	switch {
	case ctx.Err() != nil:
		n.Status = "cancelled"
		err = context.Cause(ctx)
	case err != nil:
		n.Status = "failed"
	default:
		n.Status = "completed"
		n.Report = bundleName(s.Last)
		s.Reports = append(s.Reports, bundle{Slot: s.Last, RunID: n.RunID, Digest: digest})
		for len(s.Reports) > p.Retain {
			if w.prune(s.Reports[0]) {
				n.Removed++
			} else {
				n.Protected++
			}
			s.Reports = s.Reports[1:]
		}
	}
	if err != nil && task.Output != "" {
		// Remove only an empty directory just created by this invocation.
		// Preserve partial evidence for inspection after any failure.
		_ = w.root.Remove(bundleName(s.Last))
	}
	if saveErr := w.save(s, n); saveErr != nil {
		return Notice{}, errors.Join(err, fmt.Errorf("record schedule state: %w", saveErr))
	}
	return n, err
}

// PrepareDatabase refuses aliases, preserves existing file permissions and
// creates new evidence files privately. Never recreate a lost baseline.
func PrepareDatabase(path string, requireExisting bool) error {
	missing := false
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		fi, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" {
				missing = true
			}
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || missing {
			return errors.New("schedule database requires ordinary files")
		}
	}
	if !missing {
		return nil
	}
	if requireExisting {
		return errors.New("schedule database missing; preserve the original database when resuming a schedule")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return f.Close()
}
