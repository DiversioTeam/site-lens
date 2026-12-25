package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Exercise the actual CLI boundary. A narrow second crawl must neither fix
// the stale link nor lose the effective URL of the first crawl.
func TestCrawlEvidenceFromCLI(t *testing.T) {
	var fixed atomic.Bool
	var visits atomic.Int64
	const secret = "sensitive-test-value"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits.Add(1)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: OAI-SearchBot\nDisallow: /guide\nUser-agent: GPTBot\nDisallow: /\n")
		case "/guide":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><body><a href="/old">Old</a><a href="/bad">Bad</a></body></html>`)
		case "/old":
			w.Header().Add("X-Robots-Tag", "noindex")
			w.Header().Add("Set-Cookie", "session="+secret)
			http.Redirect(w, r, "/nested/middle?sig="+secret, 301)
		case "/nested/middle":
			if r.URL.Query().Get("sig") != secret {
				t.Error("signed request was rewritten")
			}
			w.Header().Set("Location", "page")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "/nested/page":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Add("X-Robots-Tag", "index")
			w.Header().Add("X-Robots-Tag", "follow")
			w.Header().Add("Link", `</final>; rel="canonical"`)
			fmt.Fprint(w, `<html><head><script type="application/ld+json">{}</script></head><body><a href="child">Child</a></body></html>`)
		case "/bad":
			if !fixed.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body>Repaired</body></html>")
		case "/none":
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	crawl := func(pathname, cap string) {
		t.Helper()
		if err := run([]string{"--db", path, "crawl", "run", site.URL + pathname, "--depth", "1", "--max-urls", cap, "--delay", "0"}); err != nil {
			t.Fatal(err)
		}
	}
	crawl("/guide", "3")
	crawl("/guide", "1")
	fixed.Store(true)
	crawl("/guide", "3")
	// Nothing to report is no success, and the attempt is kept as evidence.
	if err := run([]string{"--db", path, "crawl", "run", site.URL + "/none", "--depth", "1", "--max-urls", "1", "--delay", "0"}); err == nil || !strings.Contains(err.Error(), "HTTP 204") {
		t.Fatalf("a crawl without a page: %v", err)
	}
	before := visits.Load()
	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	load := func(id int64) report.RunSnapshot {
		t.Helper()
		snap, err := adapter.LoadRunSnapshot(db, id, false)
		if err != nil {
			t.Fatal(err)
		}
		reeval, err := adapter.LoadRunSnapshot(db, id, true)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(snap.Issues, reeval.Issues, func(a, b seo.DetectedIssue) bool {
			a.ID, b.ID = 0, 0
			return reflect.DeepEqual(a, b)
		}) {
			t.Fatalf("run %d stored and replayed findings differ: %v vs %v", id, snap.Issues, reeval.Issues)
		}
		return snap
	}
	first, limited, repaired, empty := load(1), load(2), load(3), load(4)
	if first.NormalizationVersion != normalize.Version || first.CompletionReason != "exhausted" || limited.CompletionReason != "budget" || limited.Dispositions[site.URL+"/bad"] != "budget" {
		t.Fatalf("coverage: %#v / %#v", first.Dispositions, limited.Dispositions)
	}
	if !slices.ContainsFunc(first.Links, func(l report.LinkFact) bool {
		return l.SourceURL == site.URL+"/nested/page" && l.TargetURL == site.URL+"/nested/child"
	}) || first.Dispositions[site.URL+"/nested/child"] != "depth" {
		t.Fatalf("relative link on final page: %v / %v", first.Links, first.Dispositions)
	}
	if !slices.ContainsFunc(first.Links, func(l report.LinkFact) bool { return l.TargetURL == site.URL+"/old" }) {
		t.Fatal("lost original inbound edge")
	}
	if !slices.ContainsFunc(first.Issues, func(i seo.DetectedIssue) bool {
		return i.Code == extract.IssueCodeInternalLinkToRedirect && strings.Contains(i.Details, "301")
	}) {
		t.Fatal("missing redirect finding")
	}
	for _, filter := range []string{"3xx", "307", "301"} {
		q, err := adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, StatusFilter: filter})
		if err != nil || len(q.Attempts) != 1 {
			t.Fatalf("filter %s = %+v, %v", filter, q, err)
		}
		a := q.Attempts[0]
		if !a.Redirected || len(a.Hops) != 3 || a.FinalURL != site.URL+"/nested/page" || a.Hops[1].Location != "page" || a.Hops[1].ResolvedURL != a.FinalURL || a.Hops[2].Parent != 2 || len(a.Hops[2].Links) != 1 || len(a.Hops[2].RobotsTags) != 2 {
			t.Fatalf("missing trace: %+v", a)
		}
		b, err := json.Marshal(q)
		if err != nil || bytes.Contains(b, []byte(secret)) {
			t.Fatalf("sensitive query or header in query result, %v", err)
		}
	}
	data := report.Build(first, report.BuildOptions{})
	if data.Coverage.RedirectURLCount != 1 || data.Coverage.NoindexPages != 0 || data.AIGEO.StructuredDataCoverage != 0 {
		t.Fatalf("bad coverage: %+v %+v", data.Coverage, data.AIGEO)
	}
	diff := report.Compare(first, limited)
	if len(diff.FixedBrokenURLs) != 0 || !slices.Contains(diff.UnobservedBrokenURLs, site.URL+"/bad") || diff.OverallScoreDelta != nil {
		t.Fatalf("narrow comparison: %+v", diff)
	}
	if got := report.Compare(first, repaired); !slices.Contains(got.FixedBrokenURLs, site.URL+"/bad") {
		t.Fatalf("successful retest: %+v", got)
	}
	for _, s := range []report.RunSnapshot{limited, empty} {
		h := report.Build(s, report.BuildOptions{}).Health
		if h.Overall != nil || h.UnavailableReason == "" {
			t.Fatalf("unexpected score %v", h)
		}
	}
	out := filepath.Join(dir, "report")
	if err := run([]string{"--db", path, "report", "generate", "--run", "1", "--out", out, "--read-only"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.json", "summary.md", "technical.html", "stakeholder.html"} {
		b, e := os.ReadFile(filepath.Join(out, name))
		if e != nil || bytes.Contains(b, []byte(secret)) {
			t.Fatalf("check export %s: %v", name, e)
		}
	}
	if visits.Load() != before {
		t.Fatal("reports or queries made additional network requests")
	}
}

func TestNoFollowConfigAndPolicyFailures(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"crawl":{"follow_redirects":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var unexpected atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt", "/llms.txt":
			http.NotFound(w, r)
		case "/old":
			http.Redirect(w, r, "/new", 301)
		default:
			unexpected.Add(1)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	if err := run([]string{"--db", path, "--config", cfg, "crawl", "run", server.URL + "/old", "--max-urls", "1", "--delay", "0"}); err == nil || !strings.Contains(err.Error(), "follow_redirects is off") {
		t.Fatal(err)
	}
	if unexpected.Load() != 0 {
		t.Fatal("followed redirect despite config")
	}
	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q, err := adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, StatusFilter: "3xx"})
	if err != nil || len(q.Attempts) != 1 || len(q.Attempts[0].Hops) != 1 || q.Attempts[0].Hops[0].Termination != "not_followed" {
		t.Fatalf("unfollowed request: %+v %v", q, err)
	}
	q, err = adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, StatusFilter: "broken"})
	if err != nil || len(q.Attempts) != 0 {
		t.Fatal("intentional no-follow marked broken")
	}
	for _, arg := range []string{"--max-urls=no", "--depth=-1", "--delay=NaN", "--delay=+Inf"} {
		if err := run([]string{"--db", path, "crawl", "run", server.URL + "/old", arg}); err == nil {
			t.Fatalf("accepted %s", arg)
		}
	}
}
