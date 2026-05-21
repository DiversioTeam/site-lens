package crawl

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ────────────────────────────────────────────────────────────────
// Sitemap discovery in one picture
// ────────────────────────────────────────────────────────────────
//
// A sitemap is a site-provided list of URLs that should be considered as
// crawl seeds. It is input to the scheduler; it is not a separate crawl path.
//
//	Scheduler.AddSitemap("https://example.com/sitemap.xml")
//	  │
//	  ├─ GET sitemap XML
//	  │
//	  ├─ if <urlset>:       each <url><loc> becomes AddSeed(loc, 0)
//	  │
//	  └─ if <sitemapindex>: each <sitemap><loc> recursively loads another sitemap
//
// Why call AddSeed for every page URL?
//
//	AddSeed already owns the important scheduling invariants:
//	  - raw discovery counting
//	  - URL normalization
//	  - normalized dedupe
//	  - filter checks
//	  - queue insertion at depth 0
//
// Keeping sitemap discovery as a producer keeps crawler policy in one place.
// See docs/crawler-sitemaps.md for examples and verification commands.

const (
	// defaultSitemapFetchTimeout bounds one sitemap HTTP request.
	// Sitemaps are discovery inputs, not page fetches, so they should fail fast
	// and let the caller decide whether to continue with other seeds.
	defaultSitemapFetchTimeout = 15 * time.Second

	// defaultSitemapMaxSize matches the sitemap protocol's 50 MiB uncompressed
	// limit. We read one extra byte to detect oversize files without loading an
	// unbounded response into memory.
	defaultSitemapMaxSize = 50 * 1024 * 1024

	// defaultSitemapMaxDepth prevents broken sitemap indexes from recursing
	// forever. Real sitemap indexes are usually only one or two levels deep.
	defaultSitemapMaxDepth = 10
)

// errSitemapDepthExceeded is returned when nested sitemap indexes exceed the
// defensive recursion cap. It is a sentinel so tests and callers can use
// errors.Is instead of matching an error string.
var errSitemapDepthExceeded = errors.New("sitemap index depth exceeded")

// sitemapDocument is the small XML shape we need from both sitemap forms.
//
// encoding/xml matches by local element name, so these fields work for standard
// namespaced sitemaps such as:
//
//	<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">...</urlset>
//
// and for minimal test fixtures without an xmlns attribute.
type sitemapDocument struct {
	XMLName  xml.Name            `xml:""`
	URLs     []sitemapURLEntry   `xml:"url"`
	Sitemaps []sitemapIndexEntry `xml:"sitemap"`
}

// sitemapURLEntry is one crawlable URL inside a <urlset>.
// Other optional sitemap fields (lastmod/changefreq/priority) are intentionally
// ignored until they become scheduling inputs.
type sitemapURLEntry struct {
	Loc string `xml:"loc"`
}

// sitemapIndexEntry is one nested sitemap pointer inside a <sitemapindex>.
type sitemapIndexEntry struct {
	Loc string `xml:"loc"`
}

// AddSitemap fetches a sitemap or sitemap index and schedules every page URL it contains.
//
// Use this before starting the orchestrator when a caller wants sitemap URLs to
// join the initial crawl frontier:
//
//	scheduler := crawl.NewScheduler(runtimeCfg, filters)
//	_ = scheduler.AddSeed("https://example.com", 0)
//	_ = scheduler.AddSitemap("https://example.com/sitemap.xml")
//
// Page entries are added through AddSeed(loc, 0). That means sitemap URLs reuse
// the same normalization, dedupe, filtering, and queue behavior as manually
// supplied seeds. Sitemap indexes are followed recursively with loop detection.
func (s *Scheduler) AddSitemap(rawURL string) error {
	userAgent := strings.TrimSpace(s.config.UserAgent)
	if userAgent == "" {
		userAgent = defaultUserAgent
	}

	client := &http.Client{Timeout: defaultSitemapFetchTimeout}
	visited := make(map[string]bool)
	return s.addSitemap(rawURL, client, userAgent, visited, 0)
}

// addSitemap is the recursive worker for AddSitemap.
//
// The visited map belongs to one AddSitemap call. It prevents sitemap-index
// loops without creating global state across separate crawl runs.
func (s *Scheduler) addSitemap(rawURL string, client *http.Client, userAgent string, visited map[string]bool, depth int) error {
	sitemapURL, err := absoluteSitemapURL("", rawURL)
	if err != nil {
		return err
	}

	visitKey := sitemapVisitKey(sitemapURL)
	if visited[visitKey] {
		return nil
	}
	if depth > defaultSitemapMaxDepth {
		return fmt.Errorf("%w: %s", errSitemapDepthExceeded, sitemapURL)
	}
	visited[visitKey] = true

	doc, err := fetchSitemapDocument(client, userAgent, sitemapURL)
	if err != nil {
		return err
	}

	switch strings.ToLower(doc.XMLName.Local) {
	case "urlset":
		return s.addSitemapURLs(sitemapURL, doc.URLs)
	case "sitemapindex":
		return s.addNestedSitemaps(sitemapURL, client, userAgent, visited, depth, doc.Sitemaps)
	default:
		return fmt.Errorf("unsupported sitemap root <%s> at %s", doc.XMLName.Local, sitemapURL)
	}
}

// addSitemapURLs schedules every <url><loc> entry as a depth-0 seed.
//
// A blank <loc> is ignored. A malformed non-blank <loc> returns an error with
// the original value so operators can fix the sitemap source.
func (s *Scheduler) addSitemapURLs(baseURL string, entries []sitemapURLEntry) error {
	for _, entry := range entries {
		loc, err := absoluteSitemapURL(baseURL, entry.Loc)
		if err != nil {
			return fmt.Errorf("sitemap URL entry %q: %w", strings.TrimSpace(entry.Loc), err)
		}
		if loc == "" {
			continue
		}
		if err := s.AddSeed(loc, 0); err != nil {
			return fmt.Errorf("add sitemap seed %q: %w", loc, err)
		}
	}
	return nil
}

// addNestedSitemaps follows every <sitemap><loc> entry in a sitemap index.
//
// Nested sitemap URLs are not added to the crawl queue. They are XML manifests
// that produce page seeds, not pages that should be analyzed as site content.
func (s *Scheduler) addNestedSitemaps(baseURL string, client *http.Client, userAgent string, visited map[string]bool, depth int, entries []sitemapIndexEntry) error {
	for _, entry := range entries {
		loc, err := absoluteSitemapURL(baseURL, entry.Loc)
		if err != nil {
			return fmt.Errorf("nested sitemap entry %q: %w", strings.TrimSpace(entry.Loc), err)
		}
		if loc == "" {
			continue
		}
		if err := s.addSitemap(loc, client, userAgent, visited, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// fetchSitemapDocument performs the HTTP/XML boundary work for one sitemap.
//
// Unlike robots.txt, sitemap failures are returned to the caller. A sitemap is
// an explicit input source; if it cannot be fetched or parsed, the user should
// know rather than silently crawling fewer URLs than expected.
func fetchSitemapDocument(client *http.Client, userAgent, sitemapURL string) (*sitemapDocument, error) {
	req, err := http.NewRequest(http.MethodGet, sitemapURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build sitemap request %q: %w", sitemapURL, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/xml,text/xml,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch sitemap %q: %w", sitemapURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("fetch sitemap %q: HTTP %d", sitemapURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultSitemapMaxSize+1))
	if err != nil {
		return nil, fmt.Errorf("read sitemap %q: %w", sitemapURL, err)
	}
	if len(body) > defaultSitemapMaxSize {
		return nil, fmt.Errorf("read sitemap %q: exceeds max size %d bytes", sitemapURL, defaultSitemapMaxSize)
	}

	doc, err := parseSitemapDocument(body)
	if err != nil {
		return nil, fmt.Errorf("parse sitemap %q: %w", sitemapURL, err)
	}
	return doc, nil
}

// parseSitemapDocument parses XML and verifies that a root element exists.
// The caller decides whether the root is one of the supported sitemap shapes.
func parseSitemapDocument(body []byte) (*sitemapDocument, error) {
	var doc sitemapDocument
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if doc.XMLName.Local == "" {
		return nil, errors.New("missing XML root")
	}
	return &doc, nil
}

// absoluteSitemapURL validates and resolves a sitemap <loc> value.
//
// Sitemap <loc> values should be absolute URLs by spec, but resolving relative
// values against the containing sitemap makes local tests and imperfect real
// sites easier to handle without weakening downstream scheduler validation.
func absoluteSitemapURL(baseURL, loc string) (string, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return "", nil
	}

	u, err := url.Parse(loc)
	if err != nil {
		return "", err
	}
	if baseURL != "" && !u.IsAbs() {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", err
		}
		u = base.ResolveReference(u)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	u.Scheme = scheme
	if u.Host == "" {
		return "", errors.New("missing URL host")
	}

	return u.String(), nil
}

// sitemapVisitKey dedupes sitemap fetches without applying page-normalization rules.
//
// This is deliberately different from normalize.Normalize. Page normalization
// strips details like a leading "www." because it is a saved-page dedupe key.
// A sitemap URL is an HTTP resource to fetch, so https://www.example.com/x.xml
// and https://example.com/x.xml may legitimately be different files.
func sitemapVisitKey(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	return u.String()
}
