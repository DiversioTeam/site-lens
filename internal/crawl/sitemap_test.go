package crawl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestScheduler_AddSitemapURLSetAddsSeeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sitemap.xml" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>%s/a</loc></url>
  <url><loc>%s/b</loc></url>
</urlset>`, serverURL(r), serverURL(r))
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatalf("AddSitemap: %v", err)
	}

	metrics := scheduler.Metrics()
	if metrics.Discovered != 2 {
		t.Fatalf("Discovered = %d, want 2", metrics.Discovered)
	}
	if metrics.Scheduled != 2 {
		t.Fatalf("Scheduled = %d, want 2", metrics.Scheduled)
	}
	if metrics.Pending != 2 {
		t.Fatalf("Pending = %d, want 2", metrics.Pending)
	}
}

func TestScheduler_AddSitemapIndexLoadsNestedSitemaps(t *testing.T) {
	var sitemapFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sitemapFetches, 1)
		w.Header().Set("Content-Type", "application/xml")
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>%s/nested.xml</loc></sitemap>
</sitemapindex>`, serverURL(r))
		case "/nested.xml":
			fmt.Fprintf(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>%s/from-nested</loc></url>
</urlset>`, serverURL(r))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatalf("AddSitemap: %v", err)
	}

	if got := atomic.LoadInt32(&sitemapFetches); got != 2 {
		t.Fatalf("sitemap fetches = %d, want 2", got)
	}
	if got := scheduler.Metrics().Scheduled; got != 1 {
		t.Fatalf("Scheduled = %d, want 1 nested URL", got)
	}
}

func TestScheduler_AddSitemapDedupesDuplicateURLs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sitemap.xml" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<urlset>
  <url><loc>%s/page</loc></url>
  <url><loc>%s/page</loc></url>
  <url><loc>%s/page#section</loc></url>
</urlset>`, serverURL(r), serverURL(r), serverURL(r))
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatalf("AddSitemap: %v", err)
	}

	metrics := scheduler.Metrics()
	if metrics.Discovered != 2 {
		t.Fatalf("Discovered = %d, want 2 unique raw URL strings", metrics.Discovered)
	}
	if metrics.Scheduled != 1 {
		t.Fatalf("Scheduled = %d, want 1 normalized URL", metrics.Scheduled)
	}
	if metrics.Pending != 1 {
		t.Fatalf("Pending = %d, want 1", metrics.Pending)
	}
}

func TestScheduler_AddSitemapAppliesFilters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sitemap.xml" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<urlset>
  <url><loc>%s/public/page</loc></url>
  <url><loc>%s/private/page</loc></url>
</urlset>`, serverURL(r), serverURL(r))
	}))
	defer server.Close()

	compiled, err := (&filter.FilterSet{
		Exclude: []filter.Rule{{Type: filter.RulePath, Pattern: "/private/*"}},
	}).Compile()
	if err != nil {
		t.Fatalf("compile filter: %v", err)
	}

	scheduler := NewScheduler(seo.RuntimeConfig{}, compiled)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatalf("AddSitemap: %v", err)
	}

	metrics := scheduler.Metrics()
	if metrics.Discovered != 2 {
		t.Fatalf("Discovered = %d, want 2", metrics.Discovered)
	}
	if metrics.Scheduled != 1 {
		t.Fatalf("Scheduled = %d, want 1 because /private/* is filtered", metrics.Scheduled)
	}
}

func TestScheduler_AddSitemapBadXMLReturnsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<urlset><url><loc>broken`)
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err == nil {
		t.Fatal("AddSitemap returned nil, want bad XML error")
	}
}

func TestScheduler_AddSitemapHTTPErrorReturnsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/missing.xml"); err == nil {
		t.Fatal("AddSitemap returned nil, want HTTP error")
	}
}

func TestScheduler_AddSitemapIndexLoopIsDeduped(t *testing.T) {
	var sitemapFetches int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sitemapFetches, 1)
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<sitemapindex>
  <sitemap><loc>%s/sitemap.xml</loc></sitemap>
</sitemapindex>`, serverURL(r))
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSitemap(server.URL + "/sitemap.xml"); err != nil {
		t.Fatalf("AddSitemap: %v", err)
	}

	if got := atomic.LoadInt32(&sitemapFetches); got != 1 {
		t.Fatalf("sitemap fetches = %d, want 1", got)
	}
	if got := scheduler.Metrics().Scheduled; got != 0 {
		t.Fatalf("Scheduled = %d, want 0", got)
	}
}

func TestScheduler_AddSitemapVisitedURLSkipsBeforeDepthCap(t *testing.T) {
	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	sitemapURL := "https://example.com/sitemap.xml"
	visited := map[string]bool{sitemapVisitKey(sitemapURL): true}
	err := scheduler.addSitemap(context.Background(), sitemapURL, visited, defaultSitemapMaxDepth+1)
	if err != nil {
		t.Fatalf("addSitemap visited URL error = %v, want nil", err)
	}
}

func TestScheduler_AddSitemapDepthCap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		next := r.URL.Query().Get("next")
		if next == "" {
			next = "0"
		}
		fmt.Fprintf(w, `<sitemapindex>
  <sitemap><loc>%s/sitemap.xml?next=%s0</loc></sitemap>
</sitemapindex>`, serverURL(r), next)
	}))
	defer server.Close()

	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	err := scheduler.AddSitemap(server.URL + "/sitemap.xml")
	if !errors.Is(err, errSitemapDepthExceeded) {
		t.Fatalf("AddSitemap error = %v, want errSitemapDepthExceeded", err)
	}
}

func TestAbsoluteSitemapURLResolvesRelativeLoc(t *testing.T) {
	got, err := absoluteSitemapURL("https://example.com/sitemaps/main.xml", "page")
	if err != nil {
		t.Fatalf("absoluteSitemapURL: %v", err)
	}
	if got != "https://example.com/sitemaps/page" {
		t.Fatalf("absolute URL = %q, want https://example.com/sitemaps/page", got)
	}
}

func TestSitemapVisitKeyPreservesWWWHost(t *testing.T) {
	wwwKey := sitemapVisitKey("HTTPS://www.example.com/sitemap.xml#fragment")
	rootKey := sitemapVisitKey("https://example.com/sitemap.xml")
	if wwwKey == rootKey {
		t.Fatalf("sitemapVisitKey collapsed distinct sitemap hosts: %q", wwwKey)
	}
	if wwwKey != "https://www.example.com/sitemap.xml" {
		t.Fatalf("wwwKey = %q, want https://www.example.com/sitemap.xml", wwwKey)
	}
}

func serverURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func TestDiscoveryContinuesAfterOriginLimit(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, CrawlExternal: true, MaxRequestsPerOrigin: 1}, nil)
	s.setAuxTransport(syntheticSite(t, map[string]string{checkpointOrigin + "/robots.txt": "200 Sitemap: /first.xml\nSitemap: https://other.test/second.xml", "https://other.test/second.xml": "200 <urlset><url><loc>https://other.test/a</loc></url></urlset>"}, map[string]int{}))
	if err := s.DiscoverSitemaps(t.Context(), checkpointOrigin); err != nil || len(s.discovery.Memberships) != 1 {
		t.Fatal(err, s.discovery)
	}
}

func TestExactAuditLimit(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/", Audit: true, MaxURLs: 10}, nil)
	ctx, cancel := context.WithCancelCause(t.Context())
	s.DiscoveryStep(ctx, func() error { s.sampleEntries = 7; cancel(ErrInterrupt); return nil })
	if s.sampleEntries != 0 {
		t.Error("rolled back entries still counted")
		s.sampleEntries = 0
	}
	s.discovery.Manifests = []seo.Manifest{{}}
	_, err := s.readManifest(t.Context(), 0, s.config.SeedURL, strings.NewReader("<urlset>"+strings.Repeat("<url><loc>https://site.test/page</loc></url>", 1000)+"</urlset>"))
	if err != nil || s.discovery.SampleLimit != 0 || len(s.discovery.Memberships) != 1000 {
		t.Fatal(err, s.discovery.SampleLimit, len(s.discovery.Memberships))
	}
}

func TestRobotsSitemapScheme(t *testing.T) {
	for _, tc := range []struct{ origin, declared string }{
		{"https://site.test", "http://site.test:80"},
		{"http://site.test", "https://site.test:443"},
		{"https://site.test", "http://site.test"},
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: tc.origin + "/"}, nil)
		hits := map[string]int{}
		s.setAuxTransport(syntheticSite(t, map[string]string{
			tc.origin + "/robots.txt": "200 Sitemap: " + tc.declared + "/pages.xml\nSitemap: https://other.test/map.xml\nSitemap: https://site.test:8443/map.xml",
			tc.origin + "/pages.xml":  "200 <urlset><url><loc>" + tc.origin + "/shop</loc></url></urlset>",
		}, hits))
		if err := s.DiscoverSitemaps(t.Context(), tc.origin+"/"); err != nil || len(s.discovery.Memberships) != 1 || len(hits) != 2 || s.discovery.Manifests[1].PartialReason != "scope" || s.discovery.Manifests[2].PartialReason != "other_site" {
			t.Error(err, hits, s.discovery)
		}
	}
}

// A copied robots.txt can name other companies. That leaves a gap only if the
// site has no list of its own.
func TestSitemapsOfOtherSites(t *testing.T) {
	for own, want := range map[string]struct {
		partial bool
		reason  string
	}{
		"200 <urlset><url><loc>https://site.test/shop</loc></url></urlset>": {false, "other_site"},
		"200 <urlset></urlset>": {true, "scope"},
		"404 gone":              {true, "scope"},
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/"}, nil)
		hits := map[string]int{}
		s.setAuxTransport(syntheticSite(t, map[string]string{
			"https://site.test/robots.txt": "200 Sitemap: https://other.test/a.xml\nSitemap: https://site.test/pages.xml\nSitemap: https://another.test/b.xml\nSitemap: https://OTHER.test:443/a.xml",
			"https://site.test/pages.xml":  own,
		}, hits))
		if err := s.DiscoverSitemaps(t.Context(), "https://site.test/"); err != nil {
			t.Fatal(err)
		}
		d := s.discovery
		if d.Partial != want.partial || len(d.Manifests) != 3 || d.Manifests[1].PartialReason != want.reason || d.Manifests[2].PartialReason != want.reason || len(hits) != 2 {
			t.Error(own, hits, d)
		}
	}
	for _, tc := range []struct {
		a, b string
		want bool
	}{{"www.shop.co.uk", "cdn.shop.co.uk", false}, {"shop.co.uk", "cake.co.uk", true}, {"127.0.0.1", "shop.co.uk", false}, {"a.github.io", "b.github.io", true}} {
		if otherOwner(&url.URL{Host: tc.a}, &url.URL{Host: tc.b}) != tc.want {
			t.Error(tc)
		}
	}
}

func TestImageMembership(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/"}, nil)
	s.discovery.Manifests = []seo.Manifest{{}}
	_, err := s.readManifest(t.Context(), 0, s.config.SeedURL, strings.NewReader(`<urlset xmlns:image="http://schema.test/schemas/sitemap-image/1.1"><url><loc>https://site.test/shop</loc><image:image><image:loc>https://site.test/photo</image:loc></image:image></url></urlset>`))
	raw, _ := json.Marshal(s.discovery.Memberships)
	if err != nil || !strings.Contains(string(raw), `"has_images":true`) || strings.Contains(string(raw), "photo") {
		t.Error(err, string(raw))
	}
}

func TestSampleLimitKeepsAnEarlierFault(t *testing.T) {
	m := seo.Manifest{PartialReason: "http_error"}
	endSample(&m)
	if m.PartialReason != "http_error" {
		t.Error(m.PartialReason)
	}
}

func TestWebPageAtASitemapAddress(t *testing.T) {
	for body, want := range map[string]string{
		"<!DOCTYPE html><html><body>Home</body></html>": "web_page",
		"\ufeff\n<html><body>Home</body></html>":        "web_page",
		"<urlset><url>":                                 "invalid_or_incomplete",
		"<!-- made by a tool --><urlset><url><loc>https://site.test/a</loc></url></urlset>": "",
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/"}, nil)
		s.setAuxTransport(syntheticSite(t, map[string]string{"https://site.test/robots.txt": "200 Sitemap: https://site.test/map.xml", "https://site.test/map.xml": "200 " + body}, map[string]int{}))
		if err := s.DiscoverSitemaps(t.Context(), "https://site.test/"); err != nil || s.discovery.Partial != (want != "") || s.discovery.Manifests[0].PartialReason != want {
			t.Errorf("%q: %v %+v", body, err, s.discovery.Manifests)
		}
	}
}
