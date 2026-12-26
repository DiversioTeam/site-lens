package crawl

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLegacyRobotsPaths(t *testing.T) {
	s := NewScheduler(seo.RuntimeConfig{SeedURL: checkpointOrigin, RespectRobots: true}, nil)
	s.setAuxTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp := batchResponse(r, 200)
		resp.Header.Set("Content-Type", "text/plain; charset=windows-1252")
		resp.Body = io.NopCloser(strings.NewReader("User-agent: *\nDisallow: /caf\xe9/"))
		return resp, nil
	}))
	for _, path := range []string{"/caf%E9/", "/caf%C3%A9/"} {
		if err := s.robots.authorize(t.Context(), checkpointOrigin+path, false); !errors.Is(err, errRobotsDenied) {
			t.Error(path, err)
		}
	}
}
