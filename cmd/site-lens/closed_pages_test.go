package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func loadReport(t *testing.T, id int64, base *int64) report.ReportData {
	t.Helper()
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data, err := adapter.LoadReportData(db, id, adapter.ReportLoadOptions{CompareRunID: base})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A members' area is not broken.
func TestPagesThatNeedASignIn(t *testing.T) {
	t.Chdir(t.TempDir())
	gone := 404
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="/account?token=s3cretvalue">My account</a> <a href="/members">For members</a> <a href="/gone">Old</a></main>`)
		case "/account":
			html(w, 401, "Sign in")
		case "/members":
			html(w, 403, "For members")
		case "/gone":
			html(w, gone, "")
		default:
			http.NotFound(w, r)
		}
	})
	out := ordinaryCLI(t, "audit", "https://tide.test/", "--delay", "0", "--out", "first")
	if !strings.Contains(out, "1 failed") || !strings.Contains(out, "2 need a sign-in or refused us") {
		t.Errorf("audit says %q", out)
	}
	data := loadReport(t, 1, nil)
	if data.Run.Failed != 1 || data.Run.Closed != 2 || len(data.BrokenURLs) != 1 || len(data.ClosedURLs) != 2 || data.ClosedURLs[0].ReferringCount != 1 {
		t.Errorf("failed %d closed %d broken %v list %v", data.Run.Failed, data.Run.Closed, data.BrokenURLs, data.ClosedURLs)
	}
	for _, g := range data.IssueGroups {
		if g.Code == "broken_internal_link" && (len(g.Examples) != 1 || strings.Contains(g.Examples[0].Details, "members")) {
			t.Errorf("broken links: %+v", g.Examples)
		}
	}
	for _, name := range []string{"summary.md", "stakeholder.html", "technical.html"} {
		b, err := os.ReadFile(filepath.Join("first", name))
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); !strings.Contains(s, "/members") || strings.Contains(s, "s3cretvalue") {
			t.Errorf("%s: names the page %t, shows the key %t", name, strings.Contains(s, "/members"), strings.Contains(s, "s3cretvalue"))
		}
	}
	for status, want := range map[string]int{"broken": 1, "error": 1, "403": 1, "401": 1, "4xx": 3} {
		if out := ordinaryCLI(t, "query", "--run", "1", "--status", status); strings.Count(out, "https://tide.test/") != want {
			t.Errorf("--status %s lists %q", status, out)
		}
	}
	if out := ordinaryCLI(t, "crawl", "status", "--run", "1"); !strings.Contains(out, "2 need a sign-in or refused us") {
		t.Errorf("status says %q", out)
	}

	// A page that is closed now was not repaired.
	gone = 403
	ordinaryCLI(t, "audit", "https://tide.test/", "--delay", "0", "--out", "second")
	diff := loadReport(t, 2, new(int64(1))).Diff
	if len(diff.FixedBrokenURLs) != 0 || !slices.Equal(diff.UnobservedBrokenURLs, []string{"https://tide.test/gone"}) {
		t.Errorf("fixed %v, not seen %v", diff.FixedBrokenURLs, diff.UnobservedBrokenURLs)
	}
	for _, f := range diff.FindingChanges {
		if f.Code == "broken_internal_link" && f.Change != "unobserved" {
			t.Errorf("the link counts as %s", f.Change)
		}
	}
}

func TestReportNamesOldAddresses(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="http://tide.test/a">Almanac</a> <a href="http://tide.test/a">Almanac</a> <a href="http://other.test/">Friends</a></main>`)
		case "/a", "/listed":
			html(w, 200, "<main><h1>Almanac "+r.URL.Path+"</h1></main>")
		case "/robots.txt":
			w.Write([]byte("Sitemap: https://tide.test/sitemap.xml\n"))
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			w.Write([]byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>http://tide.test/listed</loc></url><url><loc>http://tide.test/a</loc></url><url><loc>https://tide.test/</loc></url></urlset>`))
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://tide.test/", "--delay", "0", "--out", "first")
	want := "Links still use http:// for 1 address of this site, and the sitemap for 2 addresses."
	for _, name := range []string{"summary.md", "stakeholder.html", "technical.html"} {
		if b, err := os.ReadFile(filepath.Join("first", name)); err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s does not name the old addresses (%v)", name, err)
		}
	}
}
