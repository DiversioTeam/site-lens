package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func interruptRun(t *testing.T) func() {
	old := crawlContext
	t.Cleanup(func() { crawlContext = old })
	ctx, cancel := context.WithCancelCause(context.Background())
	crawlContext = func(map[string]string) (context.Context, func(), <-chan struct{}) {
		return ctx, func() { cancel(nil) }, ctx.Done()
	}
	return func() { cancel(crawl.ErrInterrupt) }
}

func TestInterruptFirstLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	stop := interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		stop()
		http.Redirect(w, r, "https://www.example.test/", 301)
	})
	err := run([]string{"--db", "run.db", "audit", "http://example.test"})
	if err == nil || !strings.Contains(err.Error(), "Run the command again") {
		t.Error(fmt.Sprint(err))
	}
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	row, err := db.GetRun(1)
	if err != nil || row.State != "stopped" {
		t.Errorf("state %s %v", row.State, err)
	}
}

// Without the key a resume would ask for another address and miss the pages.
func TestInterruptSitemapWithKey(t *testing.T) {
	for _, query := range []string{"", "?key=DEMO"} {
		t.Chdir(t.TempDir())
		stop := interruptRun(t)
		fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				html(w, 200, "")
			case "/map.xml":
				stop()
				fmt.Fprint(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`)
			default:
				http.NotFound(w, r)
			}
		})
		err := run([]string{"--db", "run.db", "crawl", "run", "https://site.test/", "--pause-on-interrupt", "--delay", "0", "--sitemap", "https://site.test/map.xml" + query})
		db, openErr := storage.OpenReadOnly("run.db")
		if openErr != nil {
			t.Fatal(openErr)
		}
		row, getErr := db.GetRun(1)
		db.Close()
		if query == "" && (err != nil || getErr != nil || row.State != "paused") {
			t.Error(row, err, getErr)
		}
		if query != "" && (err == nil || !strings.Contains(err.Error(), "holds a key") || getErr != nil || row.State != "stopped") {
			t.Error(row, err, getErr)
		}
	}
}

func TestInterruptAnalysisSteps(t *testing.T) {
	var control string
	for at := 0; at <= 3; at++ {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			t.Chdir(t.TempDir())
			pages, guides := 0, 0
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					pages++
					fmt.Fprint(w, `<html><a href="/next">Next</a></html>`)
				case "/llms.txt":
					guides++
					fmt.Fprint(w, "Guide")
				default:
					http.NotFound(w, r)
				}
			})
			old := analysisBoundary
			t.Cleanup(func() { analysisBoundary = old })
			step := 0
			if at != 0 {
				stop := interruptRun(t)
				analysisBoundary = func(ctx context.Context) error {
					step++
					if step == at {
						stop()
					}
					return context.Cause(ctx)
				}
			}
			args := []string{"--db", "run.db", "audit", "http://example.test", "--max-urls", "1", "--out", "review", "--delay", "0"}
			out, err := captureStdout(t, func() error { return run(args) })
			if err != nil {
				t.Fatal(err)
			}
			if at != 0 {
				if !strings.Contains(out, "paused") {
					t.Fatal(out)
				}
				checkAuditReport(t, "review/stakeholder.html", out, true)
				analysisBoundary = old
				crawlContext = normalContext
				out, err = captureStdout(t, func() error { return run([]string{"--db", "run.db", "crawl", "resume", "--run", "1"}) })
				if err != nil {
					t.Fatal(err)
				}
			}
			checkAuditReport(t, "review/stakeholder.html", out, false)
			db, err := storage.OpenReadOnly("run.db")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			row, _ := db.GetRun(1)
			policy, e := db.ProviderPolicy(1)
			ai, _ := db.GetLatestSiteAIReadiness(row.SiteID, &row.ID)
			cov, _ := db.RunCoverage(1)
			issues, _ := db.ListIssues(1)
			if ai == nil || ai.ID != 1 || e != nil || policy == nil || len(issues) == 0 || pages != 1 || guides != 1 {
				t.Fatalf("ai=%v policy error=%v issues=%d pages=%d guides=%d", ai, e, len(issues), pages, guides)
			}
			evaluations, err := db.ListIssueEvaluations(1)
			if err != nil || len(evaluations) != 1 || !evaluations[0].Full {
				t.Fatal(evaluations, err)
			}
			// Only timestamps and database row identifiers can differ.
			ai.CheckedAt = ""
			policy.AsOf = ""
			for i := range policy.Decisions {
				policy.Decisions[i].CheckedAt = ""
			}
			for i := range issues {
				issues[i].ID = 0
			}
			payload, err := json.Marshal([]any{row.State, row.Attempted, row.Scheduled, row.SavedPages, row.FailedAttempts, cov, ai, issues, policy})
			if err != nil {
				t.Fatal(err)
			}
			got := string(payload)
			if at == 0 {
				control = got
			} else if got != control {
				t.Errorf("%s want %s", got, control)
			}
		})
	}
}
