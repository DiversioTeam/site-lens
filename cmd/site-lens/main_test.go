package main

import "testing"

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
