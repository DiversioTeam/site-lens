package crawl

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuerySpaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Location", "/find?q=red shoes")
			w.WriteHeader(301)
			return
		}
		if r.URL.RawQuery != "q=red%20shoes" {
			t.Error(r.URL)
		}
	}))
	defer srv.Close()
	if a := NewFetcher(FetcherConfig{}).Fetch(t.Context(), srv.URL); a.StatusCode != 200 {
		t.Error(a)
	}
	if loc, err := absoluteSitemapURL(srv.URL, "/find?q=blue shoes"); err != nil || loc != srv.URL+"/find?q=blue%20shoes" {
		t.Error(loc, err)
	}
}
