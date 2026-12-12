package crawl

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestInventoryScopePriorityAndRedaction(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	base := "https://example.test"
	urls, err := s.AddInventory(strings.NewReader(`{"version":1,"routes":[
 {"url":"/a","aliases":["/alternate"],"family":"Guide","preferred":"/a","locale":"en"},
 {"url":"/b?token=secret","priority":10,"migration_target":"/new"},
 {"url":"/c","preferred":"https://outside.test/story"}]}`), base+"/seed")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(urls, []string{base + "/b?token=secret"}) {
		t.Fatalf("invalid priorities %v", urls)
	}
	pending := s.PendingURLs()
	if len(pending) != 5 || !strings.HasPrefix(pending[0], base+"/b?token=redacted-") || pending[1] != base+"/a" || s.SkippedURLs()["https://outside.test/story"] != "scope" {
		t.Fatalf("pending=%v skipped=%v", pending, s.SkippedURLs())
	}
	raw, _, _, err := s.Next(t.Context())
	if err != nil || raw != urls[0] {
		t.Fatal("a redacted identity replaced the original HTTP request")
	}
	b, _ := json.Marshal(s.Discovery())
	if strings.Contains(string(b), "secret") {
		t.Fatal("credential retained in inventory")
	}
}

func TestInventoryValidationPrecedesScheduling(t *testing.T) {
	for _, tail := range []string{
		`{"url":"/ok"}`, `{"url":"/new","aliases":["/ok"]}`, `{"url":"ftp://example.org/a"}`, `{"url":"/new","visibility":"maybe"}`,
		`{"url":"//remote.test/"}`, `{"url":"/a","migration_target":"/b","preferred":"/c"}`, `{"url":"https://me:password@example.test/"}`, `{"url":"/url","priority":-1}`, `{"url":"/url","x":0}`, `{"url":"/r","migration_target":"/r"}`,
	} {
		s := NewScheduler(seo.RuntimeConfig{}, nil)
		_, err := s.AddInventory(strings.NewReader(`{"version":1,"routes":[{"url":"/ok"},`+tail+`]}`), "https://example.org")
		if err == nil || s.Metrics().Pending != 0 || s.Discovery() != nil {
			t.Fatalf("accepted invalid inventory: %s", tail)
		}
	}
}

func TestManifestStreamsPreserveEvidence(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "Sitemap: http://%s/main.xml.gz\nSitemap: http://%s/main.xml.gz\n", r.Host, r.Host)
		case "/main.xml.gz":
			gz := gzip.NewWriter(w)
			fmt.Fprint(gz, `<sitemapindex><sitemap><loc>/redirect</loc><lastmod>2025-02-29</lastmod></sitemap><sitemap><loc>/rss</loc></sitemap><sitemap><loc>/atom</loc></sitemap><sitemap><loc>/fault</loc></sitemap></sitemapindex>`)
			gz.Close()
		case "/redirect":
			http.Redirect(w, r, "/pages/set.xml.gz", 302)
		case "/pages/set.xml.gz":
			gz := gzip.NewWriter(w)
			fmt.Fprint(gz, `<urlset xmlns:xhtml="http://www.w3.org/1999/xhtml" xmlns:image="urn:media">
   <url><loc>page</loc><lastmod>2024-02-29</lastmod><image:image><image:loc>/image</image:loc></image:image>
   <xhtml:link rel="alternate" hreflang="fr" href="/fr?page=2&amp;signature=secret"/></url>
   <url><loc>page</loc><lastmod>bad</lastmod></url></urlset>`)
			gz.Close()
		case "/rss":
			fmt.Fprint(w, `<rss version="2.0"><channel><link>/not-a-page</link><item><link>/episode</link><pubDate>Wed, 02 Oct 2002 13:00:00 GMT</pubDate></item></channel></rss>`)
		case "/atom":
			fmt.Fprint(w, `<feed xmlns="http://www.w3.org/2005/Atom"><entry><updated>2024-02-29T06:00:00Z</updated><link rel="self" href="/feed"/><link rel="alternate" href="/post"/></entry></feed>`)
		case "/fault":
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected visit %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: true}, nil)
	if err := s.DiscoverSitemaps(t.Context(), srv.URL+"/folder/page"); err != nil {
		t.Fatal(err)
	}
	d := s.Discovery()
	if hits.Load() != 7 || !d.Partial || len(d.Manifests) != 5 || len(d.Memberships) != 4 || d.Manifests[4].HTTPStatus != 404 || !d.Manifests[1].InvalidLastmod || d.Manifests[1].FinalURL != srv.URL+"/pages/set.xml.gz" {
		t.Fatalf("sources: %+v hits=%d", d, hits.Load())
	}
	if got := s.PendingURLs(); !slices.Equal(got, []string{srv.URL + "/pages/page", srv.URL + "/episode", srv.URL + "/post"}) {
		t.Fatalf("unexpected queue %v", got)
	}
	if d.Memberships[0].InvalidLastmod || !d.Memberships[1].InvalidLastmod || d.Memberships[2].InvalidLastmod || d.Memberships[3].InvalidLastmod || d.Memberships[1].Position != 2 || len(d.Memberships[0].Alternates) != 1 {
		t.Fatalf("evidence: %+v", d.Memberships)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "secret") {
		t.Fatal("unredacted alternate")
	}
}

func TestDiscoveryBoundaries(t *testing.T) {
	for _, xml := range []string{"", "<urlset/><rss/>", "<other/>", "<urlset/> trailing", "<urlset>" + strings.Repeat("<url/>", 50001) + "</urlset>"} {
		var m seo.Manifest
		err := streamManifest(t.Context(), strings.NewReader(xml), &m, func(xmlEntry) error { return nil })
		if err == nil || m.Count > 50000 {
			t.Errorf("accepted invalid or unbounded document, count=%d", m.Count)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		gz := gzip.NewWriter(w)
		fmt.Fprintf(gz, "<urlset>%s<url><loc>/page</loc></url></urlset>", strings.Repeat(" ", 4096))
		gz.Close()
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{MaxBytes: 512}, nil)
	if err := s.AddSitemap(srv.URL); err == nil || !s.Discovery().Partial || s.Metrics().Pending != 0 {
		t.Fatal("gzip expansion escaped the byte budget")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if streamManifest(ctx, strings.NewReader("<urlset/>"), &seo.Manifest{}, nil) != context.Canceled {
		t.Fatal("ignored cancellation")
	}
}

func TestFIFOWithRestoredPriorities(t *testing.T) {
	q := newURLQueue()
	q.Push("a", "a", 0, 0)
	q.Push("b", "b", 0, -1)
	q.Push("c", "c", 0, 1)
	q.Push("d", "d", 0, 0)
	q.Restore(q.Snapshot())
	var got []string
	for q.Len() > 0 {
		u, _, _ := q.Pop()
		got = append(got, u)
	}
	if !reflect.DeepEqual(got, []string{"c", "a", "d", "b"}) {
		t.Fatal(got)
	}
}

func TestSitemapNamespacesAndRootIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<urlset xmlns:x="urn:extra">
 <url><loc>/</loc></url><url><loc>/real</loc><x:loc>/other</x:loc></url>
 <x:url><loc>/unrelated</loc></x:url>
 <url><loc>/ambiguous</loc><loc>/other</loc></url>
 </urlset>`)
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := s.AddSeed(srv.URL, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddInventory(strings.NewReader(`{"version":1,"routes":[{"url":"/"}]}`), srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSitemap(srv.URL + "/sitemap.xml"); err != nil {
		t.Fatal(err)
	}
	d := s.Discovery()
	if !d.Partial || len(d.Memberships) != 2 || !slices.Equal(s.PendingURLs(), []string{srv.URL + "/", srv.URL + "/real"}) {
		t.Fatalf("discovery %+v, pending %v", d, s.PendingURLs())
	}
}

func TestMalformedDeclarationsAreBounded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
		fmt.Fprint(w, strings.Repeat("Sitemap: ftp://example.test/file\n", maxRunManifests+1))
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := s.DiscoverSitemaps(t.Context(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if d := s.Discovery(); !d.Partial || len(d.Manifests) != maxRunManifests {
		t.Fatalf("partial=%t manifests=%d", d.Partial, len(d.Manifests))
	}
}
