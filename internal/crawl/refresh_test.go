package crawl

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestRefreshFrontier(t *testing.T) {
	const site = "https://site.test"
	for _, dest := range []string{site + "/new/", site + "/deny", "https://other.test/"} {
		cfg := seo.RuntimeConfig{SeedURL: site + "/old/", Audit: true, RespectRobots: true, MaxDepth: 1, MaxURLs: 3, MaxRequests: 50, MaxBytes: 1 << 20}
		s := NewScheduler(cfg, nil)
		rules := parseRobotsTxt([]byte("User-agent: *\nDisallow: /deny\n"), time.Now())
		rules.status = 200
		rules.maxAge = time.Hour
		s.robots.rules[site] = rules
		if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
			t.Fatal(err)
		}
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "site.test" || r.URL.Path == "/deny" {
				t.Error("unexpected request", r.URL)
			}
			return batchResponse(r, 200), nil
		})
		store := newTestStore()
		run := func(s *Scheduler, pause int) {
			f := NewFetcher(FetcherConfig{MaxFileSize: 1024, Timeout: 10 * time.Second})
			f.client.Transport = transport
			s.setAuxTransport(transport)
			o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: store, Progress: ProgressOptions{ClosedFrontier: true, ConfigHash: "test", PauseAfter: pause, Resume: store.checkpoint}})
			o.extractor = mapExtractor{byPath: map[string]seo.PageExtraction{
				"/old/": {ContentSignals: seo.ContentSignals{RefreshURL: dest}, Links: []seo.ExtractedLink{{URL: site + "/old/page"}, {URL: site + "/new/page"}, {URL: site + "/news", Feed: true}}},
				"/new/": {ContentSignals: seo.ContentSignals{RefreshURL: cfg.SeedURL}},
			}}
			if _, err := o.Run(t.Context(), 1); err != nil {
				t.Fatal(dest, err)
			}
		}
		run(s, 1)
		if store.checkpoint == nil || len(store.links) != 3 {
			t.Fatal("missing evidence")
		}
		run(NewScheduler(cfg, nil), 0)
		if dest == site+"/new/" && (len(store.pages) != 3 || store.pages[1].RawURL != dest || store.pages[1].Depth != 0 || store.pages[2].RawURL != site+"/new/page") {
			for _, p := range store.pages {
				t.Error(p.RawURL, p.Depth)
			}
		}
	}
}

type validatorRecorder struct {
	*testStore
	saved bool
}

func (s *validatorRecorder) SaveValidator(context.Context, int64, string, string, seo.ResponseHop) error {
	s.saved = true
	return nil
}

func TestUnsafeRefreshCannotBeReplayed(t *testing.T) {
	store := &validatorRecorder{testStore: newTestStore()}
	o := Orchestrator{store: store, config: seo.RuntimeConfig{CaptureValidators: true}}
	doc := seo.PageExtraction{Passages: &seo.PassageSet{}, ContentSignals: seo.ContentSignals{RefreshURL: "https://site.test/?token=value"}}
	resp := &FetchResult{FinalURL: "https://site.test/", StatusCode: 200, Validator: validationTag, Hops: []seo.ResponseHop{{}}}
	if err := o.captureValidator(t.Context(), 1, resp.FinalURL, resp, doc); err != nil || store.saved {
		t.Fatal(err, store.saved)
	}
}

func TestRefreshBeatsLinkAndSitemap(t *testing.T) {
	const start = "https://site.test/old"
	const dest = "https://site.test/next"
	s := NewScheduler(seo.RuntimeConfig{Audit: true, SeedURL: start, MaxDepth: 3, MaxURLs: 4}, nil)
	if err := s.schedule(dest, 0, false, true); err != nil {
		t.Fatal(err)
	}
	s.forward(start, start, dest, 0)
	if err := s.AddDiscovered(dest, start, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, key, depth := s.queue.Pop(); depth != 0 || key != dest {
		t.Fatal(key, depth)
	}
}

// The destination of a forwarding start page can leave the queue again.
func TestForwardedStartLeavesTheQueue(t *testing.T) {
	const site = "https://site.test"
	for name, tc := range map[string]struct {
		dest            string
		requests, pause int
	}{"private link": {site + "/new/?token=secret", 50, 1}, "request limit": {site + "/new/", 1, 0}} {
		cfg := seo.RuntimeConfig{SeedURL: site + "/old/", Audit: true, MaxDepth: 1, MaxURLs: 3, MaxRequests: tc.requests, MaxBytes: 1 << 20}
		s := NewScheduler(cfg, nil)
		if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
			t.Fatal(err)
		}
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) { return batchResponse(r, 200), nil })
		f := NewFetcher(FetcherConfig{MaxFileSize: 1024, Timeout: 10 * time.Second})
		f.client.Transport = transport
		s.setAuxTransport(transport)
		o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: f, Store: newTestStore(), Progress: ProgressOptions{ClosedFrontier: true, ConfigHash: "test", PauseAfter: tc.pause}})
		o.extractor = mapExtractor{byPath: map[string]seo.PageExtraction{"/old/": {ContentSignals: seo.ContentSignals{RefreshURL: tc.dest}}}}
		stats, err := o.Run(t.Context(), 1)
		if err != nil || stats.SavedPages != 1 {
			t.Error(name, stats, err)
		}
		if _, err := s.Snapshot(); err != nil {
			t.Error(name, err)
		}
	}
}
