package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/render"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Going back to a recovery point removes the records after it. A site can
// refuse them the second time, so only the user can decide that.
const readAgainFlag = "read-again"

func addressCount(r storage.Recovery) string {
	text := "address"
	if n := max(r.Answers, r.Pages); n > 1 {
		text = fmt.Sprintf("%d addresses", n)
	}
	if r.Pages > 0 {
		text += fmt.Sprintf(" (%s saved)", pageCount(r.Pages))
	}
	return text
}

func pauseAfter(flags map[string]string) (int, error) {
	s, ok := flags["pause-after"]
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("--pause-after requires a positive number of additional attempts")
	}
	return n, nil
}

// Cancel outstanding requests. The coordinator saves progress with a fresh context.
var crawlContext = normalContext

func normalContext(flags map[string]string) (context.Context, func(), <-chan struct{}) {
	ctx, cancel := context.WithCancelCause(context.Background())
	pause := make(chan struct{})
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go handleInterrupt(ctx, signals, pause, cancel, os.Exit)
	return ctx, func() { signal.Stop(signals); cancel(nil) }, pause
}

// Bind both the effective snapshot (including CLI overrides) and the
// operator's original crawl inputs. Exclude local DB paths, analytics,
// administrative settings and the invocation's chunk size.
func progressHash(cfg *config.Config, runtime seo.RuntimeConfig, worker string) (string, error) {
	return progressHashFor(extract.DefaultIssueRuleVersion, cfg, runtime, worker)
}

func progressHashFor(rules string, cfg *config.Config, runtime seo.RuntimeConfig, worker string) (string, error) {
	inputs := []any{1, validatorPrefix + rules, normalize.Version, rules, runtime, cfg.Crawl, cfg.ProviderPolicy, cfg.LocaleProfiles, cfg.LocaleThresholds, cfg.EntityProfiles}
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(inputs); err != nil {
		return "", err
	}
	if worker != "" {
		// No executable path is read back from storage. A resumed rendering
		// job must explicitly supply a worker with matching contents.
		info, err := os.Stat(worker)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err == nil && info.Mode().IsRegular() {
			f, err := os.Open(worker)
			if err != nil {
				return "", err
			}
			defer f.Close()
			io.WriteString(h, "worker\n")
			if _, err = io.Copy(h, f); err != nil {
				return "", err
			}
		} else {
			io.WriteString(h, "unavailable\n")
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func cmdCrawlResume(flags, globalFlags map[string]string) error {
	id, err := requiredRunID("crawl resume", flags)
	if err != nil {
		return err
	}
	chunk, err := pauseAfter(flags)
	if err != nil {
		return err
	}
	db, cfg, err := openSavedDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()
	run, err := db.GetRun(id)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("crawl resume: there is no run %d in this database (%s). Check --db and --run", id, db.Path())
	}
	ended := run.State == "failed" || run.State == "stopped"
	if run.State == string(seo.RunCompleted) {
		return finishedRun(db, run)
	}
	if run.State != string(seo.RunPaused) && !ended {
		return fmt.Errorf("crawl resume: run %d must be paused", id)
	}
	settings, err := storage.UnmarshalConfig(run.ConfigJSON)
	if err != nil || settings.SeedURL == "" {
		return fmt.Errorf("run %d uses incompatible saved settings", id)
	}
	if settings.NormalizationVersion != normalize.Version {
		return fmt.Errorf("run %d was paused with another URL comparison version (%s). Start a new crawl", id, settings.NormalizationVersion)
	}
	if revision, ok := flags["revision"]; ok && (!config.ValidRevision(revision) || revision != settings.SourceRevision) {
		return fmt.Errorf("run %d source revision differs from --revision", id)
	}
	hash, err := progressHash(cfg, *settings, flags["render-worker"])
	if err != nil {
		return err
	}
	site, err := db.GetSite(run.SiteID)
	if err != nil {
		return err
	}
	raw, _, err := ensureHTTPURL(settings.SeedURL)
	if err != nil || site == nil || raw != settings.SeedURL || !matchesSavedSeed(site.BaseDomain, *settings) {
		return fmt.Errorf("run %d has inconsistent seed and site", id)
	}
	older := fmt.Errorf("run %d was paused by an older version of Site Lens with other checks, so it cannot continue. Start a new crawl. Its pages are kept. Make a report with %s --db=%s report generate --run %d", id, programName(), shellQuote(db.Path()), id)
	if settings.RevalidateRunID > 0 {
		if settings.ValidatorVersion != validatorVersion {
			return older
		}
		if err := validateSource(db, *settings, site.ID); err != nil {
			return err
		}
	}
	filters, err := cfg.Crawl.Filters.Compile()
	if err != nil {
		return err
	}
	scheduler := crawl.NewScheduler(*settings, filters)
	var renderer crawl.PageRenderer
	if settings.Render != nil {
		r, err := render.New(scheduler, *settings, flags["render-worker"])
		if err != nil {
			return err
		}
		previous, err := db.ListRenders(id)
		if err != nil {
			return err
		}
		if err = r.RestoreUsage(len(previous)); err != nil {
			return err
		}
		renderer = r
	}
	discovery, err := db.RunDiscovery(id)
	if err != nil {
		return err
	}
	priorities := []string{raw}
	if discovery != nil && len(discovery.Inventory) > 0 {
		b, err := json.Marshal(discovery.Inventory)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != settings.InventoryDigest {
			return fmt.Errorf("run %d has an inconsistent inventory", id)
		}
		for _, item := range discovery.Inventory {
			if item.Priority > 0 {
				priorities = append(priorities, item.URL)
			}
		}
	} else if settings.InventoryDigest != "" {
		return fmt.Errorf("run %d is missing its inventory", id)
	}
	if err = cfg.ProviderPolicy.ValidateTargets(priorities); err != nil {
		return err
	}
	sameSettings := func(c seo.CrawlCheckpoint) error {
		if c.ConfigHash != hash {
			// Only the version differs if the hash fits earlier rules.
			for v := extract.RuleNumber(extract.DefaultIssueRuleVersion) - 1; v > 0; v-- {
				if old, err := progressHashFor(extract.RuleVersion(v), cfg, *settings, flags["render-worker"]); err == nil && old == c.ConfigHash {
					return older
				}
			}
			return fmt.Errorf("run %d has different crawl settings, versions or worker; supply the original --config and --render-worker when applicable", id)
		}
		return nil
	}
	accept := func(c seo.CrawlCheckpoint, r storage.Recovery) (seo.CrawlCheckpoint, error) {
		if err := sameSettings(c); err != nil {
			return c, err
		}
		if r.Pages+r.Answers > 0 && !boolFlag(flags, readAgainFlag) {
			return c, fmt.Errorf("run %d ended without a pause. To continue, the last %s must be read again. What cannot be read again is then missing from this run. Nothing has changed so far.\n"+
				"To continue, add --%s. To keep everything, make a report with %s --db=%s report generate --run %d", id, addressCount(r), readAgainFlag, programName(), shellQuote(db.Path()), id)
		}
		next, err := crawl.ChargeCheckpoint(*settings, filters, c, r.Requests, r.Closed, r.Pages+r.Answers > 0)
		if errors.Is(err, crawl.ErrNoRequestsLeft) {
			return c, fmt.Errorf("run %d cannot continue: %w. Its pages are kept. Make a report with %s --db=%s report generate --run %d", id, err, programName(), shellQuote(db.Path()), id)
		}
		return next, err
	}
	// Every check comes first. Going back to a recovery point removes the pages
	// after it, so a rejected resume must leave them alone.
	// The step back happens together with the start of the resumed crawl.
	var recovered *storage.Recovery
	var cp *seo.CrawlCheckpoint
	if ended {
		cp, recovered, err = db.PlanRecovery(id, accept)
		if err != nil {
			return err
		}
		if recovered == nil && run.SavedPages == 0 {
			return fmt.Errorf("crawl resume: run %d ended before it read a page. Start a new crawl", id)
		}
		if recovered == nil {
			return fmt.Errorf("crawl resume: run %d must be paused. This run kept no place to continue from. Its saved pages are still there, so make a report with %s --db=%s report generate --run %d", id, programName(), shellQuote(db.Path()), id)
		}
	}
	if cp == nil {
		if cp, err = db.LoadCheckpoint(id); err != nil {
			return err
		}
	}
	if cp == nil {
		return fmt.Errorf("run %d has no durable checkpoint", id)
	}
	if err := sameSettings(*cp); err != nil {
		return err
	}
	if err := crawl.CheckCheckpoint(*settings, filters, *cp); err != nil {
		return err
	}
	ctx, stop, pause := crawlContext(flags)
	defer stop()
	ctx, finish := watchCrawl(ctx)
	defer finish()
	progress := crawl.ProgressOptions{PauseAfter: chunk, PauseRequested: pause, ConfigHash: hash, Resume: cp, ClosedFrontier: true}
	var audit *auditOptions
	if settings.Audit {
		_, u, _ := ensureHTTPURL(raw)
		audit = &auditOptions{resumed: true, out: settings.AuditOut, host: strings.ReplaceAll(u.Hostname(), ":", "-")}
	}
	status.clear()
	printf("Resuming run %d for %s\n", id, normalize.RedactURL(raw))
	progress.ResumeCommand = resumeCommand(id, globalFlags, flags)
	if recovered != nil {
		run.Attempted = recovered.Attempts // The speed counts from there.
	}
	if recovered != nil && recovered.Pages > 0 {
		printf("The run ended without a pause. The last %s will be read again.\n", pageCount(recovered.Pages))
	}
	progress.RetrySetup = func(ctx context.Context) error {
		if err := readSitemaps(ctx, scheduler, settings.SitemapURLs, *settings, raw); err != nil {
			return err
		}
		discovery := scheduler.Discovery()
		if discovery != nil && discovery.SampleLimit > 0 {
			sitemapLimitNotice(discovery.SampleLimit)
		}
		return db.UpdateDiscovery(id, discovery)
	}
	return executeCrawl(ctx, db, cfg, run, *settings, scheduler, renderer, priorities, progress, audit)
}

// finishedRun says why a finished run cannot be resumed and what to do instead.
func finishedRun(db *storage.DB, run *storage.Run) error {
	coverage, err := db.RunCoverage(run.ID)
	if err != nil {
		return err
	}
	settings, err := storage.UnmarshalConfig(run.ConfigJSON)
	if err != nil {
		return err
	}
	progress := seo.SummarizeCrawl(run.Scheduled, run.Attempted, run.SavedPages, coverage.CompletionReason, coverage.Dispositions)
	not, err := db.NotFailed(run.ID)
	if err != nil {
		return err
	}
	why := "There is nothing left to read"
	switch {
	case (progress.Reason == "budget" || progress.Reason == "") && progress.Waiting > 0 && settings.MaxURLs > 0 && run.Attempted >= settings.MaxURLs:
		why = fmt.Sprintf("It reached --max-urls %d. To read more, start a new crawl with a higher number", settings.MaxURLs)
	case progress.Reason == "budget" && len(progress.Notices) > 0:
		why = strings.TrimSuffix(strings.Join(progress.Notices, " "), ".")
	case progress.Reason == "budget":
		why = "It reached a limit on requests, bytes or time. To read more, raise max_requests, max_requests_per_origin, max_bytes or max_duration_seconds and start a new crawl"
	case progress.Reason == "rate_limited" || not.Later > 0:
		why = "The site limited requests. Start a new crawl later"
	case slices.Contains(slices.Collect(maps.Values(coverage.Dispositions)), "depth"):
		why = "Pages further from the start were left out. Start a new crawl with a higher --depth to read them"
	case progress.Waiting > 0: // An old version did not note why the run ended.
		why = "Some addresses were not read. Start a new crawl to read them"
	}
	return fmt.Errorf("crawl resume: run %d is finished and cannot continue. %s", run.ID, why)
}

func matchesSavedSeed(domain string, cfg seo.RuntimeConfig) bool {
	_, u, err := ensureHTTPURL(cfg.SeedURL)
	if err != nil {
		return false
	}
	if cfg.OriginalSeedURL == "" {
		return u.Host == domain
	}
	_, original, err := ensureHTTPURL(cfg.OriginalSeedURL)
	return err == nil && (original.Host == domain || u.Host == domain) && crawl.SeedPartner(original, u)
}

func shellQuote(s string) string {
	if strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
func pathFlag(name, v string) string {
	sep := " "
	if _, command := commandHelpText[v]; command || strings.HasPrefix(v, "-") {
		sep = "="
	}
	return " --" + name + sep + shellQuote(v)
}

// programName repeats the path that started the program, so that a printed
// command also works when the folder is not on the search path.
func programName() string {
	if name := os.Args[0]; strings.ContainsRune(name, filepath.Separator) && strings.TrimSuffix(filepath.Base(name), ".exe") == "site-lens" {
		return shellQuote(name)
	}
	return "site-lens"
}

func resumeCommand(id int64, global, flags map[string]string) string {
	command := programName()
	for _, name := range []string{"db", "config"} {
		if v := global[name]; v != "" {
			command += pathFlag(name, v)
		}
	}
	command += fmt.Sprintf(" crawl resume --run %d", id)
	if worker := flags["render-worker"]; worker != "" {
		command += pathFlag("render-worker", worker)
	}
	return command
}

func handleInterrupt(ctx context.Context, signals chan os.Signal, pause chan struct{}, cancel context.CancelCauseFunc, exit func(int)) {
	select {
	case <-ctx.Done():
		return
	case <-signals:
		// Restore normal signal handling before starting the pause report.
		signal.Stop(signals)
		select {
		case <-signals:
			exit(130)
			return
		default:
		}
		close(pause)
		cancel(crawl.ErrInterrupt)
	}
}
