package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type auditOptions struct {
	out, host string
	resumed   bool
}

func cmdAudit(args []string, global map[string]string) error {
	if err := validateFlags(args, "max-urls delay out user-agent", "no-sitemaps", 1); err != nil {
		return fmt.Errorf("audit: %w. Use site-lens audit <url> [--no-sitemaps] [--user-agent <name>] [--max-urls <n>] [--delay <s>] [--out dir]", err)
	}
	flags, pos := parseFlags(args)
	_, u, err := ensureHTTPURL(pos[0])
	if err != nil {
		return err
	}
	opts := auditOptions{out: flags["out"], host: strings.ReplaceAll(u.Hostname(), ":", "-")}
	if opts.out != "" {
		if strings.ContainsAny(opts.out, "\r\n") {
			return fmt.Errorf("choose a folder name without line breaks")
		}
		opts.out = filepath.Clean(opts.out)
		if _, err := os.Lstat(opts.out); err == nil {
			return fmt.Errorf("%s already exists. Choose a new folder with --out", opts.out)
		} else if !os.IsNotExist(err) {
			return err
		}
		// Find out now whether the folder can be made, not after the crawl.
		dir, err := opts.directory()
		if err != nil {
			return fmt.Errorf("cannot create the report folder: %w. Choose another one with --out", err)
		}
		if err := os.Remove(dir); err != nil {
			return err
		}
	}
	if !boolFlag(flags, "no-sitemaps") {
		flags["discover-sitemaps"] = flagValueTrue
	}

	return cmdCrawlRun(flags, pos, global, &opts)
}

// Claim the directory in one step, even if another audit finishes at the same time.
func (a auditOptions) directory() (string, error) {
	if a.out != "" {
		if err := os.MkdirAll(filepath.Dir(a.out), 0700); err != nil {
			return "", err
		}
		return a.out, os.Mkdir(a.out, 0700)
	}
	a.host = a.host[:min(200, len(a.host))]
	base := "site-lens-report-" + a.host + "-" + time.Now().UTC().Format(time.DateOnly)
	dir := base
	for i := 2; ; i++ {
		if err := os.Mkdir(dir, 0700); !os.IsExist(err) {
			return dir, err
		}
		dir = fmt.Sprintf("%s-%d", base, i)
	}
}

// Compare all five files with the copy recorded when the audit paused.
func auditDigest(dir string) string {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	h := sha256.New()
	for _, name := range []string{report.FileReportJSON, report.FileSummaryMarkdown, report.FileStakeholderHTML, report.FileTechnicalHTML, report.FileManifestJSON} {
		path := filepath.Join(dir, name)
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			return ""
		}
		fmt.Fprintln(h, st.Size())
		f, err := os.Open(path)
		if err != nil {
			return ""
		}
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return ""
		}
	}
	return fmt.Sprintf(`{"sha256":"%x"}`, h.Sum(nil))
}

func (a auditOptions) write(db *storage.DB, id int64, stats *crawl.OrchestratorStats, settings seo.RuntimeConfig, remaining int, pace time.Duration) error {
	paused := stats.CompletionReason == "paused"
	data, err := adapter.LoadReportData(db, id, adapter.ReportLoadOptions{EvaluateInMemory: paused, IncludeSiteHistory: !paused, IncludeAnalytics: !paused})
	if err != nil {
		return fmt.Errorf("load run %d: %w", id, err)
	}
	dir, digest, err := db.PausedAuditPath(id)
	if err != nil {
		return err
	}
	kind := ""
	if paused {
		kind = "paused_audit"
	}
	if data.RunKey, err = reportRunKey(db.Path(), data); err != nil {
		return err
	}
	// Another report can take an empty folder first. Then this one needs its own.
	save := func(dir string) (*report.PackageManifest, error) {
		undo, err := claimReportFolder(dir, data)
		if err != nil {
			return nil, err
		}
		m, err := saveBundle(db, data, dir, false, false, kind)
		if m == nil {
			undo()
		}
		return m, err
	}
	var manifest *report.PackageManifest
	if digest != "" && auditDigest(dir) == digest {
		manifest, err = save(dir)
	} else if a.out != "" {
		if dir, err = a.directory(); err == nil {
			manifest, err = save(dir)
		}
	}
	if manifest == nil && (a.resumed || a.out == "") {
		if a.out != "" || digest != "" {
			println("The earlier report folder was changed or cannot be written. The new report is in another folder.")
		}
		a.out = ""
		if dir, err = a.directory(); err == nil {
			manifest, err = save(dir)
		}
	}
	if err != nil {
		if manifest != nil {
			println(filepath.Join(dir, manifest.StakeholderFile))
		}
		return fmt.Errorf("save report for run %d: %w. Choose a writable folder and run %s --db=%s report generate --run %d --out review", id, err, programName(), shellQuote(db.Path()), id)
	}
	if paused {
		println("Unfinished report")
		println(filepath.Join(dir, manifest.StakeholderFile))
		return nil
	}
	printf("Run %d. ", id)
	for _, notice := range stats.Notices {
		print(notice, " ")
	}
	printf("%d read, %s saved, %d failed, %d waiting.", data.Run.Read, pageCount(stats.SavedPages), data.Run.Failed, data.Run.Waiting)
	if n := data.Coverage.OutsideSeedPath; n != nil && *n > 0 {
		printf(" %d outside the starting path.", *n)
	}
	if data.Run.Elsewhere > 0 {
		printf(" %d on another site.", data.Run.Elsewhere)
	}
	if data.Run.Limited > 0 {
		printf(" %d cut short by the limits of this crawl.", data.Run.Limited)
	}
	if data.Run.Refused > 0 {
		printf(" %d asked us to come later.", data.Run.Refused)
	}
	if data.Run.Closed > 0 {
		printf(" %d need a sign-in or refused us.", data.Run.Closed)
	}
	if data.Run.NotAllowed > 0 {
		printf(" %d not allowed by robots.txt.", data.Run.NotAllowed)
	}
	reason := data.Health.UnavailableReason
	partial := data.Discovery != nil && data.Discovery.Partial
	// Stopping at the size of the sample is a choice of this program.
	if partial && data.Discovery.SampleOnly() {
		partial = false
		if data.Run.Waiting > 0 && reason == "Discovery sources are incomplete" {
			reason = "Crawl ended with untested URLs"
		}
	}
	if data.Health.Overall == nil {
		print(" No score for the whole site.")
		switch reason {
		case "Discovery sources are incomplete":
			print(" The list of pages may be incomplete.")
		case "Crawl ended with untested URLs":
			if data.Run.Waiting > 0 {
				print(" Some addresses are still waiting.")
			}
		default:
			printf(" %s.", reason)
		}
	}
	if data.SampleHealth.Overall != nil && data.Health.Overall == nil {
		printf(" Sample score %d/100.", *data.SampleHealth.Overall)
	}
	if data.Health.Overall != nil {
		printf(" Score %d/100.", *data.Health.Overall)
	}
	if partial {
		for _, m := range data.Discovery.Manifests {
			if m.PartialReason == "scope" && m.URL != "" && !sameOrigin(m.URL, settings.SeedURL) {
				_, site, _ := ensureHTTPURL(settings.SeedURL)
				_, other, err := ensureHTTPURL(m.URL)
				reason := "it uses a different port or scheme"
				if err == nil && site != nil && other.Hostname() != site.Hostname() {
					reason = "it is on another host"
				}
				printf(" Skipped %s because %s. Check the sitemap address.", m.URL, reason)
			}
		}
	} else if stats.QueueLen > 0 && stats.Attempted == settings.MaxURLs && reason == "Crawl ended with untested URLs" {
		n := stats.Attempted + stats.QueueLen
		if n > min(settings.MaxRequests, settings.MaxRequestsPerOrigin) || stats.QueueLen > remaining {
			printf(" Check the request limits first (max_requests %d, max_requests_per_origin %d).", settings.MaxRequests, settings.MaxRequestsPerOrigin)
		} else if len(stats.Notices) == 0 && data.Coverage.DispositionCounts["rate_limited"] == 0 && data.Coverage.DispositionCounts["robots_unavailable"] == 0 {
			if data.Discovery != nil && data.Discovery.SampleLimit > 0 {
				print(" The site has more addresses than we counted.")
			}
			printf(" Try --max-urls %d to check more pages.", n)
			// People plan their day around a slow site.
			wait := time.Duration(n) * pace
			if limit := time.Duration(settings.MaxDurationSeconds) * time.Second; limit > 0 && wait > limit {
				print(" Raise max_duration_seconds as well.")
			}
			if wait >= 90*time.Minute {
				printf(" That takes at least %.0f hours.", math.Ceil(wait.Hours()))
			} else if wait >= 2*time.Minute {
				printf(" That takes at least %.0f minutes.", math.Ceil(wait.Minutes()))
			}
		}
	}
	println()
	for _, r := range report.FirstRequests(data, 3) {
		printf("%s — %s", r.Request, r.Scope)
		if len(r.Examples) > 0 {
			printf(" (%s)", r.Examples[0])
		}
		println()
	}
	// Scripts read the path from the last line.
	println("Report for the owner below. Repair steps are in technical.html beside it.")
	println(filepath.Join(manifest.PackageDir, manifest.StakeholderFile))
	return nil
}

func pageCount(n int) string {
	if n == 1 {
		return "1 page"
	}
	return fmt.Sprintf("%d pages", n)
}

func sitemapLimitNotice(n int) {
	status.clear()
	fmt.Fprintf(os.Stderr, "Read the first %d sitemap entries. That is enough for a sample of this size.\n", n)
}
