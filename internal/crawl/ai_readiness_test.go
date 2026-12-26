package crawl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGuideBodyEvidence(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{200, "\ufeff \n<!-- edge -->\n<!DoCtYpE html><html>", "html"},
		{200, "<html lang=\"fr\">", "html"},
		{200, "<title>Page not found</title><h1>404</h1>", "html"},
		{200, "<!-- edge -->\r\n<TITLE lang=\"fr\">Introuvable</TITLE>", "html"},
		{200, "<!-- no visible content", "empty"},
		{200, "# Document titles\n\n~~~html\n<title>Error</title>\n~~~", "text"},
		{200, "<https://example.org/title>\n\n# Documentation", "text"},
		{200, "<title-case>\n\n# Documentation", "text"},
		{200, "# Documentation\n\n`<html>`\n<html>", "text"},
		{200, "\n # Help\n\n[Guide](/guide/)", "text"},
		{200, "\ufeff \n", "empty"},
		{200, "binary\x00data", "non_text"},
		{200, "\xff", "non_text"},
		{206, "# Partial", "partial"},
		{200, strings.Repeat("a", defaultAIReadinessMaxBytes+1), "partial"},
		{404, "<html>Missing</html>", ""},
		{503, "", ""},
	} {
		if got := guideKind(tc.status, []byte(tc.body)); got != tc.want {
			t.Errorf("status %d, bytes %d: kind %q, want %q", tc.status, len(tc.body), got, tc.want)
		}
	}
}

func TestReadinessReportsAppFallbackWithoutLosingRobotsDirectives(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("User-agent: GPTBot\r\nDisallow: /\r\n\r\n"))
		}
		_, _ = w.Write([]byte("<!doctype html><html><head><title>App</title></head></html>"))
	}))
	defer server.Close()
	check, err := CheckSiteAIReadiness(t.Context(), server.URL, server.Client())
	if err != nil || !check.RobotsHasHTML || check.LLMSTxtKind != "html" || check.LLMSTxtStatus != 200 || check.LLMSTxtBytes == 0 || len(check.DocumentNotes()) != 2 {
		t.Fatalf("incomplete fallback evidence %+v, %v", check, err)
	}
	for _, c := range check.Crawlers {
		if c.UserAgent == "GPTBot" && !c.Unknown && !c.Allowed {
			return
		}
	}
	t.Fatal("existing training policy lost")
}

func TestCheckSiteAIReadinessEvaluatesRobotsAndLLMSTxt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(`
User-agent: GPTBot
Disallow: /

User-agent: PerplexityBot
Disallow: /

User-agent: *
Allow: /
`))
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# Example Site\n\n> Canonical docs and product guides.\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	got, err := CheckSiteAIReadiness(context.Background(), server.URL+"/some/page", server.Client())
	if err != nil {
		t.Fatalf("CheckSiteAIReadiness: %v", err)
	}
	if got.RobotsStatus != http.StatusOK {
		t.Fatalf("RobotsStatus = %d, want 200", got.RobotsStatus)
	}
	if got.LLMSTxtStatus != http.StatusOK || got.LLMSTxtBytes == 0 {
		t.Fatalf("LLMSTxt = status %d bytes %d, want 200 non-empty", got.LLMSTxtStatus, got.LLMSTxtBytes)
	}

	byAgent := make(map[string]seo.AICrawlerPolicy, len(got.Crawlers))
	for _, c := range got.Crawlers {
		byAgent[c.UserAgent] = c
	}
	for _, name := range []string{"ChatGPT-User", "Claude-User", "Perplexity-User"} {
		if byAgent[name].Role != seo.AICrawlerRoleUser {
			t.Fatalf("user initiated role: %+v", byAgent[name])
		}
	}
	if byAgent["GPTBot"].Allowed {
		t.Fatalf("expected GPTBot to be disallowed: %+v", byAgent["GPTBot"])
	}
	if byAgent["PerplexityBot"].Allowed {
		t.Fatalf("expected PerplexityBot to be disallowed: %+v", byAgent["PerplexityBot"])
	}
	if !byAgent["OAI-SearchBot"].Allowed {
		t.Fatalf("expected OAI-SearchBot to be allowed: %+v", byAgent["OAI-SearchBot"])
	}
}

func TestCheckSiteAIReadinessHandlesMissingFilesFailOpen(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	got, err := CheckSiteAIReadiness(context.Background(), server.URL, server.Client())
	if err != nil {
		t.Fatalf("CheckSiteAIReadiness: %v", err)
	}
	if got.RobotsStatus != http.StatusNotFound {
		t.Fatalf("RobotsStatus = %d, want 404", got.RobotsStatus)
	}
	if got.LLMSTxtStatus != http.StatusNotFound || got.LLMSTxtBytes != 0 {
		t.Fatalf("LLMSTxt = status %d bytes %d, want 404 / 0", got.LLMSTxtStatus, got.LLMSTxtBytes)
	}
	for _, c := range got.Crawlers {
		if !c.Allowed {
			t.Fatalf("expected %s allowed when robots.txt is 404", c.UserAgent)
		}
	}
}

func TestUnsavedStartAccess(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	s.robots.rules["https://a.test"] = parseRobotsTxt([]byte("User-agent: Googlebot\nDisallow: /start\n"), time.Time{})
	s.robots.rules["https://b.test"] = parseRobotsTxt([]byte("User-agent: *\nAllow: /\n"), time.Time{})
	for _, pages := range [][][]string{nil, {{"https://b.test/start"}}} {
		var check seo.SiteAIReadiness
		s.CountPageAccess(&check, "https://a.test/start", pages)
		if len(check.Crawlers) != len(DefaultAICrawlers)+2 {
			t.Errorf("web crawlers: %v", check.Crawlers)
			continue
		}
		for _, p := range check.Crawlers {
			blocked := p.UserAgent == "Googlebot"
			if p.Unknown || p.StartBlocked != blocked || p.Blocked() != blocked || p.Allowed == blocked || p.Target != "/start" || p.Pages != len(pages) || p.BlockedPages != 0 || p.UnknownPages != 0 {
				t.Error(p)
			}
		}
	}
}

func TestPrivatePageAccess(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	const site = "https://a.test"
	s.robots.rules[site] = parseRobotsTxt([]byte("User-agent: Googlebot\nDisallow: /guide?token=private-answer$\nDisallow: /guide;sid=private-answer$\n"), time.Time{})
	for _, path := range []string{"/guide?token=private-answer", "/guide;sid=private-answer"} {
		raw := site + path
		s.rememberPrivateAccess(raw)
		var check seo.SiteAIReadiness
		s.CountPageAccess(&check, site+"/", [][]string{{site + "/"}, {normalize.Redact(raw)}})
		for _, p := range check.Crawlers {
			if p.UserAgent == "Googlebot" && (p.BlockedPages != 1 || p.UnknownPages != 0 || p.StartBlocked) {
				t.Error(p)
			}
		}
		s.CountPageAccess(&check, normalize.Redact(raw), nil)
		for _, p := range check.Crawlers {
			if strings.Contains(p.Target+p.MatchedRule, "private-answer") {
				t.Error("saved a private value in crawler evidence")
				break
			}
		}
	}
	// A redacted, unsaved start cannot be cleared by observing a different page.
	var resumed seo.SiteAIReadiness
	s.privateAccess = nil
	s.CountPageAccess(&resumed, normalize.Redact(site+"/guide?token=private-answer"), [][]string{{site + "/other"}})
	if got := resumed.Crawlers[0].AccessSummary(); got != "unknown" {
		t.Error("lost start reported as", got)
	}
}
func TestGuideDestination(t *testing.T) {
	for dest, want := range map[string]string{"/": "empty", "/docs/llms.txt": "text", "/html/llms.txt": "html"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/robots.txt":
				w.WriteHeader(404)
			case "/llms.txt":
				http.Redirect(w, r, dest, 302)
			case "/html/llms.txt":
				w.Header().Set("Content-Type", "text/html")
				w.Write([]byte("<p>Welcome</p>"))
			default:
				w.Write([]byte("# Guide"))
			}
		}))
		got, err := CheckSiteAIReadiness(t.Context(), srv.URL, srv.Client())
		srv.Close()
		if err != nil || got.LLMSTxtStatus != 302 || got.LLMSTxtKind != want {
			t.Error(dest, err, got.LLMSTxtStatus, got.LLMSTxtKind)
		}
	}
}
func TestAuditFeed(t *testing.T) {
	for _, p := range []string{"/feed", "/blog/feed/?id=1", "/x.rss", "/x.atom", "/x/rss.xml", "/atom.xml", "/feed.xml", "/posts/index.xml", "/rss/", "/feed.json", "/?feed=rss2"} {
		if !auditAsset("https://site.test" + p) {
			t.Error(p)
		}
	}
}

func TestFeedNamesInOrdinaryPages(t *testing.T) {
	for _, p := range []string{"/feedback", "/rss-help", "/feed/cattle", "/?feedback=1"} {
		if auditAsset("https://site.test" + p) {
			t.Error(p)
		}
	}
}

func TestAccessForOnePageAtTwoAddresses(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	const site = "https://site.test"
	s.robots.rules[site] = parseRobotsTxt([]byte("User-agent: *\nDisallow: /closed\n"), time.Time{})
	var check seo.SiteAIReadiness
	s.CountPageAccess(&check, site+"/", [][]string{{site + "/closed", site + "/copy"}, {site + "/closed/a", site + "/closed/b"}})
	for _, policy := range check.Crawlers {
		if policy.Pages != 2 || policy.BlockedPages != 1 {
			t.Error(policy)
		}
	}
}

func TestPrivateAccessBeforeRobots(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: false}, nil)
	const raw = "https://site.test/shop?token=private-answer"
	s.rememberPrivateAccess(raw)
	if len(s.privateAccess) > 0 {
		t.Error("remembered a decision before the rules arrived")
	}
	s.robots.rules["https://site.test"] = parseRobotsTxt([]byte("User-agent: *\nDisallow: /shop"), time.Time{})
	s.rememberPrivateAccess(raw)
	var check seo.SiteAIReadiness
	s.CountPageAccess(&check, normalize.Redact(raw), nil)
	if !check.Crawlers[0].StartBlocked {
		t.Error(check.Crawlers[0])
	}
}

// Several views of one list must not use up a small sample.
func TestSampleReadsOtherPagesBeforeViews(t *testing.T) {
	q := &urlQueue{index: map[string]bool{}, segments: map[string]int{"news": 1, "?https://site.test/news": 1}, quota: 5, seed: "https://site.test/"}
	for _, u := range []string{"https://site.test/news?topic=1", "https://site.test/news?topic=2", "https://site.test/about", "https://site.test/item?id=1"} {
		q.items = append(q.items, queueItem{RawURL: u, NormURL: u, Depth: 1})
	}
	var got []string
	for range 4 {
		got = append(got, q.popSample(nil).NormURL)
	}
	// Unread pages of a section that filled its share still come before another view.
	q.quota = 1
	for _, u := range []string{"https://site.test/news?topic=3", "https://site.test/news/one"} {
		q.items = append(q.items, queueItem{RawURL: u, NormURL: u, Depth: 1})
	}
	if u := q.popSample(nil).NormURL; u != "https://site.test/news/one" {
		t.Error(u)
	}
	q.items = append(q.items, queueItem{RawURL: "https://site.test/b?utm_source=x", NormURL: "https://site.test/b?utm_source=x", Depth: 1}, queueItem{RawURL: "https://site.test/c", NormURL: "https://site.test/c", Depth: 2})
	if u := q.popSample(nil).NormURL; u == "https://site.test/b?utm_source=x" {
		t.Error("read an advert link first")
	}
	if want := "https://site.test/about https://site.test/item?id=1 https://site.test/news?topic=1 https://site.test/news?topic=2"; strings.Join(got, " ") != want {
		t.Error(got)
	}
}

func TestCampaignAddressesComeLast(t *testing.T) {
	q := newURLQueue()
	q.seed, q.quota = "https://site.test/blog/", 1
	q.segments = map[string]int{"?https://site.test/x": 1}
	add := func(u string) { q.items = append(q.items, queueItem{RawURL: u, NormURL: u, Depth: 1}) }
	add("https://site.test/blog/sale?utm_source_platform=mail")
	add("https://site.test/x?utm_source=fb")
	add("https://site.test/contact")
	var got []string
	for range 3 {
		got = append(got, q.popSample(nil).NormURL)
	}
	if !slices.Equal(got, []string{"https://site.test/contact", "https://site.test/blog/sale?utm_source_platform=mail", "https://site.test/x?utm_source=fb"}) {
		t.Error(got)
	}
}

func TestNamedCrawlerGroups(t *testing.T) {
	for body, want := range map[string]bool{
		"User-agent: OAI-SearchBot\nDisallow: /": true,
		"User-agent: *\nDisallow: /":             false,
	} {
		for _, p := range crawlerPolicies(parseRobotsTxt([]byte(body), time.Now()), "/", false) {
			if p.UserAgent == "OAI-SearchBot" && (p.Allowed || p.Named != want) {
				t.Error(body, p)
			}
		}
	}
}

// A rule for part of the site is as deliberate as a rule for all of it.
func TestNamedBlockOfOneSection(t *testing.T) {
	for robots, want := range map[string]bool{
		"User-agent: OAI-SearchBot\nDisallow: /private/": true,
		"User-agent: *\nDisallow: /private/":             false,
	} {
		s := NewScheduler(seo.RuntimeConfig{SeedURL: "https://site.test/"}, nil)
		s.setAuxTransport(syntheticSite(t, map[string]string{"https://site.test/robots.txt": "200 " + robots}, map[string]int{}))
		if _, err := s.RobotsSitemaps(t.Context(), "https://site.test/"); err != nil {
			t.Fatal(err)
		}
		var check seo.SiteAIReadiness
		s.CountPageAccess(&check, "https://site.test/", [][]string{{"https://site.test/"}, {"https://site.test/private/a"}})
		for _, p := range check.Crawlers {
			if p.UserAgent == "OAI-SearchBot" && (p.StartBlocked || p.BlockedPages != 1 || p.Named != want) {
				t.Error(robots, p)
			}
		}
	}
}

// The order of the pages must not decide whether a block looks deliberate.
func TestWildcardBlockIsNotHiddenByNamedBlock(t *testing.T) {
	const wild, named = "https://site.test/closed", "https://blog.site.test/closed"
	for _, tc := range []struct {
		start string
		pages [][]string
		want  bool
	}{
		{"https://site.test/", [][]string{{wild}, {named}}, false},
		{"https://site.test/", [][]string{{named}, {wild}}, false},
		{"https://site.test/", [][]string{{named, wild}}, false},
		{"https://site.test/", [][]string{{wild, named}}, false},
		{wild, [][]string{{named}}, false},
		{"https://site.test/", [][]string{{named}, {named + "/a"}}, true},
	} {
		s := NewScheduler(seo.RuntimeConfig{}, nil)
		s.robots.rules["https://site.test"] = parseRobotsTxt([]byte("User-agent: *\nDisallow: /closed"), time.Time{})
		s.robots.rules["https://blog.site.test"] = parseRobotsTxt([]byte("User-agent: OAI-SearchBot\nDisallow: /closed"), time.Time{})
		var check seo.SiteAIReadiness
		s.CountPageAccess(&check, tc.start, tc.pages)
		for _, p := range check.Crawlers {
			if p.UserAgent == "OAI-SearchBot" && p.Named != tc.want {
				t.Error(tc, p)
			}
		}
	}
}

// A crawler that may not open an address on the way never reaches the start.
func TestBlockedStepOnTheWay(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	s.robots.rules["https://site.test"] = parseRobotsTxt([]byte("User-agent: OAI-SearchBot\nDisallow: /gate"), time.Time{})
	for via, want := range map[string]bool{"https://site.test/gate": true, "https://site.test/open": false, "https://unread.test/": false} {
		var check seo.SiteAIReadiness
		s.CountPageAccess(&check, "https://site.test/home", [][]string{{"https://site.test/home"}}, via)
		for _, p := range check.Crawlers {
			if p.StartBlocked != (want && p.UserAgent == "OAI-SearchBot") || p.Unknown || p.BlockedPages != 0 {
				t.Error(via, p)
			}
		}
	}
}
