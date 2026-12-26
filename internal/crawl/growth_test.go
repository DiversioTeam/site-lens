package crawl

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const growthOrigin = "https://growth.example"

func growthScheduler(t *testing.T, g seo.GrowthLimits) *Scheduler {
	t.Helper()
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	return NewScheduler(seo.RuntimeConfig{SeedURL: growthOrigin + "/", MaxDepth: 2, CrawlExternal: true, Growth: g}, nil)
}

func growthDecision(t *testing.T, s *Scheduler, path, want string) {
	t.Helper()
	raw := path
	if strings.HasPrefix(raw, "/") {
		raw = growthOrigin + path
	}
	if err := s.AddDiscovered(raw, growthOrigin+"/", 0, true); err != nil {
		t.Fatal(err)
	}
	key := normalize.MustNormalize(raw)
	if got := s.SkippedURLs()[key]; got != want || s.seen[key] != (want == "") {
		t.Fatalf("admitting %q: got %q, want %q", path, got, want)
	}
}

func TestGrowthQueryFamilies(t *testing.T) {
	s := growthScheduler(t, seo.GrowthLimits{MaxQueryVariants: 2, QueryParameters: []string{"color", "size"}})
	for _, path := range []string{"/list?cat=a&color=red", "/list?cat=a&color=red#two", "/list?color=blue&cat=a",
		"/list?color=red&cat=b", "/list?cat=a&color=red&size=large", "/list?cat=a", "/list?cat=b", "/list?cat=c",
		"/list/?cat=a&color=red", "/List?cat=a&color=red", "https://other.example/list?cat=a&color=red"} {
		growthDecision(t, s, path, "")
	}
	growthDecision(t, s, "/list?cat=a&color=green", queryLimit)
	growthDecision(t, s, "/list?color=green&color=blue&cat=a", queryLimit)
	growthDecision(t, s, "/list?cat=a&%63olor=blue", queryLimit)
	if len(s.SkippedURLs()) != 3 || s.Metrics().Pending != 10 {
		t.Fatalf("wrong query coverage %+v", s.Metrics())
	}

	s = growthScheduler(t, seo.GrowthLimits{MaxQueryVariants: 1})
	growthDecision(t, s, "/list?a=1&b=2", "")
	growthDecision(t, s, "/list?b=2&a=1", queryLimit)
	growthDecision(t, s, "/list?b=2", "")
	growthDecision(t, s, "/list?B=3", "")
}

func TestGrowthCalendarFamilies(t *testing.T) {
	s := growthScheduler(t, seo.GrowthLimits{MaxCalendarPages: 1})
	for _, pair := range [][2]string{
		{"/events/2024-02-29", "/events/2025-10-30"},
		{"/events/2024-02", "/events/2025-11"},
		{"/events/2025/12", "/events/2026/01"},
		{"/events/2026/01/01/", "/events/2026/02/02/"},
		{"/events/2024-02?lang=en", "/events/2025-01?lang=en"},
		{"/events?lang=en&date=2025-12-31", "/events?date=2026-01-01&lang=en"},
		{"/events?year=2024&month=03", "/events?month=04&year=2026"},
		{"/events?year=2024&month=03&day=01", "/events?day=02&year=2026&month=04"},
		{"/events?month=2024-07", "/events?month=2025-11"},
	} {
		growthDecision(t, s, pair[0], "")
		growthDecision(t, s, pair[1], calendarLimit)
	}
	for _, path := range []string{"/events/2025-02-29", "/events/2025-13", "/events/2025/99", "/events/2025-12-23/story",
		"/events/2025-01?lang=fr", "/events?date=2025-12-31&lang=fr", "/news/2026-01", "/events?month=06", "/events/1", "/events/2"} {
		growthDecision(t, s, path, "")
	}
}

func TestGrowthAdmissionIsAtomicAcrossFamilies(t *testing.T) {
	s := growthScheduler(t, seo.GrowthLimits{MaxQueryVariants: 1, Templates: []seo.GrowthTemplate{
		{Path: "/*/*", MaxURLs: 1}, {Path: "/products/*", MaxURLs: 2}, {Path: "/café/*/", MaxURLs: 1},
	}})
	growthDecision(t, s, "/products/a?size=small", "")
	growthDecision(t, s, "/products/a?size=large", queryLimit)
	growthDecision(t, s, "/products/b", "")
	growthDecision(t, s, "/products/c", templateLimit)
	growthDecision(t, s, "/products/c/", "")
	growthDecision(t, s, "/products/", "")
	growthDecision(t, s, "/reviews/a", "")
	growthDecision(t, s, "/reviews/b", templateLimit)
	growthDecision(t, s, "https://other.example/reviews/a", "")
	growthDecision(t, s, "/caf%C3%A9/a%2Fb/", "")
	growthDecision(t, s, "/café/a/b/", "")
	growthDecision(t, s, "/café/y/", templateLimit)
}

func TestGrowthOwnerInventoryAndRestore(t *testing.T) {
	limits := seo.GrowthLimits{MaxCalendarPages: 1, MaxQueryVariants: 1, Templates: []seo.GrowthTemplate{{Path: "/catalog/*", MaxURLs: 2}}}
	s := growthScheduler(t, limits)
	if err := s.AddSeed(growthOrigin+"/catalog/start", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddInventory(strings.NewReader(`{"version":1,"routes":[{"url":"/catalog/required","priority":1,"aliases":["/catalog/old"]}]}`), growthOrigin); err != nil {
		t.Fatal(err)
	}
	s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{Request: r, StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<urlset><url><loc>/catalog/a</loc></url><url><loc>/catalog/b</loc></url><url><loc>/catalog/c</loc></url></urlset>`))}, nil
	}))
	if err := s.AddSitemap(growthOrigin + "/sitemap.xml"); err != nil {
		t.Fatal(err)
	}
	if s.SkippedURLs()[growthOrigin+"/catalog/c"] != templateLimit || s.Metrics().Pending != 5 || len(s.Discovery().Memberships) != 3 {
		t.Fatal("sitemap caps dropped membership or excluded an owner URL")
	}
	growthDecision(t, s, "/date/2025-01", "")
	growthDecision(t, s, "/facet?page=1", "")
	for range 4 {
		if _, _, _, err := s.nextCandidate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	raw := frontierSnapshot(t, s)
	resumed := growthScheduler(t, limits)
	if err := resumed.Restore(raw); err != nil {
		t.Fatal(err)
	}
	legacy := growthScheduler(t, limits)
	legacy.RestoreState(s.ResumeState())
	for _, scheduler := range []*Scheduler{s, resumed, legacy} {
		growthDecision(t, scheduler, "/date/2025-02", calendarLimit)
		growthDecision(t, scheduler, "/facet?page=2", queryLimit)
		growthDecision(t, scheduler, "/catalog/d", templateLimit)
		growthDecision(t, scheduler, "/unrelated", "")
		if !reflect.DeepEqual(s.SkippedURLs(), scheduler.SkippedURLs()) || !reflect.DeepEqual(s.PendingURLs(), scheduler.PendingURLs()) || s.Metrics() != scheduler.Metrics() {
			t.Fatal("resumed family caps differ from uninterrupted crawl")
		}
	}
	var cp frontierCheckpoint
	if err := json.Unmarshal(raw, &cp); err != nil {
		t.Fatal(err)
	}
	cp.Frontier.OwnerSeeds = nil
	bad, _ := json.Marshal(cp)
	if err := growthScheduler(t, limits).Restore(bad); err == nil {
		t.Fatal("accepted checkpoint with inconsistent owner counters")
	}
}

func TestGrowthLimitsUnderConcurrentDiscovery(t *testing.T) {
	for _, limit := range []int{0, 7} {
		s := growthScheduler(t, seo.GrowthLimits{MaxQueryVariants: limit})
		var wg sync.WaitGroup
		for i := range 100 {
			wg.Go(func() {
				if err := s.AddDiscovered(fmt.Sprintf("%s/list?color=%d", growthOrigin, i), growthOrigin+"/", 0, true); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		want := limit
		if want == 0 {
			want = 100
		}
		if m := s.Metrics(); m.Pending != want || m.Discovered != 100 || len(s.SkippedURLs()) != 100-want {
			t.Fatalf("unexpected admission under concurrency: %+v", m)
		}
	}
}

func TestGrowthLimitsRejectAmbiguousConfiguration(t *testing.T) {
	for _, g := range []seo.GrowthLimits{
		{MaxQueryVariants: -1}, {MaxCalendarPages: -1}, {QueryParameters: []string{"size"}},
		{MaxQueryVariants: 1, QueryParameters: []string{"color", "color"}}, {MaxQueryVariants: 1, QueryParameters: []string{" "}},
		{Templates: []seo.GrowthTemplate{{Path: "/catalog/*", MaxURLs: 1}, {Path: "/catalog/*", MaxURLs: 2}}},
		{Templates: []seo.GrowthTemplate{{Path: "/*", MaxURLs: 0}}},
	} {
		if g.Validate() == nil {
			t.Fatalf("accepted invalid limits %+v", g)
		}
	}
	for _, path := range []string{"//host/path", "/a%2Fb", "/../path", "/docs/**", "/docs/*-suffix", "/x?query=", "/foo#x", "not-a-path"} {
		g := seo.GrowthLimits{Templates: []seo.GrowthTemplate{{Path: path, MaxURLs: 1}}}
		if g.Validate() == nil {
			t.Errorf("accepted invalid template %q", path)
		}
	}
}
func TestSessionPaths(t *testing.T) {
	s := growthScheduler(t, seo.GrowthLimits{MaxSessionPaths: 2})
	for i := 1; i <= 3; i++ {
		want := ""
		if i == 3 {
			want = sessionLimit
		}
		growthDecision(t, s, fmt.Sprintf("/item;jsessionid=%d", i), want)
	}
}
