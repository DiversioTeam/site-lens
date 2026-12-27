package crawl

import (
	"bytes"
	"errors"
	"net/http"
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

// A second crash right after a resume must not forget what the first one sent.
func TestChargedCheckpointKeepsTheCount(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: "https://site.test/", MaxRequests: 6, MaxURLs: 10}
	o := &Orchestrator{config: cfg, scheduler: NewScheduler(cfg, nil), backoff: newBackoffTracker(), dispositions: map[string]string{}, progress: ProgressOptions{ConfigHash: "h", SetupPending: true}}
	if err := o.scheduler.AddDiscovered(cfg.SeedURL, "", 0, true); err != nil {
		t.Fatal(err)
	}
	cp, err := o.checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	next, err := ChargeCheckpoint(cfg, nil, cp, []string{"https://site.test/a", "https://site.test/b"}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := restored(cfg, nil, next)
	if err != nil || again.scheduler.policy.remaining != 3 {
		t.Fatal(again.scheduler.policy.remaining, err)
	}
	if _, err := ChargeCheckpoint(cfg, nil, next, []string{"https://site.test/a", "https://site.test/b"}, nil, true); !errors.Is(err, ErrNoRequestsLeft) {
		t.Error(err)
	}
	if _, err := ChargeCheckpoint(cfg, nil, next, []string{"https://site.test/a", "https://site.test/b"}, nil, false); err != nil {
		t.Error(err)
	}
}

// Such a site gets two requests for each page, also after a crash.
func TestChargedRequestsCountRobotsThatNobodyMayKeep(t *testing.T) {
	for header, want := range map[string]int{"no-store": 6, "max-age=600": 8} {
		cfg := seo.RuntimeConfig{SeedURL: "https://site.test/", MaxRequests: 11, RespectRobots: true}
		s := NewScheduler(cfg, nil)
		s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp := batchResponse(r, 404)
			resp.Header = http.Header{"Cache-Control": {header}}
			return resp, nil
		}))
		if err := s.robots.authorize(t.Context(), cfg.SeedURL, false); err != nil {
			t.Fatal(err)
		}
		raw, err := s.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		next := NewScheduler(cfg, nil)
		if err := next.Restore(raw); err != nil {
			t.Fatal(err)
		}
		next.ChargeRequests([]string{"https://site.test/a", "https://site.test/b"})
		if next.policy.remaining != want {
			t.Error(header, next.policy.remaining)
		}
	}
}
