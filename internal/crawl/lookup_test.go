package crawl

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLookupSpacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := seo.RuntimeConfig{SeedURL: checkpointOrigin + "/", FollowRedirects: true, Delay: 2}
		s := NewScheduler(cfg, nil)
		var times []time.Time
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			times = append(times, time.Now())
			resp := batchResponse(r, 200)
			if len(times) == 1 {
				resp.StatusCode = 301
				resp.Header.Set("Location", "/home")
			}
			return resp, nil
		})
		s.LookupSeed(t.Context(), cfg.SeedURL, rt)
		if err := s.BindSeed(cfg); err != nil {
			t.Fatal(err)
		}
		f := NewFetcher(FetcherConfig{})
		f.client.Transport = s.PageTransport(rt)
		f.Fetch(t.Context(), checkpointOrigin+"/other")
		if len(times) != 3 || times[1].Sub(times[0]) < 2*time.Second || times[2].Sub(times[1]) < 2*time.Second {
			t.Fatal(times)
		}
	})
}
