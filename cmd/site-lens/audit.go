package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type auditOptions struct{ out, host string }

func cmdAudit(args []string, global map[string]string) error {
	if err := validateFlags(args, "max-urls delay out", "no-sitemaps", 1); err != nil {
		return fmt.Errorf("audit: %w. Use site-lens audit <url> [--max-urls <n>] [--delay <s>] [--out dir]", err)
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

func (a auditOptions) write(db *storage.DB, id int64, stats *crawl.OrchestratorStats, settings seo.RuntimeConfig, remaining int) error {
	data, err := adapter.LoadReportData(db, id, adapter.ReportLoadOptions{IncludeSiteHistory: true, IncludeAnalytics: true})
	if err != nil {
		return fmt.Errorf("load run %d: %w", id, err)
	}
	dir, err := a.directory()
	if err != nil {
		return fmt.Errorf("create report folder for run %d: %w", id, err)
	}
	manifest, err := saveBundle(db, data, dir, false, false)
	if err != nil {
		if cleanup := os.RemoveAll(dir); cleanup != nil {
			return fmt.Errorf("run %d: %w (could not remove failed report: %v)", id, err, cleanup)
		}
		return fmt.Errorf("save report for run %d: %w", id, err)
	}
	fmt.Printf("Run %d. ", id)
	for _, notice := range stats.Notices {
		fmt.Print(notice, " ")
	}
	fmt.Printf("%d checked, %s saved, %d waiting.", stats.Attempted, pageCount(stats.SavedPages), stats.QueueLen)
	if data.Health.Overall == nil {
		fmt.Print(" No score for the whole site.")
		switch data.Health.UnavailableReason {
		case "Discovery sources are incomplete":
			fmt.Print(" The list of pages may be incomplete.")
		case "Crawl ended with untested URLs":
			fmt.Print(" Some addresses are still waiting.")
		default:
			fmt.Printf(" %s.", data.Health.UnavailableReason)
		}
	}
	if data.SampleHealth.Overall != nil && data.Health.Overall == nil {
		fmt.Printf(" Sample score %d/100.", *data.SampleHealth.Overall)
	}
	partial := data.Discovery != nil && data.Discovery.Partial
	if partial {
		for _, m := range data.Discovery.Manifests {
			if m.PartialReason == "scope" && m.URL != "" && !sameOrigin(m.URL, settings.SeedURL) {
				fmt.Print(" A sitemap is on another host. Check its address in robots.txt.")
				break
			}
		}
	} else if stats.QueueLen > 0 && stats.Attempted == settings.MaxURLs && data.Health.UnavailableReason == "Crawl ended with untested URLs" {
		n := stats.Attempted + stats.QueueLen
		if n > min(settings.MaxRequests, settings.MaxRequestsPerOrigin) || stats.QueueLen > remaining {
			fmt.Printf(" Check the request limits first (max_requests %d, max_requests_per_origin %d).", settings.MaxRequests, settings.MaxRequestsPerOrigin)
		} else if len(stats.Notices) == 0 && data.Coverage.DispositionCounts["rate_limited"] == 0 && data.Coverage.DispositionCounts["robots_unavailable"] == 0 {
			fmt.Printf(" Try --max-urls %d to check more pages.", n)
		}
	}
	fmt.Println()
	shown := 0
	for _, fix := range data.PriorityFixes {
		if len(fix.SampleURLs) == 0 {
			continue
		}
		action, ok := auditActions[fix.Code]
		if !ok {
			continue
		} // Site-wide checks have no affected page count.
		fmt.Printf("%s — %s (%s)\n", action, pageCount(fix.Affected), fix.SampleURLs[0])
		shown++
		if shown == 3 {
			break
		}
	}
	fmt.Println(filepath.Join(manifest.PackageDir, manifest.StakeholderFile))
	return nil
}

func pageCount(n int) string {
	if n == 1 {
		return "1 page"
	}
	return fmt.Sprintf("%d pages", n)
}

var auditActions = map[string]string{
	"canonical_cycle":                   "Choose one preferred address for these pages",
	"canonical_target_broken":           "Fix the broken preferred address",
	"invalid_hreflang":                  "Correct the language tags on alternate links",
	"unnamed_button":                    "Give each button a name",
	"unlabelled_form_field":             "Label each form field",
	"broken_urls":                       "Restore pages that could not be reached",
	"broken_key_urls":                   "Restore key pages that could not be reached",
	"missing_title":                     "Add a page title",
	"title_too_short":                   "Make the short title more specific",
	"title_too_long":                    "Shorten the page title",
	"template_variable_leak":            "Replace unfinished template text",
	"stale_year_in_title":               "Check the year in the title",
	"missing_meta_description":          "Add a short page description for search results",
	"meta_description_too_short":        "Make the page description more specific",
	"meta_description_too_long":         "Shorten the page description",
	"missing_h1":                        "Add a main heading",
	"multiple_h1":                       "Choose one main heading",
	"html_lang_missing":                 "Set the page language",
	"viewport_missing":                  "Set the page width for phones",
	"charset_missing":                   "Specify how to read text characters",
	"og_title_missing":                  "Add a title for shared links",
	"og_description_missing":            "Add a description for shared links",
	"og_image_missing":                  "Add an image for shared links",
	"twitter_card_missing":              "Set how shared links should look",
	"broken_internal_link":              "Fix links to broken pages",
	"internal_link_to_redirect":         "Link directly to the final page",
	"internal_link_to_noncanonical_url": "Link to the preferred page address",
	"missing_image_alt":                 "Add text descriptions for images",
	"noindex_robots_meta":               "Check whether this page should stay out of search",
	"x_robots_noindex":                  "Check why the server hides this page from search",
	"nosnippet":                         "Check whether search results should hide previews",
	"canonical_missing":                 "Set the preferred page address",
	"canonical_invalid":                 "Correct the preferred page address",
	"canonical_conflict":                "Choose one preferred page address",
	"canonical_points_to_different_url": "Check why another page is preferred",
	"canonical_host_differs":            "Check why another site is preferred",
	"thin_content":                      "Check whether the page needs more detail",
	"duplicate_title":                   "Give each page a distinct title",
	"duplicate_meta_description":        "Give each page a distinct description",
	"duplicate_content_normalized":      "Check for repeated page content",
	"structured_data_missing":           "Add page details that search engines can read",
	"jsonld_invalid":                    "Fix the page details supplied to search engines",
	"raw_markup_pollution":              "Remove stray code from the page text",
	"answer_readiness_weak":             "Make the main answer easier to find",
	"main_landmark_missing":             "Mark the main content",
	"multiple_main_landmarks":           "Mark just one main content area",
	"heading_level_skip":                "Put headings in order without skipping levels",
	"unlabelled_link_element":           "Give unnamed links a name",
	"empty_anchor_text":                 "Check links with no text",
}
