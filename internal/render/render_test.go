package render

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestPlanAndSelection(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plan.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		"{}", `{"version":2,"path_prefixes":["/"]}`, `{"version":1,"path_prefixes":["/"]}{}`,
		`{"version":1,"path_prefixes":["//outside.example"]}`, `{"version":1,"path_prefixes":["/"],"data_prefixes":["?secret"]}`,
		`{"version":1,"path_prefixes":["/"],"worker":"other.mjs"}`, `{"version":1,"path_prefixes":["/"],"locale":"en"}`,
		`{"version":1,"path_prefixes":["/"],"ready_selector":"body > a"}`, `{"version":1,"path_prefixes":["/"],"max_pages":21}`,
		`{"version":1,"path_prefixes":["/"],"max_bytes":33554433}`, `{"version":1,"path_prefixes":["/"],"max_resources":101}`,
		`{"version":1,"path_prefixes":["/"],"timeout_ms":500,"settle_ms":500}`, strings.Repeat(" ", 65537),
	} {
		write(raw)
		if _, err := LoadPlan(file, "fr-CA"); err == nil {
			t.Errorf("accepted invalid plan %.100q", raw)
		}
	}
	write(`{"version":1,"path_prefixes":["/café/a%2fb","/catalog/"],"ready_selector":"#ready","max_resources":0}`)
	p, err := LoadPlan(file, "en;q=0,fr-CA;q=0.9")
	if err != nil || p.Locale != "fr-CA" || p.MaxResources != 0 || p.MaxPages != 3 || p.Width != 1280 {
		t.Fatalf("unexpected plan %#v: %v", p, err)
	}
	for path, want := range map[string]bool{"/caf%C3%A9/a%2Fb": true, "/café/a%2fb/other": true, "/café/a/b": false, "/catalogue": false, "/catalog/item": true, "/catalog": true, "/": false} {
		u, err := url.Parse("https://example.org" + path)
		if err != nil || selected(u, p.Prefixes) != want {
			t.Errorf("prefix selection for %q, want %t", path, want)
		}
	}
	cfg := seo.RuntimeConfig{Render: p}
	if _, err := New(crawl.NewScheduler(cfg, nil), cfg, ""); err == nil {
		t.Fatal("accepted disabled robots")
	}
	cfg.RespectRobots = true
	if _, err := New(crawl.NewScheduler(cfg, nil), cfg, "browser.sh"); err == nil {
		t.Fatal("accepted arbitrary executable")
	}
	r, err := New(crawl.NewScheduler(cfg, nil), cfg, filepath.Join(t.TempDir(), "missing.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		row := r.Observe(t.Context(), &crawl.FetchResult{FinalURL: fmt.Sprintf("https://example.org/catalog/%d", i)}, seo.PageExtraction{})
		if i == 3 && row != nil || i < 3 && (row == nil || row.Reason != "worker_unavailable" || row.Status != "unknown" || row.After != nil) {
			t.Fatalf("page %d, unexpected row %+v", i, row)
		}
	}
}

func TestCompareContentMinimized(t *testing.T) {
	read := func(markup string) seo.RenderSignals {
		t.Helper()
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), "https://example.org/", []byte(markup))
		if err != nil {
			t.Fatal(err)
		}
		return signals(doc, []byte(markup))
	}
	raw := read(`<title>Confidential title</title><main>Short</main>`)
	gain := read(`<title>Confidential title</title><main>Longer message <a href="/learn">Additional reading</a><video poster="private.jpg"></video></main>`)
	o := seo.RenderObservation{Before: raw, After: &gain}
	compare(&o)
	if o.Status != "observed" || o.Reason != "enhanced" || !slices.Equal(o.Changes, []string{"main_text", "links", "media"}) || gain.MediaCount != 1 {
		t.Fatalf("unexpected diff: %+v", o)
	}
	if b, err := json.Marshal(o); err != nil || bytes.Contains(b, []byte("Confidential")) || bytes.Contains(b, []byte("private.jpg")) || bytes.Contains(b, []byte("/learn")) {
		t.Fatal("raw data leaked into diff")
	}
	for _, diagnostic := range []string{"consent_overlay", "hydration_error", "dependency_unavailable", "script_error", "navigation_blocked", "resource_limit"} {
		partial := seo.RenderObservation{Before: raw, After: &gain, Diagnostics: []string{diagnostic}}
		compare(&partial)
		if partial.Status != "unknown" || partial.Reason != diagnostic {
			t.Errorf("unsound verdict %+v", partial)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBrokerDeniesBeforeSendingAndBoundsResponses(t *testing.T) {
	const site = "https://example.org"
	start := startMessage{URL: site + "/article"}
	r := Runner{plan: seo.RenderPlan{MaxBytes: 4, DataPrefixes: []string{"/public"}}, language: "fr-CA"}
	calls := 0
	r.transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.Header.Get("Accept-Language") != "fr-CA" || len(req.Header) != 1 {
			t.Fatal("unexpected request headers")
		}
		h := http.Header{"Content-Type": {"text/javascript"}, "X-Content-Type-Options": {"nosniff"}, "Set-Cookie": {"private"}}
		length := int64(4)
		status := 200
		switch req.URL.Path {
		case "/download":
			h.Set("Content-Disposition", "ATTACHMENT; filename=private")
		case "/redirect":
			status = 302
			h.Set("Location", site+"/private")
		case "/unknown":
			length = -1
		case "/large":
			length = 5000
		}
		return &http.Response{Header: h, StatusCode: status, ContentLength: length, Body: io.NopCloser(strings.NewReader("data"))}, nil
	})
	send := func(target, kind string, row *seo.RenderObservation) assetReply {
		return r.asset(t.Context(), workerMessage{URL: target, Resource: kind}, start, row)
	}
	for target, kind := range map[string]string{
		site + "/private": "fetch", site + "/publicity": "xhr", "http://example.org/": "image",
		site + ":444/app.js": "script", "https://example.org.other/app": "script", "https://user:pass@example.org/": "script",
		site + "/file?api_key=secret": "script", site + "/run": "document", site + "/a#b": "script",
	} {
		o := seo.RenderObservation{}
		if send(target, kind, &o).Allowed || o.Blocked != 1 || calls != 0 {
			t.Fatalf("unexpected request for %s", target)
		}
	}
	for _, path := range []string{"/redirect", "/download", "/unknown", "/large"} {
		o := seo.RenderObservation{}
		reply := send(site+path, "script", &o)
		if reply.Allowed || len(reply.Body) > 0 || o.ResourceBytes > 4 || o.Failed+o.Blocked != 1 {
			t.Errorf("unsafe response %s: %+v", path, reply)
		}
	}
	o := seo.RenderObservation{}
	reply := send(site+":443/public/a", "xhr", &o)
	if !reply.Allowed || !reply.NoSniff || string(reply.Body) != "data" || o.ResourceBytes != 4 {
		t.Fatalf("allowed response %+v", reply)
	}
	if next := send(site+"/asset", "image", &o); next.Allowed || !next.Limited || calls != 5 {
		t.Fatal("did not stop on byte limit")
	}
}

func TestBrokerAppliesFiltersAndRobots(t *testing.T) {
	var documents, robots atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			robots.Add(1)
			fmt.Fprintln(w, "User-agent: *\nDisallow: /denied.js")
			return
		}
		documents.Add(1)
		fmt.Fprintln(w, "synthetic")
	}))
	defer s.Close()
	fs := filter.FilterSet{Exclude: []filter.Rule{{Type: filter.RulePath, Pattern: "/excluded.js"}}}
	filters, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}
	cfg := seo.RuntimeConfig{SeedURL: s.URL, Render: &seo.RenderPlan{MaxBytes: 500}, RespectRobots: true, MaxRequests: 2}
	r, err := New(crawl.NewScheduler(cfg, filters), cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	o := seo.RenderObservation{}
	send := func(path string) assetReply {
		return r.asset(context.Background(), workerMessage{Resource: "script", URL: s.URL + path}, startMessage{URL: s.URL + "/"}, &o)
	}
	if send("/excluded.js").Allowed || robots.Load() != 0 || send("/denied.js").Allowed || documents.Load() != 0 {
		t.Fatal("out-of-scope resource requested")
	}
	if !send("/app.js").Allowed || send("/extra.js").Allowed || documents.Load() != 1 || robots.Load() != 1 || o.Blocked != 3 {
		t.Fatalf("unexpected broker activity %+v", o)
	}
}
