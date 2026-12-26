package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// Test the complete workflow. Nothing below the initial crawl may need the
// origin, the owner's files, a current provider registry or a writable DB.
func TestInventoryPolicyAndIndexingCLI(t *testing.T) {
	var hits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		path := r.URL.Path
		switch path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nAllow: /\nUser-agent: OAI-SearchBot\nDisallow: /review\nSitemap: http://%s/root.xml.gz\n", r.Host)
			return
		case "/root.xml.gz":
			z := gzip.NewWriter(w)
			fmt.Fprint(z, `<sitemapindex><sitemap><loc>/pages.xml</loc></sitemap></sitemapindex>`)
			z.Close()
			return
		case "/pages.xml":
			fmt.Fprint(w, "<urlset>")
			for _, u := range []string{"/preferred", "/preferred", "/old.pdf", "/private", "/bad-alias", "/loop-a", "/loop-b", "/broken", "/intl", "/review"} {
				fmt.Fprintf(w, "<url><loc>%s</loc></url>", u)
			}
			fmt.Fprint(w, "</urlset>")
			return
		case "/llms.txt", "/broken":
			http.NotFound(w, r)
			return
		case "/old.pdf":
			http.Redirect(w, r, "/new.pdf", 301)
			return
		case "/new.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			fmt.Fprint(w, "fixture")
			return
		case "/private":
			w.Header().Set("X-Robots-Tag", "noindex")
		case "/review":
			w.Header().Set("X-Robots-Tag", "googlebot: nosnippet")
		}
		c := path
		switch path {
		case "/alias", "/bad-alias":
			c = "/preferred"
		case "/loop-a":
			c = "/loop-b"
		case "/loop-b":
			c = "/loop-a"
		case "/third":
			c = "https://outside.test/"
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html lang="en"><head><link rel="canonical" href="%s"></head><body><main><a href="/preferred">Preferred</a><a href="/preferred">Same page</a></main></body></html>`, c)
	}))
	defer site.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "db.sqlite")
	input := filepath.Join(dir, "inventory.json")
	cfg := filepath.Join(dir, "config.json")
	manifest := `{"version":1,"routes":[
 {"url":"/preferred","locale":"en","priority":3,"visibility":"public","aliases":["/alias"]},
 {"url":"/old.pdf","migration_target":"/new.pdf"},
 {"url":"/missing","visibility":"public","family":"Landing page"},
 {"url":"/private","visibility":"excluded"},
 {"url":"/review","priority":2,"visibility":"public"},
 {"url":"/intl","locale":"fr","visibility":"public"},
 {"url":"/third","preferred":"https://outside.test/"}
 ]}`
	settings := fmt.Sprintf(`{"provider_policy":{"preview_date":"2027-03-15","intents":[{"product":"chatgpt","purpose":"search","intent":"wanted","prefix":"%s/"}]}}`, site.URL)
	for p, raw := range map[string]string{cfg: settings, input: manifest} {
		if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"--db", path, "--config", cfg, "crawl", "run", "--discover-sitemaps", site.URL + "/", "--inventory", input, "--depth", "0", "--max-urls", "14", "--delay", "0"}); err != nil {
		t.Fatal(err)
	}
	before := hits.Load()
	site.Close()
	for _, file := range []string{input, cfg} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, replay := range []bool{false, true} {
		data, err := adapter.LoadReportData(db, 1, adapter.ReportLoadOptions{EvaluateInMemory: replay})
		if err != nil {
			t.Fatal(err)
		}
		d := data.Discovery
		if d == nil || len(d.Manifests) != 2 || d.InventoryCount != 7 || d.Partial || data.Run.Attempted != 14 {
			t.Fatalf("incomplete crawl: %+v / %+v", d, data.Run)
		}
		routes := map[string]report.RouteCheck{}
		for _, row := range d.Rows {
			routes[strings.TrimPrefix(row.URL, site.URL)] = row
		}
		for key, reason := range map[string]string{
			"/preferred": "duplicate_sitemap_entry", "/old.pdf": "sitemap_redirect", "/private": "sitemap_noindex",
			"/alias": "expected_alias", "/bad-alias": "sitemap_noncanonical", "/missing": "missing_from_sitemap",
			"/broken": "broken_destination", "/loop-a": "canonical_cycle", "/loop-b": "canonical_cycle",
			"/third": "canonical_target_unverified", "/intl": "locale_mismatch",
		} {
			if !slices.Contains(routes[key].Reasons, reason) {
				t.Errorf("%s missing %s: %+v", key, reason, routes[key])
			}
		}
		if routes["/third"].Disposition != "unknown" || routes["/alias"].Disposition != "consistent" || routes["/preferred"].InternalSources < 1 || routes["/old.pdf"].FinalURL != site.URL+"/new.pdf" || slices.Contains(routes["/old.pdf"].Reasons, "migration_unverified") {
			t.Fatalf("incorrect alias, external or migration states: %+v %+v %+v %+v", routes["/alias"], routes["/third"], routes["/old.pdf"], routes["/preferred"])
		}
		if data.ProviderPolicy == nil || data.ProviderPolicy.RegistryHash == "" || len(data.Indexing) == 0 {
			t.Fatal("missing matrix or indexing")
		}
		found := false
		for _, v := range data.ProviderPolicy.Decisions {
			if v.URL == site.URL+"/review" && v.Token == "OAI-SearchBot" && v.Verdict == "unexpected_denial" {
				found = true
			}
		}
		if !found {
			t.Fatal("priority path missing from access policy decisions")
		}
		for _, render := range []func(report.ReportData) (string, error){report.RenderStakeholderHTML, report.RenderTechnicalHTML} {
			html, err := render(data)
			if err != nil || !strings.Contains(html, "Inventory") {
				t.Fatalf("missing audit in HTML: %v", err)
			}
		}
	}
	for _, view := range []string{"inventory", "indexing", "policy"} {
		if err := run([]string{"--db", path, "query", "--run", "1", "--" + view, "--read-only", "--format", "json", "--url-contains", "/review", "--limit", "2"}); err != nil {
			t.Fatal(err)
		}
	}
	result, err := adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, Inventory: true, URLContains: "loop", Limit: 1})
	if err != nil || result.TotalMatched != 2 || len(result.Inventory.Rows) != 1 {
		t.Fatalf("filter or limit: %v, %v", result, err)
	}
	if _, err = adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, Inventory: true, Policy: true}); err == nil {
		t.Fatal("mixed views accepted")
	}
	out := filepath.Join(dir, "bundle")
	if err := run([]string{"--db", path, "report", "generate", "--run", "1", "--out", out, "--read-only"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var resultData report.ReportData
	if err = json.Unmarshal(b, &resultData); err != nil || resultData.Discovery == nil || resultData.ProviderPolicy == nil || len(resultData.Indexing) == 0 {
		t.Fatalf("offline report: %v", err)
	}
	if hits.Load() != before {
		t.Fatal("offline replay requested an origin")
	}
}

func TestBadSitemapsKeepSeed(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html><title>Home</title></html>")
	}))
	defer site.Close()
	path := filepath.Join(t.TempDir(), "run.db")
	if err := run([]string{"--db", path, "crawl", "run", site.URL, "--delay", "0", "--sitemap", site.URL + "/bad.xml,http://127.0.0.1:1/map"}); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	d, err := db.RunDiscovery(1)
	if err != nil || d == nil || !d.Partial || len(d.Manifests) != 2 || d.Manifests[1].PartialReason != "scope" {
		t.Fatal(d, err)
	}
}
