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
	u, err := url.Parse(seed)
	if err != nil || !cfg.FollowRedirects || loopbackHost(u.Hostname()) {
		return seed
	}
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = defaultRobotsFetchTimeout
	}
	look := NewScheduler(seo.RuntimeConfig{
		SeedURL: seed, CrawlExternal: true, RespectRobots: cfg.RespectRobots, UserAgent: cfg.UserAgent, MaxRequests: 40,
	}, nil)
	if base != nil {
		look.setAuxTransport(base)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, seed, nil)
	if err != nil {
		return seed
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	if cfg.AcceptLanguage != "" {
		req.Header.Set("Accept-Language", cfg.AcceptLanguage)
	}
	client := http.Client{Transport: look.PageTransport(base), Timeout: 2 * timeout}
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
