package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// A site moved to HTTPS and kept old links in its pages and its sitemap.
func TestOldLinksOfASecureSite(t *testing.T) {
	t.Chdir(t.TempDir())
	var read []string
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Scheme != "https" || r.URL.Host != "example.test" {
			t.Errorf("requested %s", r.URL)
		}
		read = append(read, r.URL.Path)
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><a href="http://example.test/about">About</a><a href="/contact">Contact</a></html>`)
		case "/about":
			fmt.Fprint(w, `<html><a href="http://example.test/gone">Prices</a><a href="http://EXAMPLE.test:80/team">Team</a><a href="http://example.test:8080/shop">Shop</a><a href="http://www.example.test/other">Other</a></html>`)
		case "/team", "/contact", "/listed":
			fmt.Fprint(w, `<html><a href="http://example.test/">Start</a></html>`)
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\nSitemap: https://example.test/index.xml\n")
		case "/index.xml":
			fmt.Fprint(w, `<sitemapindex><sitemap><loc>http://example.test/pages.xml</loc></sitemap></sitemapindex>`)
		case "/pages.xml":
			fmt.Fprint(w, `<urlset><url><loc>http://example.test/listed</loc></url><url><loc>http://example.test/about</loc></url></urlset>`)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "audit", "https://example.test/", "--delay", "0", "--out", "report")
	for _, path := range []string{"/", "/about", "/contact", "/team", "/listed", "/gone", "/pages.xml"} {
		if n := len(slices.DeleteFunc(slices.Clone(read), func(p string) bool { return p != path })); n != 1 {
			t.Errorf("%s was read %d times", path, n)
		}
	}
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data, err := adapter.LoadReportData(db, 1, adapter.ReportLoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if b := data.BrokenURLs; len(b) != 1 || b[0].URL != "https://example.test/gone" || !slices.Equal(b[0].ReferringPages, []string{"https://example.test/about"}) {
		t.Errorf("the failed address does not name its page: %+v", b)
	}
	if g := data.Graph; g.Pages != 5 || g.Reachable != 4 {
		t.Errorf("%d of %d reachable", g.Reachable, g.Pages)
	}
	for _, row := range data.Graph.Rows {
		if len(row.Aliases) != 0 {
			t.Errorf("%s: a redirect that nobody saw: %v", row.URL, row.Aliases)
		}
	}
	for _, row := range data.Graph.Rows {
		if listed := row.URL == "https://example.test/about" || row.URL == "https://example.test/listed"; row.Manifest != listed {
			t.Errorf("%s: in the sitemap %t", row.URL, row.Manifest)
		}
	}
	entries := 0
	for _, row := range data.Discovery.Rows {
		if len(row.Memberships) > 0 {
			entries++
			if row.Status != 200 || row.Disposition != "consistent" || row.Memberships[0].URL != "http"+strings.TrimPrefix(row.URL, "https") {
				t.Errorf("a sitemap entry is apart from its page: %+v", row)
			}
		}
	}
	for _, row := range data.Discovery.Rows {
		if row.URL == "https://example.test/about" && row.InternalSources != 1 {
			t.Errorf("%d referring pages", row.InternalSources)
		}
	}
	if entries != 2 {
		t.Errorf("%d sitemap entries", entries)
	}
	path, err := report.GraphPath(data.Graph, "https://example.test/team")
	if err != nil || path.Distance == nil || *path.Distance != 2 || path.Steps[1].Target != "http://example.test/team" {
		t.Errorf("%+v, %v", path, err)
	}
	if text := report.GraphPathMarkdown(path); strings.Contains(text, "redirects to") || !strings.Contains(text, "read at") {
		t.Error(text)
	}
}
