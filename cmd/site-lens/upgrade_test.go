package main

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

const olderRun = `UPDATE saved_pages SET accessibility_json=json_remove(accessibility_json,'$.capture') WHERE run_id=1`

// A release is no regression only because an older crawl did not look.
func TestReleaseAfterAnUpgrade(t *testing.T) {
	contract := `{"version":1,"environment":"production","base_origin":"https://tide.test","target_origin":"https://tide.test","minimum_coverage_percent":100,"routes":[{"path":"/","family":"home","owner":"web","visibility":"public"}]}`
	for _, tc := range []struct{ name, before, after, link string }{
		{"the same old link", `<a href="http://tide.test/gone">Gone</a>`, `<a href="http://tide.test/gone">Gone</a>`, ""},
		{"a new broken link", "", `<a href="http://tide.test/gone">Gone</a>`, "New finding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			body := tc.before
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				html(w, 200, "<main><h1>Tides</h1>"+body+"</main>")
			})
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			body = tc.after
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			changeSQL(t, olderRun, `DELETE FROM url_attempts WHERE run_id=1 AND normalized_url LIKE '%/gone'`,
				`DELETE FROM issues WHERE run_id=1`, `UPDATE issue_evaluations SET rule_version='extraction-issues-v26' WHERE run_id=1`)
			if err := os.WriteFile("contract.json", []byte(contract), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, extra := range [][]string{nil, {"--re-eval"}} {
				out, err := command(t, append([]string{"check", "--base", "1", "--target", "2", "--contract", "contract.json"}, extra...)...)
				if err == nil || strings.Contains(out, "New finding") != (tc.link != "") || tc.link == "" && !strings.Contains(out, "link_not_retested:/gone") {
					t.Errorf("%v: %s %v", extra, out, err)
				}
			}
		})
	}
}

// A larger crawl can find an old fault. That is no regression.
func TestReleaseAfterALargerCrawl(t *testing.T) {
	t.Chdir(t.TempDir())
	link := `<a href="/x">Try</a>`
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, "<main><h1>Tides</h1>"+link+"</main>")
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0", "--max-urls", "1")
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	link += ` <a href="/y">Also</a>`
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	contract := `{"version":1,"environment":"production","base_origin":"https://tide.test","target_origin":"https://tide.test","minimum_coverage_percent":100,"routes":[{"path":"/","family":"home","owner":"web","visibility":"public"}]}`
	if err := os.WriteFile("contract.json", []byte(contract), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ target, want, not string }{
		{"2", "link_not_retested:/x", "New finding"},
		{"3", "New finding on https://tide.test/ → /y", "→ /x"},
	} {
		out, err := command(t, "check", "--base", "1", "--target", tc.target, "--contract", "contract.json")
		if err == nil || !strings.Contains(out, tc.want) || strings.Contains(out, tc.not) {
			t.Errorf("run %s: %s %v", tc.target, out, err)
		}
	}
	if out, err := command(t, "check", "--base", "2", "--target", "2", "--contract", "contract.json"); err == nil {
		t.Error(out)
	}
}

// The older version did not know every name. A name that was there before is no
// repair, and the scores do not belong to one line.
func TestNameThatOnlyThisVersionReads(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, "<main><h1>Tides</h1><button><svg><foreignObject>Buy</foreignObject></svg></button></main>")
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	changeSQL(t, `UPDATE saved_pages SET accessibility_json=json_set(accessibility_json,'$.controls.unnamed_buttons',1) WHERE run_id=1`, olderRun)
	ordinaryCLI(t, "crawl", "issues", "--run", "1")
	if got := loadReport(t, 2, new(int64(1))).Diff.FindingCounts; got["unobserved"] != 1 || got["fixed"] != 0 {
		t.Errorf("changes %v", got)
	}
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var runs []report.RunSnapshot
	for _, id := range []int64{1, 2, 2} {
		run, err := adapter.LoadRunSnapshot(db, id, false)
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, run)
	}
	trend := report.BuildTrend(runs)
	if !strings.Contains(trend[1].BreakReason, "checked less of each page") || trend[2].BreakReason != "" {
		t.Errorf("breaks %q, %q", trend[1].BreakReason, trend[2].BreakReason)
	}
}

// Nobody can tell whether a page behind a sign-in works.
func TestPreferredAddressBehindASignIn(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<html lang="en"><head><title>Tides</title><link rel="canonical" href="https://tide.test/x"><link rel="alternate" hreflang="de" href="https://tide.test/x"></head><body><main><h1>Tides</h1><a href="/x">X</a> <a href="/loop">Loop</a></main></body></html>`)
		case "/robots.txt":
			w.Write([]byte("Sitemap: https://tide.test/sitemap.xml\n"))
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			w.Write([]byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://tide.test/x</loc></url></urlset>`))
		case "/x":
			w.WriteHeader(403)
		case "/loop":
			http.Redirect(w, r, "/loop", 301)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0", "--discover-sitemaps")
	data := loadReport(t, 1, nil)
	for _, g := range data.IssueGroups {
		if g.Code == "canonical_target_broken" {
			t.Error("the preferred address counts as broken")
		}
	}
	for _, r := range data.Discovery.Rows {
		if slices.Contains(r.Reasons, "broken_destination") || slices.Contains(r.Reasons, "canonical_target_broken") {
			t.Errorf("%s: %v", r.URL, r.Reasons)
		}
	}
	for _, row := range data.Graph.Rows {
		if row.URL == "https://tide.test/" && (row.CanonicalState != "unverified" || row.Broken != 1) {
			t.Errorf("graph: preferred address %s, %d broken", row.CanonicalState, row.Broken)
		}
	}
	if out := ordinaryCLI(t, "query", "--run", "1", "--locales", "--format", "json", "--read-only"); strings.Contains(out, "alternate_broken") {
		t.Error(out)
	}
}

// A check of one rule leaves the verdicts of the others alone.
func TestOneRuleAgainOnAnOlderRun(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="/x">X</a> <a href="http://tide.test/y">Y</a> <a href="http://tide.test/gone">Gone</a></main>`)
		case "/x":
			w.WriteHeader(403)
		case "/robots.txt":
			w.Write([]byte("User-agent: *\nDisallow: /y\n"))
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	ordinaryCLI(t, "report", "export-links", "--run", "1", "--out", "links.jsonl")
	if b, err := os.ReadFile("links.jsonl"); err != nil || strings.Contains(string(b), `"read_url":"https://tide.test/y"`) || !strings.Contains(string(b), `"read_url":"https://tide.test/gone"`) {
		t.Errorf("nobody asked for /y: %s %v", b, err)
	}
	changeSQL(t, `UPDATE issues SET rule_version='extraction-issues-v26'`, `UPDATE issue_evaluations SET rule_version='extraction-issues-v26'`)
	ordinaryCLI(t, "crawl", "issues", "--run", "1", "--rule", "missing_title")
	data := loadReport(t, 1, nil)
	if len(data.BrokenURLs) != 2 || len(data.ClosedURLs) != 0 || data.Run.OldLinks != 0 {
		t.Errorf("%s: %d broken, %d closed, %d old links", data.Provenance.RuleVersion, len(data.BrokenURLs), len(data.ClosedURLs), data.Run.OldLinks)
	}

	// The fresh findings about links come with fresh link facts.
	ordinaryCLI(t, "crawl", "issues", "--run", "1", "--rule", "broken_internal_link")
	data = loadReport(t, 1, nil)
	if len(data.BrokenURLs) != 1 || data.BrokenURLs[0].ReferringCount != 1 || len(data.ClosedURLs) != 1 {
		t.Errorf("%d broken, %d closed", len(data.BrokenURLs), len(data.ClosedURLs))
	}
}

// The new check can find nothing, and an old finding about redirects can stay.
func TestLinkRuleAgainFindsNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="/x">X</a> <a href="/moved">Moved</a></main>`)
		case "/x":
			w.WriteHeader(403)
		case "/moved":
			http.Redirect(w, r, "/", 301)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	changeSQL(t, `UPDATE issues SET rule_version='extraction-issues-v26'`, `UPDATE issue_evaluations SET rule_version='extraction-issues-v26'`)
	if data := loadReport(t, 1, nil); len(data.BrokenURLs) != 1 || len(data.ClosedURLs) != 0 {
		t.Errorf("before: %d broken, %d closed", len(data.BrokenURLs), len(data.ClosedURLs))
	}
	ordinaryCLI(t, "crawl", "issues", "--run", "1", "--rule", "broken_internal_link")
	if data := loadReport(t, 1, nil); len(data.BrokenURLs) != 0 || len(data.ClosedURLs) != 1 {
		t.Errorf("after: %d broken, %d closed", len(data.BrokenURLs), len(data.ClosedURLs))
	}
}
