package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// cmdDemo never opens the operator's normal config, database or report path.
func cmdDemo(args []string, globals map[string]string) error {
	if len(globals) != 0 {
		return fmt.Errorf("demo uses its own database and settings. Use --out to choose a new directory")
	}
	if err := validateFlags(args, "out", "", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args)
	dir := flags["out"]
	var err error
	if dir == "" {
		dir, err = os.MkdirTemp("", "site-lens-demo-")
	} else if dir, err = filepath.Abs(dir); err == nil {
		err = os.Mkdir(dir, 0700)
	}
	if err != nil {
		return fmt.Errorf("demo requires a new directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := runDemo(ctx, dir); err != nil {
		return fmt.Errorf("demo in %s: %w", dir, err)
	}
	fmt.Println("The local server has stopped. Here are two verified repairs.")
	fmt.Println("  Homepage title    Missing → Workshop handbook")
	fmt.Println("  Link to /guide/   HTTP 404 → HTTP 200")
	fmt.Println("Open", filepath.Join(dir, "private", "stakeholder.html"))
	fmt.Println("Technical report:", filepath.Join(dir, "private", "technical.html"))
	fmt.Println("Aggregate summary:", filepath.Join(dir, "summary", "index.html"))
	fmt.Println("Database", filepath.Join(dir, "demo.db"))
	fmt.Println("Comparison", filepath.Join(dir, "diff.json"))
	return nil
}

// The only content served is synthetic. No directory is exposed over HTTP.
func demoSite(origin string, repaired *atomic.Bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintf(w, "User-agent: GPTBot\nDisallow: /\nSitemap: %s/map.xml\n", origin)
		case "/map.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, "<urlset><url><loc>%s/guide/</loc></url></urlset>", origin)
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			fmt.Fprintln(w, "# Synthetic fixture")
		case "/":
			title := `<meta name="viewport" content="width=device-width">`
			if repaired.Load() {
				title = `<title>Workshop handbook</title><meta name="description" content="Read the workshop handbook and get the guide."><link rel="canonical" href="/">`
			}
			fmt.Fprintf(w, `<!doctype html><html lang="en"><head>%s</head><body><main><h1>Workshop handbook</h1><a href="/guide/">Read the guide</a><p>synthetic-private-marker</p></main></body></html>`, title)
		case "/guide/":
			if !repaired.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "Facilitator guide")
		default:
			http.NotFound(w, r)
		}
	})
}

func runDemo(ctx context.Context, dir string) error {
	db, err := storage.Open(filepath.Join(dir, "demo.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	origin := "http://" + host
	var repaired atomic.Bool
	server := &http.Server{Handler: demoSite(origin, &repaired), ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	go server.Serve(listener)

	project, err := db.CreateProject("workshop", "Workshop handbook", "")
	if err != nil {
		return err
	}
	site, err := db.CreateSite(project.ID, origin+"/", host, "")
	if err != nil {
		return err
	}
	cfg := config.Default()
	cfg.ProviderPolicy.Intents = []seo.ProviderIntent{{Prefix: origin, Product: "chatgpt", Purpose: "training", Intent: "excluded"}}
	rc := seo.RuntimeConfig{
		SeedURL: origin + "/", NormalizationVersion: normalize.Version, DiscoverSitemaps: true,
		RespectRobots: true, MaxURLs: 2, Concurrency: 1, MaxBytes: 1 << 20,
		MaxRequests: 20, MaxRequestsPerOrigin: 20, MaxDurationSeconds: 30,
		Timeout: 5, UserAgent: cfg.Crawl.UserAgent, AcceptLanguage: cfg.Crawl.AcceptLanguage,
	}
	raw, err := storage.MarshalConfig(&rc)
	if err != nil {
		return err
	}
	var runs [2]int64
	for i := range runs {
		repaired.Store(i == 1)
		s := crawl.NewScheduler(rc, nil)
		if err := s.AddSeed(rc.SeedURL, 0); err != nil {
			return err
		}
		if err := s.DiscoverSitemaps(ctx, rc.SeedURL); err != nil {
			return err
		}
		run, err := db.CreateRunWithDiscovery(site.ID, raw, s.Discovery())
		if err != nil {
			return err
		}
		runs[i] = run.ID
		pipeline, _ := crawlPipeline(db, cfg, run, rc, s, nil, []string{rc.SeedURL}, crawl.ProgressOptions{ClosedFrontier: true})
		pipeline.Logger = log.New(io.Discard, "", 0)
		if _, err := crawl.NewOrchestrator(pipeline).Run(ctx, run.ID); err != nil {
			return err
		}
	}
	data, err := adapter.LoadReportData(db, runs[1], adapter.ReportLoadOptions{CompareRunID: &runs[0], IncludeSiteHistory: true})
	if err != nil {
		return err
	}
	if data.Diff == nil || !slices.Equal(data.Diff.FixedBrokenURLs, []string{origin + "/guide/"}) ||
		!slices.ContainsFunc(data.Diff.FindingChanges, func(f report.FindingChange) bool {
			return f.URL == rc.SeedURL && f.Code == extract.IssueCodeMissingTitle && f.Change == "fixed"
		}) {
		return fmt.Errorf("could not confirm both the title and link repairs")
	}
	if data.Diff.OverallScoreDelta == nil || *data.Diff.OverallScoreDelta <= 0 || data.Diff.TotalIssuesDelta >= 0 || data.Diff.FindingCounts["introduced"] != 1 {
		return fmt.Errorf("the demo could not confirm the improvement")
	}
	fmt.Printf("Findings %d → %d. Score %d → %d. One new problem. The page no longer tells phones how to fit it on screen.\n", data.Diff.Totals.BaseIssues, data.Diff.Totals.TargetIssues, *data.Health.Overall-*data.Diff.OverallScoreDelta, *data.Health.Overall)
	diff, err := json.MarshalIndent(data.Diff, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "diff.json"), append(diff, '\n'), 0600); err != nil {
		return err
	}
	if _, err := writePackage(db.Path(), data, filepath.Join(dir, "private"), false); err != nil {
		return err
	}
	return report.WriteShareable(data, filepath.Join(dir, "summary"))
}
