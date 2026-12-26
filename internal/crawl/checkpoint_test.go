package crawl

import (
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const checkpointOrigin = "https://checkpoint.example"

func frontierSnapshot(t *testing.T, s *Scheduler) json.RawMessage {
	t.Helper()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCheckpointRestoresFrontierAndDiscovery(t *testing.T) {
	const origin = checkpointOrigin
	cfg := seo.RuntimeConfig{SeedURL: origin + "/", MaxDepth: 1, MaxDurationSeconds: 600, MaxRequests: 5, MaxRequestsPerOrigin: 3, MaxBytes: 2048}
	s := NewScheduler(cfg, nil)
	requests := 0
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.Path != "/index.xml" {
			t.Fatalf("unexpected network request %s", req.URL.Path)
		}
		return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<urlset><url><loc>/from-map</loc></url></urlset>`))}, nil
	})
	s.setAuxTransport(transport)
	if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddInventory(strings.NewReader(`{"version":1,"routes":[{"url":"/buy","priority":1},{"url":"/list"}]}`), cfg.SeedURL); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSitemap(origin + "/index.xml"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.nextCandidate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{origin + "/a%2fb?b=2&a=1", origin + "/buy#anchor", origin + "/buy", "https://other.example/"} {
		if err := s.AddDiscovered(url, cfg.SeedURL, 0, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDiscovered(origin+"/too-deep", origin+"/list", 1, true); err != nil {
		t.Fatal(err)
	}
	items := s.queue.Snapshot()
	items[len(items)-1].Priority = 4
	s.queue.Restore(items)
	s.policy.deadline = time.Now().Add(time.Minute)
	data := frontierSnapshot(t, s)
	restored := NewScheduler(cfg, nil)
	restored.setAuxTransport(transport)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	if s.Metrics() != restored.Metrics() || !reflect.DeepEqual(s.SkippedURLs(), restored.SkippedURLs()) ||
		!reflect.DeepEqual(s.Discovery(), restored.Discovery()) || !reflect.DeepEqual(s.queue.Snapshot(), restored.queue.Snapshot()) {
		t.Fatalf("restored metadata differs: %+v", restored.ResumeState())
	}
	if restored.policy.remaining != 4 || restored.policy.remainingBytes != s.policy.remainingBytes || restored.policy.remainingBytes >= 2048 || restored.policy.requests[origin] != 1 || time.Until(restored.Deadline()) > time.Minute {
		t.Fatal("resume minted fresh budget")
	}
	if err := restored.AddSitemap(origin + "/index.xml"); err != nil || requests != 1 {
		t.Fatalf("re-requested saved manifest: %d %v", requests, err)
	}
	if err := restored.AddDiscovered(origin+"/buy#anchor", cfg.SeedURL, 0, true); err != nil || s.Metrics() != restored.Metrics() {
		t.Fatal("raw discovery was counted twice")
	}
	first := s.queue.Len() - 1
	if restored.queue.Snapshot()[first].Parent != cfg.SeedURL {
		t.Fatal("lost first parent")
	}
	for i := 0; s.queue.Len() > 0; i++ {
		ar, an, ad, ae := s.nextCandidate(t.Context())
		br, bn, bd, be := restored.nextCandidate(t.Context())
		if ae != nil || be != nil || ar != br || an != bn || ad != bd {
			t.Fatalf("different admission order: %q %q", ar, br)
		}
		if i == 0 && (br != origin+"/a%2fb?b=2&a=1" || bn != origin+"/a%2Fb?b=2&a=1" || bd != 1) {
			t.Fatalf("lost priority, request identity or depth: %q %q %d", br, bn, bd)
		}
	}
	if err := restored.Restore(data); err == nil {
		t.Fatal("replayed a checkpoint onto a used scheduler")
	}
}

func TestCheckpointRobotsFreshnessAndPacing(t *testing.T) {
	const origin = checkpointOrigin
	for _, tc := range []struct {
		name, cacheControl, extra string
		advance                   time.Duration
		status                    int
		refresh                   bool
	}{
		{"fresh", "max-age=60", "", time.Second, 200, false},
		{"expiry", "max-age=60", "", time.Minute, 200, true},
		{"no-store", "no-store", "", time.Second, 200, true},
		{"sensitive directive", "max-age=60", "Disallow: /private?token=private-value\n", time.Second, 200, true},
		{"sensitive manifest", "max-age=60", "Sitemap: https://checkpoint.example/?signature=private-value\n", time.Second, 200, true},
		{"missing", "", "", time.Second, 404, false},
		{"unavailable", "", "", time.Second, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := time.Unix(5000, 0)
			calls := 0
			cfg := seo.RuntimeConfig{SeedURL: origin, RespectRobots: true}
			scheduler := func() *Scheduler {
				s := NewScheduler(cfg, nil)
				s.robots.now = func() time.Time { return clock }
				s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.String() != origin+"/robots.txt" {
						t.Fatalf("unexpected request %s", r.URL)
					}
					body := "User-agent: *\nDisallow: /deny*end$\nAllow: /deny/allowed/end$\nCrawl-delay: 3\nUser-agent: OtherBot\nAllow: /\n" + tc.extra
					if calls > 1 {
						body = "User-agent: *\nDisallow: /new\nCrawl-delay: 3\n"
					}
					return &http.Response{Header: http.Header{"Cache-Control": {tc.cacheControl}}, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
				}))
				return s
			}
			s := scheduler()
			before, _ := s.robots.rulesFor(t.Context(), origin)
			s.robots.reserveDelay(before, s.robots.userAgent)
			data := frontierSnapshot(t, s)
			if strings.Contains(string(data), "private-value") || tc.name == "no-store" && strings.Contains(string(data), "/deny") {
				t.Fatal("persisted a sensitive or noncacheable rule")
			}
			clock = clock.Add(tc.advance)
			resumed := scheduler()
			if err := resumed.Restore(data); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal("restore performed network I/O")
			}
			rules, _ := resumed.robots.rulesFor(t.Context(), origin)
			if tc.refresh {
				if calls != 2 || rules.isAllowed("/new", "SiteLens") {
					t.Fatalf("stale permission reused: %d calls", calls)
				}
			} else {
				if calls != 1 || rules.status != before.status || rules.failure != before.failure {
					t.Fatal("fresh robots policy lost")
				}
				for _, agent := range []string{"SiteLens", "OtherBot"} {
					for _, path := range []string{"/deny/end", "/deny/allowed/end", "/deny/end/more"} {
						a, b := before.decision(path, agent)
						c, d := rules.decision(path, agent)
						if a != c || b != d {
							t.Fatalf("different robots decision for %s %s", agent, path)
						}
					}
				}
			}
			if tc.status == 200 && tc.advance == time.Second && resumed.robots.reserveDelay(rules, "SiteLens") != 2*time.Second {
				t.Fatal("restored policy reset crawl delay")
			}
		})
	}
}

func TestCheckpointPreservesExhaustedBudgetsAndRetryAfter(t *testing.T) {
	for _, cfg := range []seo.RuntimeConfig{
		{SeedURL: checkpointOrigin, MaxRequests: 1},
		{SeedURL: checkpointOrigin, MaxRequestsPerOrigin: 1},
		{SeedURL: checkpointOrigin, MaxBytes: 2},
	} {
		s := NewScheduler(cfg, nil)
		transport := s.PageTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"1800"}}, Body: io.NopCloser(strings.NewReader("ok")), Request: r}, nil
		}))
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, cfg.SeedURL, nil)
		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 2)
		_, err = io.ReadFull(resp.Body, buf)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		saved := frontierSnapshot(t, s)
		other := NewScheduler(cfg, nil)
		if err := other.Restore(saved); err != nil {
			t.Fatal(err)
		}
		if !other.policy.retryAt[checkpointOrigin].Equal(s.policy.retryAt[checkpointOrigin]) || other.policy.retryAt[checkpointOrigin].IsZero() || !errors.Is(other.policy.available(checkpointOrigin), ErrRequestBudget) {
			t.Fatal("lost rate limits or minted budget")
		}
	}
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin}
	s := NewScheduler(cfg, nil)
	s.policy.deadline = time.Time{}
	fresh := NewScheduler(cfg, nil)
	if err := fresh.Restore(frontierSnapshot(t, s)); err != nil || !errors.Is(fresh.policy.available(checkpointOrigin), ErrRequestBudget) {
		t.Fatal("expiration lost on resume")
	}
}

func TestCheckpointRejectsUnsafeFrontier(t *testing.T) {
	for _, suffix := range []string{
		"?token=private-value", "?%74oken=private-value", "?api_key=private-value",
		normalize.Redact("?token=private-value"), "#auth=private-value", "?sig=",
	} {
		cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/"}
		s := NewScheduler(cfg, nil)
		if err := s.AddSeed(cfg.SeedURL+suffix, 0); err != nil {
			t.Fatal(err)
		}
		if raw, err := s.Snapshot(); err == nil || raw != nil || strings.Contains(err.Error(), "private-value") {
			t.Errorf("unsafe frontier accepted or disclosed: %s", suffix)
		}
	}
}

func TestCheckpointRestoreRejectsCorruptionAtomically(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", MaxDepth: 1, MaxRequests: 50, MaxBytes: 20}
	s := NewScheduler(cfg, nil)
	if err := s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	data := frontierSnapshot(t, s)
	for _, f := range []func(*frontierCheckpoint){
		func(c *frontierCheckpoint) { c.Version++ },
		func(c *frontierCheckpoint) { c.Remaining++ },
		func(c *frontierCheckpoint) { c.Remaining-- },
		func(c *frontierCheckpoint) { c.Requests[checkpointOrigin] = -1 },
		func(c *frontierCheckpoint) { c.RetryAt[checkpointOrigin] = time.Now() },
		func(c *frontierCheckpoint) { c.RemainingBytes++ },
		func(c *frontierCheckpoint) { c.RemainingTime = 24*time.Hour + time.Minute },
		func(c *frontierCheckpoint) { c.Frontier.Origin = "http://localhost" },
		func(c *frontierCheckpoint) { c.Frontier.TotalDiscovered++ },
		func(c *frontierCheckpoint) { c.Frontier.Queue[0].Depth = 2 },
		func(c *frontierCheckpoint) { c.Frontier.Queue[0].NormURL = checkpointOrigin + "/b" },
		func(c *frontierCheckpoint) { c.Frontier.Queue = append(c.Frontier.Queue, c.Frontier.Queue[0]) },
		func(c *frontierCheckpoint) {
			c.Frontier.Queue[0].Parent = "http://localhost/"
			c.Frontier.Queue[0].Depth = 1
		},
		func(c *frontierCheckpoint) {
			c.Frontier.Queue[0].RawURL = checkpointOrigin + "/?sig=redacted-0123456789abcdef0123456789abcdef"
		},
		func(c *frontierCheckpoint) { c.Robots[checkpointOrigin] = checkpointPolicy{MaxAge: 30 * time.Hour} },
		func(c *frontierCheckpoint) { c.Discovery.Memberships = []seo.Membership{{Manifest: 15, Position: 1}} },
	} {
		var cp frontierCheckpoint
		if err := json.Unmarshal(data, &cp); err != nil {
			t.Fatal(err)
		}
		f(&cp)
		modified, err := json.Marshal(cp)
		if err != nil {
			t.Fatal(err)
		}
		fresh := NewScheduler(cfg, nil)
		if err := fresh.Restore(modified); err == nil {
			t.Fatalf("corrupt checkpoint accepted %s", modified)
		}
		if fresh.Metrics() != (SchedulerMetrics{}) || len(fresh.robots.rules) != 0 || fresh.policy.remaining != cfg.MaxRequests || fresh.policy.remainingBytes != cfg.MaxBytes {
			t.Fatal("failed restore mutated scheduler")
		}
		if err := fresh.Restore(data); err != nil {
			t.Fatalf("subsequent valid restore failed: %v", err)
		}
	}
	for _, raw := range [][]byte{nil, []byte("null"), append(slices.Clone(data), '0'), []byte(`{"version":1,"unknown":true}`)} {
		if NewScheduler(cfg, nil).Restore(raw) == nil {
			t.Fatal("invalid JSON shape accepted")
		}
	}
	fs := filter.FilterSet{Exclude: []filter.Rule{{Type: filter.RulePath, Pattern: "/"}}}
	compiled, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if NewScheduler(cfg, compiled).Restore(data) == nil {
		t.Fatal("restored filtered URL")
	}
	for _, seed := range []string{"", "http://127.0.0.1/", "https://outside.example/"} {
		cfg.SeedURL = seed
		if !errors.Is(NewScheduler(cfg, nil).Restore(data), ErrOutOfScope) {
			t.Fatal("checkpoint granted a new origin")
		}
	}
}

func TestCheckpointNonRequestCredentialsRemainDeduplicated(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", MaxDepth: 2}
	fs := filter.FilterSet{Exclude: []filter.Rule{{Type: filter.RulePath, Pattern: "/filtered"}}}
	compiled, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() *Scheduler { return NewScheduler(cfg, compiled) }
	s := fresh()
	const parent = checkpointOrigin + "/signed?%74oken=private-one"
	const child = checkpointOrigin + "/safe"
	const filtered = checkpointOrigin + "/filtered?key=private-two"
	const external = "https://offsite.example/link?signature=private-three"
	const userinfo = "https://reader:private-four@offsite.example/link"
	const fragment = external + "#part"
	add := func(s *Scheduler) {
		t.Helper()
		for _, raw := range []string{parent, filtered, external, fragment, userinfo} {
			if err := s.AddDiscovered(raw, cfg.SeedURL, 0, raw == parent || raw == filtered); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(s)
	if data, err := s.Snapshot(); err == nil || data != nil {
		t.Fatal("serialized a pending signed request")
	}
	if raw, _, _, err := s.nextCandidate(t.Context()); err != nil || raw != parent {
		t.Fatalf("wrong original request %v", err)
	}
	if err := s.AddDiscovered(child, parent, 1, true); err != nil {
		t.Fatal(err)
	}
	want := s.Metrics()
	if want.Discovered != 6 || want.Pending != 1 || want.Scheduled != 2 || len(s.SkippedURLs()) != 3 {
		t.Fatalf("incorrect counters %+v", want)
	}
	skipped := s.SkippedURLs()
	for range 2 {
		data := frontierSnapshot(t, s)
		if strings.Contains(string(data), "private-") || strings.Contains(string(data), "reader:") {
			t.Fatal("checkpoint retained a secret")
		}
		s = fresh()
		if err := s.Restore(data); err != nil {
			t.Fatal(err)
		}
		add(s)
		if s.Metrics() != want || !reflect.DeepEqual(s.SkippedURLs(), skipped) || !slices.Equal(s.PendingURLs(), []string{child}) {
			t.Fatalf("repeated signed or external discovery changed metrics %+v", s.Metrics())
		}
	}
	if err := s.AddDiscovered(external+"#different", cfg.SeedURL, 0, false); err != nil || s.Metrics().Discovered != 7 {
		t.Fatal("distinct raw spelling collapsed")
	}
	if raw, _, depth, err := s.nextCandidate(t.Context()); err != nil || raw != child || depth != 2 {
		t.Fatal("lost child of signed page")
	}
}

func TestCheckpointRejectsPartialRedactions(t *testing.T) {
	for _, suffix := range []string{
		`?token="private-value"`, `?%74oken=secret'private-value`,
		normalize.Redact("?key=sample") + "'private-value",
		`?Policy=short'private-value` + strings.Repeat("x", 40), `?Policy=` + strings.Repeat("x", 40) + `'private-value`,
		`?next=%2Fcb%3Ftoken%3Dsecret'private-value`,
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin + "/"}, nil)
		if err := s.AddDiscovered("https://outside.example/"+suffix, checkpointOrigin, 0, false); err != nil {
			t.Fatal(err)
		}
		// A complete replacement may be stored, a partial one never.
		if raw, err := s.Snapshot(); strings.Contains(string(raw), "private-value") || err != nil && strings.Contains(err.Error(), "private-value") {
			t.Fatal("stored part of a credential", suffix)
		}
	}
}

func TestCheckpointKeepsHiddenNestedAddresses(t *testing.T) {
	for _, suffix := range []string{
		"?next=/path?code=private-value&x=1", "?next=/a%20b?code=private-value", "?next=/cb?token%3Dprivate-value", "?next=%2Fcb%3Ftoken%3Dprivate-value?page=2",
		"?next=/path?page=2&x=1", "?q=100%25?", "?next=%2Fshop%3Fpage%3D2",
		"?Policy=shipping?code=private-value&x=1", "?Policy=short?" + strings.Repeat("x", 40), "?a=1;jsessionid=private-value/more", "?a=1;a/b.token=private-value",
		"?Policy=privacy?utm_source=newsletter-2026-annual-report", "?a=1;next=/cb?token%3Dprivate-value", "?a=1;token=one?private-value", "?a=1;token=?private-value",
		"?a=1;=%2Fcb%3Ftoken%3Dprivate-value", "?a=1;x/token=private-value", "docs/token=1?page=2", "path;token='private-value", "?%74oken=secret'private-value", "?next=%2Fcb%3Ftoken%3Dsecret'private-value", "?token=\"private-value\"",
		"?token=part1 private-value", "?a=1 b&token=\"private-value\"", "?state=api_key%3Dprivate-value%26foo%3Dbar", "?state=token=private-value", "?next=%2Fcb%3Ftoken%3Dpart1 private-value", "?Policy=privacy terms and conditions for 2026 newsletter", "?Policy=redacted-prefix-and-forty-characters-of-private-value",
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin + "/"}, nil)
		if err := s.AddDiscovered("https://outside.example/"+suffix, checkpointOrigin, 0, false); err != nil {
			t.Fatal(err)
		}
		if raw, err := s.Snapshot(); err != nil || strings.Contains(string(raw), "private-value") {
			t.Error("a hidden key prevents a pause or is saved", suffix, err)
		}
	}
	id := normalize.Redact("?key=sample")[len("?key="):]
	for _, key := range []string{"?next=" + id + "'private-value", "?next=" + id + "?private-value", "?next=" + id + "')private-value", "?next=" + id + "',private-value", "?next=" + id + "''private-value", "?Policy=" + id + "'private-value", "?Policy=" + id + "')private-value", "?next=/path?code=" + id + "'private-value", "?next=/cb?token%3Dprivate-value"} {
		if !unsafeCheckpointReference("https://outside.example/" + key) {
			t.Error("accepted", key)
		}
	}
}

// A page can hold any link. What Redact hid must never prevent a pause.
func TestRedactionAndCheckpointAgree(t *testing.T) {
	parts := strings.Fields("' ? & ; # = ( mailto: , %3D %3F %26 %2F %40 %25 %253D / @ token next page Policy 2 + %20 ~ redacted- // https:// secret : %zz [x]")
	random := rand.New(rand.NewSource(1))
	for range 20000 {
		raw := "https://outside.example/"
		for range 2 + random.Intn(9) {
			raw += strings.ReplaceAll(parts[random.Intn(len(parts))], "~", " ")
		}
		clean := normalize.RedactURL(raw)
		if normalize.RedactURL(clean) != clean || unsafeCheckpointReference(clean) {
			t.Error(raw, clean)
		}
		if key, err := normalize.Normalize(raw); err == nil && unsafeCheckpointReference(key) {
			t.Error("address", raw, key)
		}
	}
}

func TestCheckpointFutureCrawlDelayReservation(t *testing.T) {
	for _, cache := range []string{"max-age=60", "no-store"} {
		t.Run(cache, func(t *testing.T) {
			now := time.Unix(1000, 0)
			calls := 0
			fresh := func() *Scheduler {
				s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", RespectRobots: true}, nil)
				s.robots.now = func() time.Time { return now }
				s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Cache-Control": {cache}}, Body: io.NopCloser(strings.NewReader("User-agent: *\nCrawl-delay: 3\n"))}, nil
				}))
				return s
			}
			s := fresh()
			rules, _ := s.robots.rulesFor(t.Context(), checkpointOrigin)
			if s.robots.reserveDelay(rules, "SiteLens") != 0 || s.robots.reserveDelay(rules, "SiteLens") != 3*time.Second {
				t.Fatal("missing reserved slot")
			}
			// Simulate a fetch timing out one second into a three-second wait.
			now = now.Add(time.Second)
			data := frontierSnapshot(t, s)
			other := fresh()
			if err := other.Restore(data); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal("restore performed I/O")
			}
			rules, _ = other.robots.rulesFor(t.Context(), checkpointOrigin)
			if wait := other.robots.reserveDelay(rules, "SiteLens"); wait != 5*time.Second {
				t.Fatalf("future reservation changed: %s", wait)
			}
			if (calls == 2) != (cache == "no-store") {
				t.Fatalf("wrong policy reuse %d", calls)
			}
		})
	}
}

func TestResumeRedirectedRobotsBudget(t *testing.T) {
	const rules = "https://rules.test"
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true, MaxRequests: 4}
	s := NewScheduler(cfg, nil)
	if err := s.AddSeed(checkpointOrigin+"/pending", 0); err != nil {
		t.Fatal(err)
	}
	s.setAuxTransport(syntheticSite(t, map[string]string{checkpointOrigin + "/robots.txt": "301 " + rules + "/robots.txt", rules + "/robots.txt": "200 User-agent: *\nDisallow: /private"}, map[string]int{}))
	if err := s.robots.authorize(t.Context(), checkpointOrigin, false); err != nil {
		t.Fatal(err)
	}
	resumed := NewScheduler(cfg, nil)
	resumed.setAuxTransport(syntheticSite(t, nil, map[string]int{}))
	if err := resumed.Restore(frontierSnapshot(t, s)); err != nil {
		t.Fatal(err)
	}
	if resumed.policy.remaining != 2 || resumed.policy.requests[rules] != 1 || resumed.Metrics().Pending != 1 {
		t.Fatal("lost pending work or budget")
	}
	if err := resumed.policy.checkURL(rules+"/page", false); !errors.Is(err, ErrOutOfScope) {
		t.Fatal(err)
	}
	if err := resumed.robots.authorize(t.Context(), checkpointOrigin+"/private", false); !errors.Is(err, errRobotsDenied) {
		t.Fatal(err)
	}
}

func TestResumeRobotsDiscoveryBudget(t *testing.T) {
	cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin, DiscoverSitemaps: true}
	s := NewScheduler(cfg, nil)
	s.setAuxTransport(syntheticSite(t, map[string]string{checkpointOrigin + "/robots.txt": "301 https://rules.test/robots.txt", "https://rules.test/robots.txt": "200 User-agent: *\nDisallow: /private"}, map[string]int{}))
	if _, err := s.RobotsSitemaps(t.Context(), checkpointOrigin); err != nil {
		t.Fatal(err)
	}
	if err := NewScheduler(cfg, nil).Restore(frontierSnapshot(t, s)); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailablePolicyRoundTrip(t *testing.T) {
	for _, code := range []int{401, 403, 451} {
		cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true}
		s := NewScheduler(cfg, nil)
		s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) { return batchResponse(r, code), nil }))
		s.robots.rulesFor(t.Context(), checkpointOrigin)
		next := NewScheduler(cfg, nil)
		if err := next.Restore(frontierSnapshot(t, s)); err != nil {
			t.Error(code, err)
		}
	}
}

func TestVersionOneBudgetSkip(t *testing.T) {
	const saved = `{
		"version":1,
		"frontier":{"origin":"https://checkpoint.example",
			"skipped":{"https://checkpoint.example/later":"budget"},
			"discovered":["https://checkpoint.example/","https://checkpoint.example/later"],
			"seen":["https://checkpoint.example/"],"total_discovered":2,"queue":[]},
		"discovery":{"version":1,"partial":false,"discover_sitemaps":false},"manifests_seen":[],
		"remaining_requests":1,"remaining_bytes":1024,"remaining_time_ns":1000000000,
		"origin_requests":{"https://checkpoint.example":1},"retry_at":{},"robots":{}
	}`
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", MaxRequests: 2, MaxRequestsPerOrigin: 1}, nil)
	if err := s.Restore([]byte(saved)); err != nil {
		t.Fatal(err)
	}
	if s.budgetSkipped != 1 || s.SkippedURLs()[checkpointOrigin+"/later"] != "request_limit" {
		t.Fatal(s.budgetSkipped, s.SkippedURLs())
	}
	if !strings.Contains(string(frontierSnapshot(t, s)), `"https://checkpoint.example/later":"request_limit"`) {
		t.Fatal("legacy skip written back")
	}
}
