package main

import (
	"reflect"
	"strings"
	"testing"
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
		"missing_h1":    2,
		"missing_title": 1,
		"zero_count":    0,
	})
	want := []string{"missing_h1", "missing_title"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortedIssueCodes = %#v, want %#v", got, want)
	}
}
