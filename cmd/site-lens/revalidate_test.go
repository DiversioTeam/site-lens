package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestConditionalCrawlReplaysTypedEvidenceAndKeepsWireStatus(t *testing.T) {
	const tag = `"fixture-strong-validator"`
	var mu sync.Mutex
	requests := make(map[string][]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, condition := r.URL.Path, r.Header.Get("If-None-Match")
		mu.Lock()
		requests[path] = append(requests[path], condition)
		mu.Unlock()
		switch path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		case "/llms.txt":
			fmt.Fprint(w, "# Site")
			return
		}
		w.Header().Set("ETag", tag)
		if condition != "" {
			switch path {
			case "/":
				w.Header().Set("X-Robots-Tag", "noindex")
				w.WriteHeader(http.StatusNotModified)
				return
			case "/fallback":
				w.Header().Set("ETag", `"different"`)
				w.WriteHeader(304)
				return
			case "/redirect":
				http.Redirect(w, r, "/destination", 301)
				return
			case "/changed":
				w.Header().Set("ETag", `"fresh"`)
			default:
				t.Errorf("unexpected condition for %s", path)
			}
		}
		w.Header().Set("Content-Type", "text/html")
		switch path {
		case "/":
			w.Header().Set("X-Robots-Tag", "index")
			w.Header().Set("Content-Language", "en")
			w.Header().Add("Link", `</>; rel="canonical"`)
			fmt.Fprint(w, `<html lang="en"><head><title>Company products and service</title><script type="application/ld+json">{"@type":"Organization","name":"Example"}</script></head><main><h1>Example</h1><p>A sentence about the organization.</p><a href="/changed">First</a><a href="/changed">Second</a><a href="/fallback">Fallback</a><a href="/private">Private page</a><a href="/cookie">State</a><a href="/weak">Weak</a><a href="/vary">Vary</a><a href="/redirect">Moved</a>`)
			// The same host with another scheme or port is another origin.
			fmt.Fprintf(w, `<a href="https://%s/old">Old address</a><a href="http://%s:1/shop">Shop</a></main></html>`, r.Host, "127.0.0.1")
			return
		case "/private":
			w.Header().Set("Cache-Control", "max-age=120, no-store")
		case "/cookie":
			w.Header().Set("Set-Cookie", "visitor=secret")
		case "/weak":
			w.Header().Set("ETag", "W/"+tag)
		case "/vary":
			w.Header().Set("Vary", "Cookie")
		}
		version := "old"
		if condition != "" {
			version = "new"
		}
		fmt.Fprintf(w, "<html lang=en><title>%s %s</title><main>Example text for %s</main></html>", path, version, path)
	}))
	defer server.Close()
	dir := t.TempDir()
	name := filepath.Join(dir, "test.db")
	invoke := func(args ...string) error { return run(append([]string{"--db", name, "crawl"}, args...)) }
	start := []string{"run", server.URL + "/", "--max-urls", "8", "--depth", "1", "--delay", "0"}
	if err := invoke(append(start, "--capture-validators")...); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "language.json")
	if err := os.WriteFile(cfg, []byte(`{"crawl":{"accept_language":"fr-FR"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := invoke(append(start, "--config", cfg, "--revalidate", "1")...); err == nil {
		t.Fatal("reused different profile")
	}
	if err := invoke(append(start, "--revalidate", "1", "--pause-after", "1")...); err != nil {
		t.Fatal(err)
	}
	if err := invoke("resume", "--run", "2"); err != nil {
		t.Fatal(err)
	}
	server.Close()
	mu.Lock()
	defer mu.Unlock()
	for _, k := range []string{"/", "/changed", "/redirect", "/fallback", "/destination", "/private", "/cookie", "/weak", "/vary"} {
		want := []string{"", ""}
		switch k {
		case "/", "/changed", "/redirect":
			want[1] = tag
		case "/fallback":
			want = []string{"", tag, ""}
		case "/destination":
			want = []string{""}
		}
		if !slices.Equal(requests[k], want) {
			t.Fatalf("%s: %v, want %v", k, requests[k], want)
		}
	}
	db, err := storage.OpenReadOnly(name)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before, err := adapter.LoadRunSnapshot(db, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := adapter.LoadRunSnapshot(db, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Pages) != 8 || !reflect.DeepEqual(before.Links, after.Links) || !reflect.DeepEqual(before.Entities.Pages[0], after.Entities.Pages[0]) || !reflect.DeepEqual(before.Locale.Rows[0].ContentLanguage, after.Locale.Rows[0].ContentLanguage) {
		t.Fatal("lost saved content, links or headers")
	}
	if !after.Pages[0].NoIndex || before.Pages[0].NoIndex || after.Pages[0].CanonicalCount != 1 || after.Pages[1].Title != "/changed new" {
		t.Fatalf("replay merged wrong evidence: %+v", after.Pages[:2])
	}
	wire := after.Attempts[0].Hops[0]
	if !wire.Conditional || wire.StatusCode != 304 || wire.RevalidatedFrom != 1 || !slices.Contains(wire.InheritedHeaders, "link") || slices.Contains(wire.InheritedHeaders, "x-robots-tag") {
		t.Fatalf("lost revalidation provenance: %+v", wire)
	}
	a := after.Attempts[2]
	if len(a.Hops) != 2 || a.Hops[0].Termination != "validation_retry" || a.Hops[1].Conditional || a.Hops[1].StatusCode != 200 || a.Redirected {
		t.Fatalf("invalid retry: %+v", a)
	}
	reuse, err := db.Validator(2, server.URL+"/")
	if err != nil || reuse == nil || len(reuse.Links) != 10 || reuse.Links[8].IsInternal || reuse.Links[9].IsInternal || reuse.Links[1].AnchorText != "Second" || reuse.Hop.RobotsTags[0] != "noindex" {
		t.Fatalf("could not re-use effective facts %v, %v", reuse, err)
	}
	data, err := adapter.LoadReportData(db, 2, adapter.ReportLoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c := data.Coverage; c.ValidatorsCaptured == nil || *c.ValidatorsCaptured != 2 || c.ConditionalRequests != 4 || c.RevalidatedPages != 1 || c.ValidationRetries != 1 || c.RedirectURLCount != 1 || c.NoindexPages != 1 {
		t.Fatalf("incorrect coverage %+v", c)
	}
	b, err := json.Marshal(data)
	if err != nil || strings.Contains(string(b), "fixture-strong-validator") || strings.Contains(string(b), "visitor=secret") {
		t.Fatal("validator or cookies leaked into report")
	}
	if diff := report.Compare(before, after); diff.IncompatibleReason != "" {
		t.Fatalf("compatible profiles incorrectly rejected: %v", diff.IncompatibleReason)
	}
}
