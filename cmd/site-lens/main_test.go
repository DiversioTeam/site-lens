package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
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
