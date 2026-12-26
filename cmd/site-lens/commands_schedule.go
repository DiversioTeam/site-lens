package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/schedule"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func cmdSchedule(args []string, globalFlags map[string]string) error {
	ctx, stop := signalContext()
	defer stop()
	return scheduleCommand(ctx, args, globalFlags, time.Now)
}

func scheduleCommand(ctx context.Context, args []string, globalFlags map[string]string, now func() time.Time) error {
	if err := validateFlags(args, "file dir at", "once foreground dry-run", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args)
	once, foreground, preview := boolFlag(flags, "once"), boolFlag(flags, "foreground"), boolFlag(flags, "dry-run")
	if globalFlags["config"] != "" {
		return errors.New("schedule uses a restricted local plan and cannot accept --config")
	}
	if flags["file"] == "" || flags["dir"] == "" || once == foreground || preview && foreground {
		return errors.New("schedule requires --file, --dir and exactly one of --once or --foreground; --dry-run requires --once")
	}
	if raw := flags["at"]; raw != "" {
		at, err := time.Parse(time.RFC3339, raw)
		if !preview || err != nil {
			return errors.New("schedule --at requires --once --dry-run and an RFC 3339 timestamp")
		}
		now = func() time.Time { return at }
	}
	if fi, e := os.Lstat(flags["file"]); e != nil || !fi.Mode().IsRegular() {
		return errors.New("schedule expects an ordinary plan file")
	}
	file, err := os.Open(flags["file"])
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(file, schedule.MaxPlanBytes+1))
	file.Close()
	if err != nil {
		return err
	}
	plan, err := schedule.Parse(raw)
	if err != nil {
		return err
	}
	// Validate the seed before creating the workspace or claiming a slot.
	runtime, err := scheduleRuntime(plan)
	if err != nil {
		return err
	}
	if err = crawl.NewScheduler(runtime, nil).AddSeed(runtime.SeedURL, 0); err != nil {
		return err
	}
	opts := schedule.Options{Dir: flags["dir"], Database: globalFlags["db"], Foreground: foreground, DryRun: preview, Now: now,
		Notify: func(n schedule.Notice) error {
			if err := json.NewEncoder(os.Stdout).Encode(n); err != nil {
				return fmt.Errorf("write notice: %w", err)
			}
			return nil
		}}
	return schedule.Run(ctx, plan, opts, executeScheduled)
}

func scheduleRuntime(p schedule.Plan) (seo.RuntimeConfig, error) {
	seed, _, err := ensureHTTPURL(p.URL)
	if err != nil {
		return seo.RuntimeConfig{}, errors.New("invalid scheduled crawl seed")
	}
	d := config.Default().Crawl
	return seo.RuntimeConfig{
		SeedURL: seed, NormalizationVersion: normalize.Version, MaxURLs: p.MaxURLs, MaxDepth: p.MaxDepth,
		MaxRequests: p.MaxRequests, MaxRequestsPerOrigin: p.MaxRequests, MaxBytes: p.MaxBytes,
		MaxDurationSeconds: p.MaxDurationSeconds, Delay: p.DelaySeconds, UserAgent: d.UserAgent, AcceptLanguage: d.AcceptLanguage,
		Timeout: min(d.Timeout, p.MaxDurationSeconds), RespectRobots: true, FollowRedirects: true, Concurrency: 1,
	}, nil
}

func executeScheduled(ctx context.Context, job schedule.Job) (schedule.Result, error) {
	var result schedule.Result
	if err := context.Cause(ctx); err != nil {
		return result, err
	}
	runtime, err := scheduleRuntime(job.Plan)
	if err != nil {
		return result, err
	}
	seed, u, err := ensureHTTPURL(runtime.SeedURL)
	if err != nil {
		return result, err
	}
	if err := schedule.PrepareDatabase(job.Database, job.PreviousRunID > 0); err != nil {
		return result, err
	}
	db, err := storage.Open(job.Database)
	if err != nil {
		return result, err
	}
	warnDatabase(job.Database)
	defer db.Close()
	project, err := resolveProject(db, map[string]string{"project": "scheduled-" + job.Plan.ID}, u.Host)
	if err != nil {
		return result, err
	}
	site, err := resolveSite(db, project.ID, seed, u.Host)
	if err != nil {
		return result, err
	}
	options := adapter.ReportLoadOptions{}
	if job.PreviousRunID > 0 {
		prior, err := db.GetRun(job.PreviousRunID)
		if err != nil {
			return result, err
		}
		if prior == nil || prior.SiteID != site.ID || prior.State != string(seo.RunCompleted) {
			return result, errors.New("schedule report baseline no longer matches the database")
		}
		options.CompareRunID = &job.PreviousRunID
	}
	sched := crawl.NewScheduler(runtime, nil)
	seed, err = settleSeed(seed, sched.LookupSeed(ctx, seed, nil), programName()+" crawl run")
	if err != nil {
		return result, err
	}
	runtime.SeedURL = normalize.RedactURL(seed)
	if err := sched.BindSeed(runtime); err != nil {
		return result, err
	}
	if err := sched.AddSeed(seed, 0); err != nil {
		return result, err
	}
	snapshot, err := storage.MarshalConfig(&runtime)
	if err != nil {
		return result, err
	}
	if err := context.Cause(ctx); err != nil {
		return result, err
	}
	run, err := db.CreateRun(site.ID, snapshot)
	if err != nil {
		return result, err
	}
	result.RunID = run.ID
	if err := executeCrawl(ctx, db, config.Default(), run, runtime, sched, nil, []string{seed}, crawl.ProgressOptions{ClosedFrontier: true}, nil); err != nil {
		return result, err
	}
	if err := context.Cause(ctx); err != nil {
		return result, err
	}
	data, err := adapter.LoadReportData(db, run.ID, options)
	if err != nil {
		return result, fmt.Errorf("scheduled report: %w", err)
	}
	if err := context.Cause(ctx); err != nil {
		return result, err
	}
	if _, err := writePackage(db.Path(), data, job.Output, false); err != nil {
		return result, err
	}
	result.Pages = data.Coverage.SavedHTMLPages
	for _, n := range data.SeverityCounts {
		result.Findings += n
	}
	result.Completion = data.Run.CompletionReason
	return result, nil
}
