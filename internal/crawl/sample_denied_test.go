package crawl

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// A page that the site keeps to itself says nothing to the reader of a sample.
// It is asked for only when nothing else is left, so that it is still recorded.
func TestSampleReadsAllowedPagesFirst(t *testing.T) {
	const home = "https://example.test/"
	s := NewScheduler(seo.RuntimeConfig{SeedURL: home, RespectRobots: true, MaxURLs: 10, MaxDepth: 5}, nil)
	s.setAuxTransport(syntheticSite(t, map[string]string{home + "robots.txt": "200 User-agent: *\nDisallow: /search\n"}, map[string]int{}))
	s.queue.quota = 5
	s.queue.denied = s.robots.deniedNow
	if err := s.robots.authorize(context.Background(), home, false); err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{"search?q=a", "search?q=b", "about", "search?q=c", "shop"} {
		s.queue.Push(home+path, home+path, 1+i/4, 0)
	}
	var got []string
	for range 5 {
		got = append(got, strings.TrimPrefix(s.queue.popReady(nil).RawURL, home))
	}
	if want := "about shop search?q=a search?q=b search?q=c"; strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

// A pause of a second between pages is no news. A wait that somebody notices is.
func TestShortWaitsAreSilent(t *testing.T) {
	var said []string
	a := &activity{write: func(line string) { said = append(said, line) }}
	ctx := context.WithValue(context.Background(), activityKey{}, a)
	for _, d := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, time.Minute} {
		announceWait(ctx, d, 0, "Waiting between pages for")()
	}
	if len(said) != 2 || said[0] != "Waiting between pages for 3 seconds" {
		t.Errorf("%q", said)
	}
}
