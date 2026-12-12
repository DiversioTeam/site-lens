package crawl

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Neither fuzz target can fetch a URL. Keep input and per-iteration work
// small enough to run the same seeds in ordinary offline test runs.
func FuzzXMLManifest(f *testing.F) {
	f.Add([]byte("<urlset><url><loc>/one</loc></url></urlset>"))
	f.Add([]byte("<sitemapindex><sitemap><loc>/nested.xml</loc></sitemap></sitemapindex>"))
	f.Add([]byte("<rss><channel><item><link>/post</link></item></channel></rss>"))
	f.Add([]byte("<feed><entry><link rel=\"alternate\" href=\"/post\"/></entry></feed>"))
	f.Add([]byte("<urlset><url>"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		var m seo.Manifest
		count := 0
		err := streamManifest(context.Background(), bytes.NewReader(data), &m, func(entry xmlEntry) error {
			count++
			return nil
		})
		if err == nil && (m.Kind == "" || m.Count != count || count > maxManifestEntries) {
			t.Fatal("undocumented manifest or mismatched member count")
		}
	})
}

func FuzzRobotsPolicy(f *testing.F) {
	f.Add("User-agent: *\nDisallow: /docs\nAllow: /docs/public", "/docs/public")
	f.Add("User-agent: SiteLens\rDisallow: /café", "/caf%C3%A9")
	f.Add("User-agent: *\nDisallow: /*.pdf$", "/guide.pdf?lang=en")
	f.Fuzz(func(t *testing.T, body, target string) {
		if len(body) > 8192 || len(target) > 1024 {
			t.Skip()
		}
		rules := parseRobotsTxt([]byte(body), time.Unix(0, 0))
		allowed, match := rules.decision(target, "SiteLens")
		again, rule := rules.decision(target, "sitelens")
		if allowed != again || match != rule {
			t.Fatal("inconsistent product token match")
		}
		if !rules.isAllowed("/robots.txt", "SiteLens") {
			t.Fatal("policy lookup cannot deny itself")
		}
	})
}
