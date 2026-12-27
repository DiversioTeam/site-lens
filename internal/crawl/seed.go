package crawl

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// SeedPartner permits a change of scheme to HTTPS and a single www prefix
// on a registered name. It never grants access to an arbitrary subdomain.
func SeedPartner(from, to *url.URL) bool {
	a, err := requestOrigin(from)
	if err != nil {
		return false
	}
	b, err := requestOrigin(to)
	if err != nil {
		return false
	}
	x, _ := url.Parse(a)
	y, _ := url.Parse(b)
	if x.Scheme != y.Scheme && (x.Scheme != "http" || x.Port() != "" || y.Port() != "") {
		return false
	}
	if x.Port() != y.Port() {
		return false
	}
	if x.Hostname() == y.Hostname() {
		return true
	}
	bare := strings.TrimPrefix(x.Hostname(), "www.")
	owner, err := publicsuffix.EffectiveTLDPlusOne(bare)
	return err == nil && owner == bare && bare == strings.TrimPrefix(y.Hostname(), "www.")
}

type lookupOrigin struct{}

// ResolveSeed returns the address that a public seed ends at after its
// redirects, or the seed itself when that cannot be told. People type
// "example.com" and the site lives at "www.example.com". A crawl belongs to one
// origin, so this has to be known before it starts.
//
// Every hop asks robots.txt first and may lead to public hosts only. A preview
// on this computer is never looked up.
func ResolveSeed(ctx context.Context, cfg seo.RuntimeConfig, seed string, base http.RoundTripper) string {
	cfg.SeedURL = seed
	look := NewScheduler(cfg, nil)
	if base != nil {
		look.setAuxTransport(base)
	}
	return look.LookupSeed(ctx, seed, base)
}

// LookupSeed follows only verified partners. For any other destination it
// returns the proposed address without making a request there.
func (look *Scheduler) LookupSeed(ctx context.Context, seed string, base http.RoundTripper) string {
	cfg := look.config
	u, err := url.Parse(seed)
	if err != nil || !cfg.FollowRedirects || loopbackHost(u.Hostname()) {
		return seed
	}
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = defaultRobotsFetchTimeout
	}
	look.policy.external = true
	defer func() { look.policy.external = cfg.CrawlExternal }()
	ctx = context.WithValue(ctx, lookupOrigin{}, u)
	fc := DefaultFetcherConfig()
	fc.Timeout = timeout
	fc.UserAgent = cfg.UserAgent
	fc.AcceptLanguage = cfg.AcceptLanguage
	f := NewFetcher(fc)
	transport := &policyTransport{s: look, base: boundedTransport(base), lookup: true}
	start := time.Now()
	result := f.fetchOnce(ctx, transport, seed, 1, nil, nil)
	// The transport recorded Retry-After for the responding host. Retry the
	// original chain as often as for any other page, within the same limits.
	tries := cfg.Retries + 1
	for try := 2; result.StatusCode == 429 || result.StatusCode >= 500 && result.StatusCode < 600; try++ {
		if cfg.Audit && result.rateLimited {
			tries = min(tries, 2)
		}
		target, err := url.Parse(result.FinalURL)
		if try > tries || err != nil {
			break
		}
		origin, err := requestOrigin(target)
		if err != nil || look.policy.available(origin) != nil {
			break
		}
		until := look.policy.retryAt[origin]
		if !until.Before(look.Deadline()) {
			break
		}
		if result.StatusCode == 429 {
			err = retryCountdown(ctx, until, try, tries)
		} else {
			err = waitWithNotice(ctx, time.Until(until), 0, "The site asked us to wait")
		}
		if err != nil {
			return seed
		}
		result = f.fetchOnce(ctx, transport, seed, try, result.Hops, nil)
	}
	result.ResponseTimeMs = int(time.Since(start).Milliseconds())
	// Some servers add www. over plain HTTP and only then return to HTTPS.
	// Ask the same name over HTTPS, as a browser user would end up there.
	if next, err := url.Parse(result.FinalURL); err == nil && u.Scheme == "https" && next.Scheme == "http" && (next.Port() == "" || next.Port() == "80") && next.Hostname() != u.Hostname() {
		next.Scheme, next.Host = "https", next.Hostname()
		if SeedPartner(u, next) {
			if r := f.fetchOnce(ctx, transport, next.String(), 1, nil, nil); r.StatusCode >= 200 && r.StatusCode < 300 && strings.HasPrefix(r.FinalURL, "https://") {
				result = r
			}
		}
	}
	// This was the first request for the page. Nobody has to ask again, unless
	// the last answer never came and the settings allow another try.
	lost := result.Status.IsNetworkError() && result.Status != seo.AttemptFileTooLarge
	answered := slices.ContainsFunc(result.Hops, func(h seo.ResponseHop) bool { return h.StatusCode > 0 })
	switch result.Status {
	case seo.AttemptOutOfScope, seo.AttemptBudgetExceeded, seo.AttemptFilteredOut:
	default:
		if cfg.RevalidateRunID == 0 && ctx.Err() == nil && (lost && cfg.Retries == 0 || !lost && answered) {
			look.seedResult = result
		}
	}
	if result.StatusCode == 0 || result.StatusCode == 429 || result.StatusCode >= 500 || result.Status == seo.AttemptRedirectLoop || result.Status == seo.AttemptRedirectLimit {
		return seed
	}
	return result.FinalURL
}

// plainHost spells the host the way the caller stores an accepted address: in
// lowercase and without the usual port.
func plainHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host, err := normalize.HTTPHost(u)
	if err != nil || host == u.Host {
		return raw
	}
	return strings.Replace(raw, "//"+u.Host, "//"+host, 1)
}

// BindSeed updates the origin after the caller accepts a redirect.
// Call before adding any URLs or starting workers.
func (s *Scheduler) BindSeed(cfg seo.RuntimeConfig) error {
	s.config = cfg
	s.queue.seed = cfg.SeedURL
	// Keep the original chain for a same-site redirect. When the crawl moves,
	// the final response is the first observation on the new site.
	if a := s.seedResult; a != nil {
		if cfg.RevalidateRunID != 0 {
			s.seedResult = nil
		} else if cfg.SeedURL == normalize.RedactURL(plainHost(a.FinalURL)) && a.RawURL != a.FinalURL {
			a.FinalURL = plainHost(a.FinalURL)
			final, _ := url.Parse(a.FinalURL)
			home, homeErr := requestOrigin(final)
			for _, h := range a.Hops[:len(a.Hops)-1] {
				next, _ := url.Parse(h.RequestURL)
				if origin, err := requestOrigin(next); err == nil && homeErr == nil && origin == home && h.StatusCode/100 == 3 {
					s.seedVia = append(s.seedVia, h.RequestURL)
				}
			}
			a.RawURL = a.FinalURL
			a.RedirectChain = nil
			last := a.Hops[len(a.Hops)-1]
			last.Sequence, last.Parent, last.Try = 1, 0, 1
			a.Hops = []seo.ResponseHop{last}
		} else if cfg.SeedURL != normalize.RedactURL(a.RawURL) {
			s.seedResult = nil
		}
	}
	s.policy.origin = ""
	if err := s.policy.checkURL(cfg.SeedURL, true); err != nil {
		return err
	}
	// A move changes permissions but never refunds spent requests.
	for origin := range s.robots.rules {
		if s.policy.checkURL(origin, false) != nil {
			delete(s.robots.rules, origin)
			delete(s.robots.last, origin)
		}
	}
	return nil
}
