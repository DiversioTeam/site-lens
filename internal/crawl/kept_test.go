package crawl

import (
	"bytes"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// The address of a page list can hold a key. It must neither be saved nor
// prevent a pause.
func TestPauseWithAKeyInASitemapAddress(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: "https://site.test/"}
	s := NewScheduler(cfg, nil)
	s.setAuxTransport(syntheticSite(t, map[string]string{
		"https://site.test/robots.txt":               "200 Sitemap: https://site.test/map.xml?key=PRIVATEVALUE",
		"https://site.test/map.xml?key=PRIVATEVALUE": "200 <urlset><url><loc>https://site.test/a</loc></url></urlset>",
	}, map[string]int{}))
	if err := s.DiscoverSitemaps(t.Context(), cfg.SeedURL); err != nil || len(s.discovery.Memberships) != 1 {
		t.Fatal(err, s.discovery)
	}
	if got := s.discovery.Manifests[0].URL; !strings.HasPrefix(got, "https://site.test/map.xml?key=redacted-") {
		t.Fatal("a reader cannot tell which sitemap this is", got)
	}
	raw, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) == "" || bytes.Contains(raw, []byte("PRIVATEVALUE")) {
		t.Fatal("the key was saved")
	}
	if err := NewScheduler(cfg, nil).Restore(raw); err != nil {
		t.Fatal(err)
	}
}

func TestChargedRequestsHaveALimit(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/", MaxRequests: 3, MaxRequestsPerOrigin: 2, CrawlExternal: true}, nil)
	if n := s.ChargeRequests([]string{"https://site.test/a", "https://site.test/b", "https://site.test/c", "::", "https://b.test/"}); n != 3 {
		t.Fatal(n, s.policy.remaining, s.policy.requests)
	}
	if s.policy.remaining != 0 || s.policy.requests["https://site.test"] != 2 {
		t.Fatal(s.policy.remaining, s.policy.requests)
	}
}
