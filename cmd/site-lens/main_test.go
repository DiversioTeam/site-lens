package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestEnsureHTTPURLAddsDefaultScheme(t *testing.T) {
	got, parsed, err := ensureHTTPURL("example.com/path")
	if err != nil {
		t.Fatalf("ensureHTTPURL: %v", err)
	}
	if got != "https://example.com/path" {
		t.Fatalf("URL = %q, want https://example.com/path", got)
	}
	if parsed.Host != "example.com" {
		t.Fatalf("Host = %q, want example.com", parsed.Host)
	}
}

func TestEnsureHTTPURLAcceptsSchemeRelativeURL(t *testing.T) {
	got, parsed, err := ensureHTTPURL("//Example.com/sitemap.xml")
	if err != nil {
		t.Fatalf("ensureHTTPURL: %v", err)
	}
	if got != "https://example.com/sitemap.xml" {
		t.Fatalf("URL = %q, want https://example.com/sitemap.xml", got)
	}
	if parsed.Host != "example.com" {
		t.Fatalf("Host = %q, want example.com", parsed.Host)
	}
}

func TestEnsureHTTPURLPreservesRequestTarget(t *testing.T) {
	for input, want := range map[string]string{
		"https://bücher.example:443/café/a%2fb?b=3&token=test&b=1": "https://xn--bcher-kva.example/caf%C3%A9/a%2fb?b=3&token=test&b=1",
		"http://[::1]:8081/a%2Fb/":                                 "http://[::1]:8081/a%2Fb/",
		"https://bücher.example:8443/":                             "https://xn--bcher-kva.example:8443/",
	} {
		got, parsed, err := ensureHTTPURL(input)
		if err != nil || got != want || parsed.String() != want {
			t.Fatalf("ensureHTTPURL(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
}

func TestEnsureHTTPURLRejectsUnsupportedScheme(t *testing.T) {
	if _, _, err := ensureHTTPURL("ftp://example.com/sitemap.xml"); err == nil {
		t.Fatal("ensureHTTPURL returned nil error for unsupported scheme")
	}
}

func TestParseFlagsAccumulatesRepeatedSitemapFlags(t *testing.T) {
	flags, positional := parseFlags([]string{
		"crawl", "run",
		"--sitemap", "https://example.com/a.xml",
		"--sitemap=https://example.com/b.xml",
		"https://example.com",
	})

	if got := flags[sitemapFlagName]; got != "https://example.com/a.xml,https://example.com/b.xml" {
		t.Fatalf("sitemap flag = %q, want comma-joined repeated values", got)
	}
	if len(positional) != 3 {
		t.Fatalf("positional = %v, want crawl/run/url", positional)
	}
}

func TestSitemapURLsFromFlagsParsesCommaSeparatedURLs(t *testing.T) {
	got, err := sitemapURLsFromFlags(map[string]string{
		sitemapFlagName: "example.com/sitemap.xml, https://cdn.example.com/sitemap.xml",
	})
	if err != nil {
		t.Fatalf("sitemapURLsFromFlags: %v", err)
	}

	want := []string{
		"https://example.com/sitemap.xml",
		"https://cdn.example.com/sitemap.xml",
	}
	if len(got) != len(want) {
		t.Fatalf("len(got) = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSitemapURLsFromFlagsDedupesURLs(t *testing.T) {
	got, err := sitemapURLsFromFlags(map[string]string{
		sitemapFlagName: "example.com/sitemap.xml,https://example.com/sitemap.xml",
	})
	if err != nil {
		t.Fatalf("sitemapURLsFromFlags: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1 (%v)", len(got), got)
	}
}

func TestSitemapURLsFromFlagsRequiresValue(t *testing.T) {
	if _, err := sitemapURLsFromFlags(map[string]string{sitemapFlagName: flagValueTrue}); err == nil {
		t.Fatal("sitemapURLsFromFlags returned nil error for missing value")
	}
}

func TestCmdCrawlIssuesRequiresRunFlagBeforeOpeningDB(t *testing.T) {
	err := cmdCrawl([]string{"issues"}, nil)
	if err == nil || !strings.Contains(err.Error(), "--run <id>") {
		t.Fatalf("cmdCrawl issues error = %v, want --run requirement", err)
	}
}

func TestCmdCrawlRulesRejectsUnknownRule(t *testing.T) {
	err := cmdCrawl([]string{"rules", "--rule", "not_a_rule"}, nil)
	if err == nil || !strings.Contains(err.Error(), "unknown issue rule") {
		t.Fatalf("cmdCrawl rules error = %v, want unknown rule", err)
	}
}

func TestIssueRunOptionsFromFlags(t *testing.T) {
	options, err := issueRunOptionsFromFlags(map[string]string{
		"rule": "missing_h1, multiple_h1",
		"url":  "Example.com/About#section",
	})
	if err != nil {
		t.Fatalf("issueRunOptionsFromFlags: %v", err)
	}
	wantRules := []string{extract.IssueCodeMissingH1, extract.IssueCodeMultipleH1}
	if !reflect.DeepEqual(options.RuleCodes, wantRules) {
		t.Fatalf("RuleCodes = %#v, want %#v", options.RuleCodes, wantRules)
	}
	if !reflect.DeepEqual(options.PageURLs, []string{"https://example.com/About"}) {
		t.Fatalf("PageURLs = %#v, want normalized URL", options.PageURLs)
	}

	_, err = issueRunOptionsFromFlags(map[string]string{"rule": flagValueTrue})
	if err == nil || !strings.Contains(err.Error(), "--rule requires") {
		t.Fatalf("missing rule value error = %v", err)
	}

	_, err = issueRunOptionsFromFlags(map[string]string{"url": flagValueTrue})
	if err == nil || !strings.Contains(err.Error(), "--url requires") {
		t.Fatalf("missing url value error = %v", err)
	}
}

func TestRequiredRunID(t *testing.T) {
	runID, err := requiredRunID("crawl issues", map[string]string{"run": "42"})
	if err != nil {
		t.Fatalf("requiredRunID: %v", err)
	}
	if runID != 42 {
		t.Fatalf("runID = %d, want 42", runID)
	}

	_, err = requiredRunID("crawl issues", map[string]string{"run": flagValueTrue})
	if err == nil || !strings.Contains(err.Error(), "--run <id>") {
		t.Fatalf("requiredRunID missing-value error = %v", err)
	}

	_, err = requiredRunID("crawl issues", map[string]string{"run": "0"})
	if err == nil || !strings.Contains(err.Error(), "invalid run id") {
		t.Fatalf("requiredRunID invalid-value error = %v", err)
	}
}

func TestSortedIssueCodes(t *testing.T) {
	got := sortedIssueCodes(map[string]int{
		extract.IssueCodeMissingH1:    2,
		extract.IssueCodeMissingTitle: 1,
		"zero_count":                  0,
	})
	want := []string{extract.IssueCodeMissingH1, extract.IssueCodeMissingTitle}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortedIssueCodes = %#v, want %#v", got, want)
	}
}

func TestBuildVersionFallbacks(t *testing.T) {
	info := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}}}
	read := func() (*debug.BuildInfo, bool) { return info, info != nil }
	if got := buildVersion("dev", read); got != "abc123" {
		t.Fatal(got)
	}
	info.Main.Version = "v1.0.0"
	if got := buildVersion("dev", read); got != "v1.0.0" {
		t.Fatal(got)
	}
	if got := buildVersion("2.0", read); got != "2.0" {
		t.Fatal(got)
	}
	info = nil
	if got := buildVersion("dev", read); got != "dev" {
		t.Fatal(got)
	}
}

func TestVersionCommand(t *testing.T) {
	if err := run([]string{"version"}); err != nil {
		t.Fatalf("run version: %v", err)
	}
	if err := run([]string{"--version"}); err != nil {
		t.Fatalf("run --version: %v", err)
	}
	if err := run([]string{"-v"}); err != nil {
		t.Fatalf("run -v: %v", err)
	}
}

func TestGlobalFlagsRejectAmbiguousPaths(t *testing.T) {
	for _, args := range [][]string{
		{"--db", "one", "check", "--db", "two"},
		{"check", "--config="},
		{"crawl", "run", "https://example.org", "--config", "--depth", "1"},
		{"check", "--db"},
	} {
		if _, _, err := extractGlobalFlags(args); err == nil {
			t.Errorf("invalid flag list accepted: %v", args)
		}
	}
}

func TestFailedReportRegistrationSurfacesError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.CreateProject("demo", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.CreateSite(p.ID, "https://example.org/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := db.CreateRun(s.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetRunState(r.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertPages([]storage.SavedPage{{RunID: r.ID, RawURL: s.BaseURL, NormalizedURL: s.BaseURL, ContentType: "text/html", StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Conn().Exec(`CREATE TRIGGER fail_package BEFORE INSERT ON report_packages BEGIN SELECT RAISE(ABORT,'registration fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	err = run([]string{"--db", path, "report", "generate", "--run", "1", "--out", filepath.Join(dir, "private")})
	if err == nil || !strings.Contains(err.Error(), "registration fixture") {
		t.Fatalf("expected package registration failure, got %v", err)
	}
}

func TestUnknownFilters(t *testing.T) {
	for _, tt := range []struct{ args, nearest, other string }{
		{"query --run 1 --severity warnng", "warning", "info"},
		{"query --run 1 --category Accesibility", "Accessibility", "SEO"},
		{"query --run 1 --issue missing_titl", "missing_title", "missing_h1"},
		{"crawl rules --rule missing_titl", "missing_title", "missing_h1"},
		{"crawl issues --run 1 --rule missing_h1,missing_titl", "missing_title", "missing_h1"},
	} {
		path := filepath.Join(t.TempDir(), "run.db")
		db, err := storage.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		db.Close()
		err = run(append([]string{"--db", path}, strings.Fields(tt.args)...))
		if err == nil || !strings.Contains(err.Error(), "Did you mean "+tt.nearest+"?") || !strings.Contains(err.Error(), tt.other) {
			t.Errorf("%s: %v", tt.args, err)
		}
	}
}
func TestHelpAndDirtyBuild(t *testing.T) {
	for _, args := range [][]string{{"help", "help"}, {"-h", "--help"}} {
		if err := run(args); err != nil {
			t.Error(err)
		}
	}
	if got := buildVersion("dev", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}, {Key: "vcs.modified", Value: "true"}}}, true
	}); got != "abc+dirty" {
		t.Error(got)
	}
}
func TestListNeverCreatesDatabase(t *testing.T) {
	for _, args := range [][]string{{"project", "list"}, {"crawl", "list"}, {"crawl", "status", "--run", "1"}, {"crawl", "list", "--project", "one"}} {
		path := filepath.Join(t.TempDir(), "absent.db")
		err := run(append([]string{"--db", path}, args...))
		if wanted := args[1] == "list" && len(args) == 2; (err == nil) != wanted {
			t.Error(args, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Error(args, err)
		}
	}
}

func TestMissingValuesDoNotCreateProjects(t *testing.T) {
	for _, args := range [][]string{
		{"project", "init", "--slug", "--name", "Test"},
		{"project", "init", "--slug", "safe", "--url"},
		{"project", "init", "--slug", "../bad"},
		{"project", "init", "--slug", "safe", "--bogus", "1"},
		{"project", "init", "--slug", "safe", "--url", "file:///bad"},
		{"project", "list", "--bogus"},
		{"crawl", "list", "--project"},
		{"crawl", "status", "--run", "1", "--bogus"},
		{"analytics", "summary", "--site", "1", "--format"},
	} {
		path := filepath.Join(t.TempDir(), "test.db")
		err := run(append([]string{"--db", path}, args...))
		if err == nil || (!strings.Contains(err.Error(), "--") && !strings.Contains(err.Error(), "slug") && !strings.Contains(err.Error(), "URL")) {
			t.Errorf("%v: %v", args, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%v opened a database", args)
		}
	}
	if _, _, err := extractGlobalFlags([]string{"--db", "crawl", "run", "http://127.0.0.1:1"}); err == nil {
		t.Error("lost crawl subcommand")
	}
}
