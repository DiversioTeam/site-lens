package main

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func linkFindings(t *testing.T, id int64, base *int64) (map[string][]string, report.ReportData) {
	t.Helper()
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	data, err := adapter.LoadReportData(db, id, adapter.ReportLoadOptions{CompareRunID: base})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	for _, g := range data.IssueGroups {
		if strings.Contains(g.Code, "internal_link") {
			for _, e := range g.Examples {
				found[g.Code] = append(found[g.Code], strings.TrimPrefix(e.URL, "https://tide.test")+" "+e.Details)
				if len(e.Elements) == 0 {
					t.Errorf("%s shows no element", g.Code)
				}
			}
		}
	}
	return found, data
}

func TestOldLinksInFindings(t *testing.T) {
	t.Chdir(t.TempDir())
	repaired := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			switch {
			case repaired:
				html(w, 200, `<a href="/new">Prices</a><a href="/gone">Moved</a><a href="http://tide.test/fine">Fine</a>`)
			default:
				html(w, 200, `<a href="http://tide.test/gone">Prices</a><a href="http://tide.test/old">Moved</a><a href="http://tide.test/fine">Fine</a>`)
			}
		case "/old":
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
		case "/gone":
			if repaired {
				html(w, 200, "Back again")
				return
			}
			http.NotFound(w, r)
		case "/new", "/fine":
			html(w, 200, `<link rel="canonical" href="https://tide.test`+r.URL.Path+`">Text`)
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	found, _ := linkFindings(t, 1, nil)
	if got := found["broken_internal_link"]; len(got) != 1 || !strings.HasPrefix(got[0], "/ ") || !strings.Contains(got[0], "https://tide.test/gone (404; linked as http://tide.test/gone)") || strings.Contains(got[0], "/fine") {
		t.Errorf("broken: %q", got)
	}
	if got := found["internal_link_to_redirect"]; len(got) != 1 || !strings.Contains(got[0], "http://tide.test/old") {
		t.Errorf("redirect: %q", got)
	}
	if got := found["internal_link_to_noncanonical_url"]; len(got) != 0 {
		t.Errorf("the old scheme alone is no second address: %q", got)
	}
	repaired = true
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	found, data := linkFindings(t, 2, new(int64(1)))
	if len(found) != 0 {
		t.Errorf("after the repair: %v", found)
	}
	if data.Diff == nil {
		t.Fatal("no comparison")
	}
	change := map[string]string{}
	for _, f := range data.Diff.FindingChanges {
		change[f.Code+" "+f.Target] = f.Change
	}
	if got := change["broken_internal_link https://tide.test/gone"]; got != "fixed" {
		t.Errorf("repaired link is %q in %v", got, change)
	}
	if got := change["internal_link_to_redirect https://tide.test/old"]; got != "withdrawn" {
		t.Errorf("removed link is %q in %v", got, change)
	}
}

// With crawl_external the link is asked for as it is written.
func TestOldLinksStayExternalInFindings(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("c.json", []byte(`{"crawl":{"crawl_external":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			html(w, 200, `<a href="http://tide.test/gone">Prices</a>`)
			return
		}
		http.NotFound(w, r)
	})
	ordinaryCLI(t, "--config", "c.json", "crawl", "run", "https://tide.test/", "--delay", "0")
	if found, _ := linkFindings(t, 1, nil); len(found) != 0 {
		t.Errorf("found %v", found)
	}
}

func TestAuditReadsPagesNamedLikeScripts(t *testing.T) {
	t.Chdir(t.TempDir())
	var read []string
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		read = append(read, r.URL.Path)
		switch r.URL.Path {
		case "/":
			html(w, 200, `<script src="/app.js"></script><a href="/docs/node.js">Node.js</a><a href="/lib.mjs">Source</a><a href="/photo.jpg">Photo</a>`)
		case "/docs/node.js":
			html(w, 200, "All about the runtime")
		case "/lib.mjs":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte("export default 1"))
		default:
			http.NotFound(w, r)
		}
	})
	out := ordinaryCLI(t, "audit", "https://tide.test/", "--delay", "0", "--out", "report")
	if !slices.Contains(read, "/docs/node.js") || slices.Contains(read, "/app.js") || slices.Contains(read, "/photo.jpg") {
		t.Errorf("read %v", read)
	}
	if !strings.Contains(out, "2 pages saved, 0 failed") {
		t.Error("a script file is no failed page")
	}
}

func TestEmptyLinkBetweenCrawls(t *testing.T) {
	const unnamed = `<a href=""><i></i></a>`
	for _, tc := range []struct{ name, before, after, want string }{
		{"named", unnamed, `<a href="">Menu</a>`, "fixed"},
		{"removed", unnamed, "", "withdrawn"},
		{"now skipped by screen readers", unnamed, `<a href="" aria-hidden="true"><i></i></a>`, "unobserved"},
		{"unchanged", unnamed, unnamed, "still_failing"},
		{"lost its name", `<a href="">Menu</a>`, unnamed, "introduced"},
		{"another link got a name", unnamed + `<a href="/a"><i></i></a>`, unnamed + `<a href="/a">Prices</a>`, "still_failing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			body := tc.before
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" || r.URL.Path == "/a" {
					html(w, 200, "<main><h1>Tides</h1>"+map[bool]string{true: body}[r.URL.Path == "/"]+"</main>")
					return
				}
				http.NotFound(w, r)
			})
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			body = tc.after
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			_, data := linkFindings(t, 2, new(int64(1)))
			var got []string
			for _, f := range data.Diff.FindingChanges {
				if f.Code == "unlabelled_link_element" && f.Target == "#" {
					got = append(got, f.Change)
				}
			}
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("got %v, want %s", got, tc.want)
			}
		})
	}
}
