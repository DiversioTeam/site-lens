package crawl

import (
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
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
//	  ├─ if <urlset>:       each <url><loc> becomes a scoped depth-0 seed
//	  │
//	  └─ if <sitemapindex>: each <sitemap><loc> recursively loads another sitemap
//
// Why share scheduling for every page URL?
//
//	schedule owns the important scheduling invariants:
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
		return "", errors.New("invalid sitemap URL")
	}
	normalize.PreserveEncodedPath(u)
	if baseURL != "" && !u.IsAbs() {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", err
		}
		normalize.PreserveEncodedPath(base)
		u = base.ResolveReference(u)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	u.RawQuery = normalize.EscapeQuery(u.RawQuery)
	u.Scheme = scheme
	if u.User != nil {
		return "", ErrOutOfScope
	}
	if u.Host == "" {
		return "", errors.New("missing URL host")
	}

	return u.String(), nil
}

// sitemapVisitKey dedupes sitemap fetches without applying page-normalization rules.
//
// A sitemap URL is an HTTP resource to fetch, so https://www.example.com/x.xml
// and https://example.com/x.xml may legitimately be different files.
func sitemapVisitKey(rawURL string) string {
	return discoveryIdentity(sitemapAddress(rawURL)) // A checkpoint keeps these keys.
}

func sitemapAddress(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if port := u.Port(); port != "" && port == map[string]string{"http": "80", "https": "443"}[u.Scheme] {
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
	}
	u.Fragment = ""
	return u.String()
}

const (
	maxRunMemberships = 250_000
	maxRunManifests   = 2_048
)

func (s *Scheduler) AddSitemap(rawURL string) error {
	return s.AddSitemapContext(context.Background(), rawURL)
}

// Keep the failed source in discovery even if another seed can be crawled.
func (s *Scheduler) AddSitemapContext(ctx context.Context, rawURL string) error {
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	if err := s.policy.checkURL(rawURL, true); err != nil {
		s.discovery.Partial = true
		if len(s.discovery.Manifests) < maxRunManifests {
			s.discovery.Manifests = append(s.discovery.Manifests, seo.Manifest{URL: normalize.RedactURL(rawURL), PartialReason: "scope"})
		}
		return err
	}
	return s.addSitemap(ctx, rawURL, s.manifestsSeen, 0)
}

func (s *Scheduler) addSitemap(ctx context.Context, rawURL string, visited map[string]bool, depth int) error {
	return s.loadManifest(ctx, manifestRef{url: rawURL}, visited, depth, false)
}

// MoveSitemap applies a verified seed move only to the original site.
// The resulting address still goes through normal sitemap checks.
func MoveSitemap(raw, original, settled string) string {
	if original == "" || original == settled {
		return raw
	}
	from, e1 := url.Parse(original)
	to, e2 := url.Parse(settled)
	u, e3 := url.Parse(raw)
	if e1 != nil || e2 != nil || e3 != nil || !SeedPartner(from, to) {
		return raw
	}
	origin, err := requestOrigin(u)
	old, _ := requestOrigin(from)
	if err != nil || origin != old {
		return raw
	}
	u.Scheme, u.Host = to.Scheme, to.Host
	return u.String()
}

// DiscoverSitemaps is optional. A bad declaration or missing child leaves
// evidence of the gap while other inputs remain available for the audit.
func (s *Scheduler) DiscoverSitemaps(ctx context.Context, seed string) error {
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	s.discovery.Declared = true
	if len(s.discovery.Manifests) >= maxRunManifests {
		s.discovery.Partial = true
		return nil
	}
	phase(ctx, "Reading sitemap addresses", 0)
	refs, err := s.RobotsSitemaps(ctx, seed)
	_, robotsURL, _, _ := robotsRequestParts(seed)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.discovery.Partial = true
		s.discovery.Manifests = append(s.discovery.Manifests, seo.Manifest{URL: robotsURL, Kind: "robots", PartialReason: "policy_unavailable"})
		return nil
	}
	site, _ := url.Parse(seed)
	siteHost, _ := normalize.HTTPHost(site)
	var foreign []string
	defer func() { s.otherSitemaps(foreign, robotsURL) }()
	for _, ref := range refs {
		if s.discovery.SampleLimit > 0 {
			break
		}
		if s.enoughSitemaps() {
			endSample(&s.discovery.Manifests[len(s.discovery.Manifests)-1])
			break
		}
		if len(s.discovery.Manifests) >= maxRunManifests {
			s.discovery.Partial = true
			break
		}
		abs, err := absoluteSitemapURL(robotsURL, ref)
		if err != nil || abs == "" {
			s.discovery.Partial = true
			s.discovery.Manifests = append(s.discovery.Manifests, seo.Manifest{Parent: robotsURL, Kind: "declaration", PartialReason: "invalid_location"})
			continue
		}
		abs = MoveSitemap(abs, s.config.OriginalSeedURL, s.config.SeedURL)
		written := ""
		if normalize.Secure(robotsURL, abs) != "" {
			written = abs
		}
		// Only rewrite declarations. Keep redirects and child requests under
		// the normal policy. Compare hosts without default ports.
		declared, _ := url.Parse(abs)
		if host, err := normalize.HTTPHost(declared); err == nil && host == siteHost {
			declared.Scheme, declared.Host = site.Scheme, site.Host
			abs = declared.String()
		}
		if otherOwner(site, declared) && s.policy.checkURL(abs, false) != nil {
			if u, err := normalize.Normalize(abs); err == nil {
				abs = u
			}
			if key := sitemapVisitKey(abs); !s.manifestsSeen[key] {
				s.manifestsSeen[key] = true
				foreign = append(foreign, abs)
			}
			continue
		}
		if err = s.loadManifest(ctx, manifestRef{url: abs, parent: robotsURL, written: written}, s.manifestsSeen, 0, true); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if (errors.Is(err, ErrRequestBudget) && !errors.Is(err, ErrOriginBudget)) || len(s.discovery.Manifests) >= maxRunManifests {
				break
			}
		}
	}
	return nil
}

// otherSitemaps records declarations that belong to somebody else. They leave a
// gap only if the site has no readable list of its own. Copied robots.txt files
// often name the sites of other clients.
func (s *Scheduler) otherSitemaps(foreign []string, robotsURL string) {
	own := slices.ContainsFunc(s.discovery.Manifests, func(m seo.Manifest) bool {
		return m.Parent == robotsURL && m.PartialReason != "scope" && m.HTTPStatus == http.StatusOK && m.Count > 0
	})
	for _, u := range foreign {
		reason := "other_site"
		if !own {
			reason, s.discovery.Partial = "scope", true
		}
		if len(s.discovery.Manifests) >= maxRunManifests {
			return
		}
		s.discovery.Manifests = append(s.discovery.Manifests, seo.Manifest{URL: normalize.RedactURL(u), Parent: robotsURL, PartialReason: reason})
	}
}

func otherOwner(site, other *url.URL) bool {
	a, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(site.Hostname()))
	if err != nil {
		return false
	}
	b, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(other.Hostname()))
	return err == nil && a != b
}

type manifestRef struct {
	locationErrors       []string
	url, parent, lastmod string
	written              string // the old HTTP address, if the file names one
}

// endSample records why reading stopped, unless the file already had a fault.
func endSample(m *seo.Manifest) { m.PartialReason = cmp.Or(m.PartialReason, "sample_limit") }

// enoughSitemaps ends discovery for a small audit. Each file costs a request.
func (s *Scheduler) enoughSitemaps() bool {
	if !s.config.Audit || s.config.MaxURLs <= 0 || len(s.discovery.Manifests) < 20 || s.discovery.SampleLimit > 0 {
		return s.discovery.SampleLimit > 0
	}
	distinct := map[string]bool{}
	for _, m := range s.discovery.Memberships {
		distinct[m.Page()] = true
	}
	if len(distinct) < 5*s.config.MaxURLs {
		return false
	}
	s.discovery.SampleLimit, s.discovery.Partial = s.sampleEntries, true
	return true
}

var errWebPage = errors.New("a web page, not a sitemap")

var errSampleLimit = errors.New("sitemap sample complete")

func (s *Scheduler) loadManifest(ctx context.Context, ref manifestRef, visited map[string]bool, depth int, optional bool) error {
	key := sitemapVisitKey(ref.url)
	if visited[key] {
		return nil
	}
	visited[key] = true
	d := &s.discovery
	if len(d.Manifests) >= maxRunManifests {
		d.Partial = true
		return errors.New("manifest count limit reached")
	}
	phase(ctx, fmt.Sprintf("Reading sitemaps, file %d", len(d.Manifests)+1), 0)
	id := len(d.Manifests)
	d.Manifests = append(d.Manifests, seo.Manifest{LocationErrors: ref.locationErrors, URL: normalize.RedactURL(sitemapAddress(ref.url)), WrittenURL: normalize.RedactURL(ref.written), Parent: normalize.RedactURL(ref.parent), Lastmod: ref.lastmod, InvalidLastmod: !validLastmod(ref.lastmod, "sitemapindex")})
	manifest := &d.Manifests[id]
	fail := func(reason string, err error) error {
		d.Partial = true
		d.Manifests[id].PartialReason = reason
		return fmt.Errorf("manifest %s (%s): %w", d.Manifests[id].URL, reason, err)
	}
	if depth > defaultSitemapMaxDepth {
		return fail("depth", errSitemapDepthExceeded)
	}
	if err := s.policy.checkURL(ref.url, false); err != nil {
		if u, e := normalize.Normalize(ref.url); e == nil {
			s.skip(u, "scope")
		}
		_ = fail("scope", err)
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref.url, nil)
	if err != nil {
		return fail("invalid_location", errors.New("invalid sitemap location"))
	}
	req.Header.Set("User-Agent", s.robots.defaultUserAgent())
	req.Header.Set("Accept", "application/xml,text/xml,application/rss+xml,application/atom+xml,application/gzip,*/*;q=0.8")
	resp, err := s.aux.Do(req)
	if err != nil {
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return fail("fetch_failed", err)
	}
	manifest.HTTPStatus = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return fail("http_error", fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	base := resp.Request.URL.String()
	manifest.FinalURL = normalize.RedactURL(base)
	visited[sitemapVisitKey(base)] = true
	// Defer recursion until the entire parent document has been validated and
	// closed. Go's transport may already have decoded Content-Encoding: gzip.
	children, err := s.readManifest(ctx, id, base, resp.Body)
	resp.Body.Close()
	if err != nil {
		if errors.Is(err, errSampleLimit) {
			d.Partial = true
			endSample(&d.Manifests[id])
			return nil
		}
		if errors.Is(err, errWebPage) {
			return fail("web_page", err)
		}
		return fail("invalid_or_incomplete", err)
	}
	for _, child := range children {
		if d.SampleLimit > 0 {
			break
		}
		if s.enoughSitemaps() {
			endSample(&d.Manifests[id])
			break
		}
		if err := s.loadManifest(ctx, child, visited, depth+1, optional); err != nil {
			if !optional || ctx.Err() != nil || (errors.Is(err, ErrRequestBudget) && !errors.Is(err, ErrOriginBudget)) || len(d.Manifests) >= maxRunManifests {
				return err
			}
		}
	}
	return nil
}

func (s *Scheduler) readManifest(ctx context.Context, id int, base string, body io.Reader) ([]manifestRef, error) {
	br := bufio.NewReader(body)
	var reader io.Reader = br
	if sig, _ := br.Peek(2); len(sig) == 2 && sig[0] == 0x1f && sig[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		// A raw .gz file consumes the compressed transfer read by the shared
		// transport and the expanded XML, bounding both kinds of work.
		reader = &expandedBody{reader: gz, policy: s.policy}
	}
	text := bufio.NewReader(reader)
	start, _ := text.Peek(256)
	if head := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(start), "\ufeff"))); strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") {
		return nil, errWebPage
	}
	reader = text
	d := &s.discovery
	m := &d.Manifests[id]
	var children []manifestRef
	err := streamManifest(ctx, reader, m, func(entry xmlEntry) error {
		if s.config.Audit && m.Kind != "sitemapindex" {

			if s.sampleEntries >= max(1000, 20*min(s.config.MaxURLs, maxRunMemberships)) {
				d.SampleLimit = s.sampleEntries
				return errSampleLimit
			}
			s.sampleEntries++
		}
		raw := entry.address(m.Kind)
		loc, err := absoluteSitemapURL(base, raw)
		if err != nil || loc == "" || len(loc) > 8192 || entry.ambiguous {
			d.Partial = true
			m.PartialReason = "invalid_location"
			return nil
		}
		var warnings []string
		if m.Kind == "sitemapindex" || m.Kind == "urlset" {
			raw = strings.TrimSpace(raw)
			if u, err := url.Parse(raw); err == nil && !u.IsAbs() {
				warnings = append(warnings, "relative_location")
			}
			if strings.Contains(raw, " ") {
				warnings = append(warnings, "space_in_location")
			}
			if utf8.RuneCountInString(raw) >= 2048 {
				warnings = append(warnings, "location_too_long")
			}
		}
		modified := entry.modified(m.Kind)
		// An old HTTP entry is read at its HTTPS address. The entry stays as written.
		read := loc
		if secure := normalize.Secure(base, loc); secure != "" && !s.config.CrawlExternal {
			read = secure
		}
		if m.Kind == "sitemapindex" {
			child := manifestRef{url: read, parent: base, lastmod: modified, locationErrors: warnings}
			if read != loc {
				child.written = loc
			}
			children = append(children, child)
			return nil
		}
		if len(d.Memberships) >= maxRunMemberships {
			return errors.New("run membership limit reached")
		}
		key, err := normalize.Normalize(loc)
		if err != nil {
			return errors.New("invalid sitemap URL")
		}
		member := seo.Membership{HasImages: entry.hasImages, LocationErrors: warnings, URL: key, Manifest: id, Position: m.Count, Lastmod: modified, InvalidLastmod: !validLastmod(modified, m.Kind)}
		if read != loc {
			if member.ReadURL, err = normalize.Normalize(read); err != nil {
				return errors.New("invalid sitemap URL")
			}
		}
		for _, alt := range entry.Links {
			if !strings.EqualFold(alt.Rel, "alternate") || alt.Lang == "" || alt.Href == "" {
				continue
			}
			href, err := absoluteSitemapURL(base, alt.Href)
			if err != nil || len(href) > 8192 {
				m.PartialReason = "invalid_alternate"
				d.Partial = true
				continue
			}
			ref := seo.HreflangReference{Lang: alt.Lang, URL: normalize.RedactURL(href)}
			raw, parseErr := url.Parse(alt.Href)
			switch {
			case parseErr != nil || strings.ContainsAny(alt.Href, "# \r\n\t"):
				ref.Error = "invalid_target"
			case !raw.IsAbs():
				ref.Error = "relative_target"
			}
			member.Alternates = append(member.Alternates, ref)
		}
		d.Memberships = append(d.Memberships, member)
		if err := s.schedule(read, 0, false, true); err != nil {
			return err
		}
		return nil
	})
	return children, err
}

type expandedBody struct {
	reader io.Reader
	policy *requestPolicy
}

func (r *expandedBody) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.policy.mu.Lock()
	defer r.policy.mu.Unlock()
	if int64(n) > r.policy.remainingBytes {
		r.policy.remainingBytes = 0
		return 0, fmt.Errorf("%w: expanded sitemap bytes", ErrRequestBudget)
	}
	r.policy.remainingBytes -= int64(n)
	return n, err
}

// DiscoveryStep runs before page admission, with no concurrent producers.
// On interruption replay discovery from the original seeds. Keep all network
// charges, pacing and retry times, including those from partial downloads.
func (s *Scheduler) DiscoveryStep(ctx context.Context, load func() error) error {
	before := s.ResumeState()
	original := s.discovery
	err := load()
	if context.Cause(ctx) == ErrInterrupt {
		s.sampleEntries = 0
		clear(s.manifestsSeen)
		clear(s.skipped)
		clear(s.discovered)
		clear(s.seen)
		s.discovery = original
		s.RestoreState(before)
		return ErrInterrupt
	}
	return err
}
