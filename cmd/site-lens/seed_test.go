package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestSettleSeed(t *testing.T) {
	for _, tc := range []struct{ seed, final, want, fails string }{
		{"https://xn--bcher-kva.test/", "https://www.bücher.test:443/de", "https://www.xn--bcher-kva.test/de", ""},
		{"https://example.test:8443/", "https://www.example.test:8443/x", "https://www.example.test:8443/x", ""},
		{"https://www.co.uk/", "https://co.uk/", "", "forwards"},
		{"https://example.test/", "http://example.test/", "", "forwards"},
		{"https://example.test/a?b=1", "https://example.test/a?b=1", "https://example.test/a?b=1", ""},
		{"https://example.test/a?b=1", "https://www.example.test/en/", "https://www.example.test/en/", ""},
		{"https://www.example.test/", "https://example.test/", "https://example.test/", ""},
		{"http://example.test/", "https://www.example.test/", "https://www.example.test/", ""},
		{"http://example.test/", "https://example.test/", "https://example.test/", ""},
		{"https://example.test/", "https://example.test/login", "https://example.test/", ""},
		{"https://example.test/", "https://shop.example.test/x?session=1", "", "site-lens crawl run https://shop.example.test/x\n"},
		{"https://example.test/", "https://elsewhere.test/", "", "forwards to another host, port or scheme (elsewhere.test)"},
		{"https://example.test:8443/", "https://www.example.test/", "", "another host"},
	} {
		got, err := settleSeed(tc.seed, tc.final, "site-lens crawl run")
		if got != tc.want || (err != nil) != (tc.fails != "") || (err != nil && !strings.Contains(err.Error()+"\n", tc.fails)) {
			t.Errorf("%s -> %s: %q %v", tc.seed, tc.final, got, err)
		}
	}
	if got := crawl.MoveSitemap("https://example.test/map.xml?a=1", "https://example.test/x", "https://www.example.test/x"); got != "https://www.example.test/map.xml?a=1" {
		t.Error(got)
	}
	if got := crawl.MoveSitemap("https://cdn.test/map.xml", "https://example.test/x", "https://www.example.test/x"); got != "https://cdn.test/map.xml" {
		t.Error(got)
	}
}

// Every way to end without a page has words of its own that say what to do.
func TestNothingSavedNamesAReason(t *testing.T) {
	seen := map[string]string{}
	say := func(name string, a storage.URLAttempt) {
		got := nothingSaved([]storage.URLAttempt{a})
		if len(got) < 20 || strings.Contains(got, "not known") {
			t.Errorf("%s: %q", name, got)
		}
		if other, ok := seen[got]; ok {
			t.Errorf("%s says the same as %s", name, other)
		}
		seen[got] = name
	}
	for _, status := range []seo.AttemptStatus{seo.AttemptRobotsDenied, seo.AttemptRobotsUnavailable, seo.AttemptOutOfScope, seo.AttemptBudgetExceeded, seo.AttemptFilteredOut,
		seo.AttemptDNSError, seo.AttemptTimeout, seo.AttemptConnRefused, seo.AttemptSSLError, seo.AttemptFileTooLarge, seo.AttemptRedirectLoop, seo.AttemptInvalidRedirect} {
		say(string(status), storage.URLAttempt{ErrorType: string(status)})
	}
	for _, code := range []int{401, 403, 404, 429, 500} {
		say("HTTP", storage.URLAttempt{StatusCode: &code, ErrorType: string(seo.AttemptClientError)})
	}
	if got := nothingSaved([]storage.URLAttempt{{ErrorType: string(seo.AttemptRobotsUnavailable), ErrorMessage: "robots.txt policy unavailable: unreachable (dns_error)"}}); !strings.Contains(got, "no site by that name") {
		t.Error(got)
	}
	ok := 200
	say("a PDF", storage.URLAttempt{StatusCode: &ok, ContentType: "application/pdf"})
	if nothingSaved(nil) == "" {
		t.Error("no attempt at all needs a reason too")
	}
}
func TestBoundSeed(t *testing.T) {
	const old = "https://example.test/"
	const next = "https://www.example.test/new"
	if err := checkSeedMove(old, next, map[string]string{"render-plan": "p"}, seo.ProviderPolicyConfig{}, nil); err == nil || !strings.Contains(err.Error(), next) {
		t.Error(err)
	}
	if err := checkSeedMove(old, next, nil, seo.ProviderPolicyConfig{}, []seo.RouteIntent{{URL: next, Aliases: []string{old}}}); err == nil {
		t.Fatal("lost alias")
	}
	if err := checkSeedMove(old, next, nil, seo.ProviderPolicyConfig{PriorityURLs: []string{old}}, nil); err == nil {
		t.Fatal("lost policy")
	}
	if err := checkSeedMove(old, next, nil, seo.ProviderPolicyConfig{}, []seo.RouteIntent{{URL: next}}); err != nil {
		t.Fatal(err)
	}
}
func TestRuleListValidation(t *testing.T) {
	if err := validateIssueFilters(map[string]string{"rule": "missing_title,", "run": "1"}); err != nil {
		t.Error(err)
	}
	if err := run([]string{"crawl", "issues", "--rule", "a,b"}); err == nil || !strings.Contains(err.Error(), "--run") {
		t.Error(err)
	}
}
func TestNoPageDetails(t *testing.T) {
	for code, want := range map[int]string{200: "Content-Type", 302: "Location", 206: "206"} {
		if got := nothingSaved([]storage.URLAttempt{{StatusCode: &code}}); !strings.Contains(got, want) {
			t.Error(got)
		}
	}
}

func TestResumeMovedSite(t *testing.T) {
	for _, robots := range []bool{true, false} {
		cfg := seo.RuntimeConfig{SeedURL: "https://www.example.test/", OriginalSeedURL: "https://example.test/", RespectRobots: robots}
		if !matchesSavedSeed("example.test", cfg) || !matchesSavedSeed("www.example.test", cfg) || matchesSavedSeed("other.test", cfg) {
			t.Error(cfg)
		}
		cfg.SeedURL = "https://other.test/"
		if matchesSavedSeed("example.test", cfg) {
			t.Error(cfg)
		}
	}
}

func TestEmptyRateLimitedCrawl(t *testing.T) {
	for _, attempts := range [][]storage.URLAttempt{nil, {{ErrorType: "rate_limited"}}} {
		if got := noPagesReason(attempts, true, "rate_limited"); !strings.Contains(got, "longer wait") {
			t.Error(got)
		}
	}
}

func TestProgramName(t *testing.T) {
	old := os.Args[0]
	defer func() { os.Args[0] = old }()
	for name, want := range map[string]string{
		"site-lens": "site-lens", "./site-lens": "./site-lens", "/opt/my tools/site-lens": "'/opt/my tools/site-lens'", "/tmp/go-build/main.test": "site-lens",
	} {
		os.Args[0] = name
		if got := programName(); got != want {
			t.Error(name, got)
		}
	}
}

func TestMovedAuditKeepsItsLimit(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
		} else if r.Host == "other.test" || r.URL.Host == "other.test" {
			fmt.Fprint(w, "<html>Moved here</html>")
		} else {
			http.Redirect(w, r, "https://other.test/", 301)
		}
	})
	for command, want := range map[string]string{"audit": "site-lens audit --max-urls 15 https://other.test/", "crawl run": "site-lens crawl run https://other.test/"} {
		err := run(append([]string{"--db", "run.db"}, append(strings.Fields(command), "https://site.test/", "--max-urls", "15", "--delay", "0")...))
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Error(command, err)
		}
	}
}
