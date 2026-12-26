package crawl

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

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

// LookupSeed runs before scheduling. Only this lookup may follow public
// redirects beyond the original site. Keep counters and robots observations.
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, seed, nil)
	if err != nil {
		return seed
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	if cfg.AcceptLanguage != "" {
		req.Header.Set("Accept-Language", cfg.AcceptLanguage)
	}
	client := http.Client{Transport: &policyTransport{s: look, base: boundedTransport(base), cookies: &redirectCookies{}, lookup: true, timeout: timeout}}
	resp, err := client.Do(req)
	if err != nil {
		return seed
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return seed
	}
	return resp.Request.URL.String()
}

// BindSeed updates the origin after the caller accepts a redirect.
// Call before adding any URLs or starting workers.
func (s *Scheduler) BindSeed(cfg seo.RuntimeConfig) error {
	s.config = cfg
	s.policy.origin = ""
	return s.policy.checkURL(cfg.SeedURL, true)
}
