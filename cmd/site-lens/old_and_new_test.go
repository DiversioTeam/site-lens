package main

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestCaptureVersionFollowsTheRules(t *testing.T) {
	if extract.RuleVersion(seo.CaptureVersion) != extract.DefaultIssueRuleVersion {
		t.Errorf("raise seo.CaptureVersion together with %s", extract.DefaultIssueRuleVersion)
	}
}

func changeSQL(t *testing.T, statements ...string) {
	t.Helper()
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range statements {
		if _, err := db.Conn().Exec(s); err != nil {
			t.Fatal(err)
		}
	}
}

// A button is repaired only when it got a name.
func TestButtonBetweenCrawls(t *testing.T) {
	const save, unnamed = "<button>Save</button>", `<div role="button" tabindex="0"></div>`
	for _, tc := range []struct{ name, before, after, want string }{
		{"named", save + unnamed, save + `<div role="button" tabindex="0">Pin</div>`, "fixed"},
		{"hidden text inside", save + unnamed, save + `<div role="button" tabindex="0"><span hidden>Pin</span></div>`, "unobserved"},
		{"named by a style rule", save + `<button class="c"></button>`, save + `<style>.c::before{content:"Close"}</style><button class="c"></button>`, "unobserved"},
		{"field, value from a script", save + `<input id="e"><input aria-label="Search">`, save + `<input id="e" v-bind="attributes"><input aria-label="Search">`, "unobserved"},
		{"field, length from a script", save + `<input id="e"><input aria-label="Search">`, save + `<input id="e" v-bind="{ maxlength: 40 }"><input aria-label="Search">`, "still_failing"},
		{"field, label from a style rule", save + `<label for="e" class="c"></label><input id="e">`, save + `<style>.c::before{content:"Email"}</style><label for="e" class="c"></label><input id="e">`, "unobserved"},
		{"placeholder, name from a script", save + `<input placeholder="Email"><input aria-label="Search">`, save + `<input placeholder="Email" v-bind="attributes"><input aria-label="Search">`, "unobserved"},
		{"placeholder, removed", save + `<input placeholder="Email"><input aria-label="Search">`, save + `<input aria-label="Search">`, "withdrawn"},
		{"field, labelled", save + `<input id="e">`, save + `<label for="e">Email</label><input id="e">`, "fixed"},
		{"removed", save + unnamed, save, "withdrawn"},
		{"native, hidden text inside", save + "<button></button>", save + "<button><span hidden>Pin</span></button>", "unobserved"},
		{"native, named", save + "<button></button>", save + "<button>Pin</button>", "fixed"},
		{"input, name from a script", save + `<input type="button">`, save + `<input type="button" :value="v">`, "unobserved"},
		{"input, name from a script, new neighbour", save + `<input type="button">`, save + `<button>Cancel</button><input type="button" :value="v">`, "unobserved"},
		{"lost its name", save + "<button>Pin</button>", save + "<button></button>", "introduced"},
		{"one of two named", save + unnamed + unnamed, save + unnamed + `<div role="button">Pin</div>`, "still_failing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			body := tc.before
			fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				html(w, 200, "<main><h1>Tides</h1>"+body+"</main>")
			})
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			body = tc.after
			ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
			var got []string
			diff := loadReport(t, 2, new(int64(1))).Diff
			if tc.want == "unobserved" && (diff.A11yScoreDelta != nil || diff.ScoreUnavailableReason == "") {
				t.Errorf("score change %v, reason %q", diff.A11yScoreDelta, diff.ScoreUnavailableReason)
			}
			for _, f := range diff.FindingChanges {
				if f.Code == "unnamed_button" || f.Code == "unlabelled_form_field" || f.Code == "placeholder_only_field" {
					got = append(got, f.Change)
				}
			}
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("got %v, want %s", got, tc.want)
			}
		})
	}
}

// Version 0.4 did not save buttons by role. They are no regression.
func TestOlderCaptureHasNoVerdict(t *testing.T) {
	t.Chdir(t.TempDir())
	body := `<button>Save</button><a href="/x">&shy;</a><input type="text" aria-label="&#8203;">`
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, "<main><h1>Tides</h1>"+body+"</main>")
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	changeSQL(t, `UPDATE saved_pages SET accessibility_json=json_remove(accessibility_json,'$.capture')`,
		`UPDATE saved_pages SET accessibility_json=json_set(accessibility_json,'$.named_targets',json('["https://tide.test/x"]'),'$.unlabelled_links_count',0,'$.controls.unlabelled_fields',0)`)
	ordinaryCLI(t, "crawl", "issues", "--run", "1") // judges the changed facts
	body += `<div role="button"></div>`
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	diff := loadReport(t, 2, new(int64(1))).Diff
	for _, f := range diff.FindingChanges {
		if f.Change == "introduced" {
			t.Errorf("%s counts as introduced", f.Code)
		}
	}
	if diff.FindingCounts["first_seen"] < 3 || diff.A11yScoreDelta != nil || !strings.Contains(diff.ScoreUnavailableReason, "checked less of each page") {
		t.Errorf("counts %v, score %v, reason %q", diff.FindingCounts, diff.A11yScoreDelta, diff.ScoreUnavailableReason)
	}

	// The other way round, the older crawl did not look for them.
	changeSQL(t, `UPDATE saved_pages SET accessibility_json=json_set(accessibility_json,'$.capture',27) WHERE run_id=1`,
		`UPDATE saved_pages SET accessibility_json=json_remove(json_set(accessibility_json,'$.controls.unnamed_buttons',0),'$.capture') WHERE run_id=2`)
	ordinaryCLI(t, "crawl", "issues", "--run", "1")
	ordinaryCLI(t, "crawl", "issues", "--run", "2")
	diff = loadReport(t, 2, new(int64(1))).Diff
	for _, f := range diff.FindingChanges {
		if f.Change == "fixed" || f.Change == "withdrawn" || f.Change == "introduced" {
			t.Errorf("%s counts as %s", f.Code, f.Change)
		}
	}
	if diff.A11yScoreDelta != nil {
		t.Error("the scores are not comparable")
	}

	// A later version can save facts that this one would misread.
	changeSQL(t, `UPDATE saved_pages SET accessibility_json=json_set(accessibility_json,'$.capture',99) WHERE run_id=2`)
	for _, args := range [][]string{{"compare", "--base", "1", "--target", "2"}, {"crawl", "issues", "--run", "2"}, {"report", "generate", "--run", "2", "--out", "later"}} {
		if _, err := command(t, args...); err == nil || !strings.Contains(err.Error(), "newer version") {
			t.Errorf("%v: got %v", args, err)
		}
	}
}

// The answer belongs to the address that was asked.
func TestOldLinkNamesBothAddresses(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="http://tide.test/moved">Moved</a> <a href="http://tide.test/back">Back</a> <a href="http://tide.test/2">Two</a> <a href="http://tide.test/3">Three</a> <a href="https://www.tide.test/x">Shop</a> <a href="https://www.tide.test/y">Shop two</a></main>`)
		case "/moved":
			http.Redirect(w, r, "/end", 301)
		case "/back":
			http.Redirect(w, r, "http://tide.test/back", 301)
		case "/end", "/2", "/3":
			html(w, 200, "<main><h1>Page "+r.URL.Path+"</h1></main>")
		default:
			http.NotFound(w, r)
		}
	})
	out := ordinaryCLI(t, "audit", "https://tide.test/", "--delay", "0", "--out", "first")
	if strings.Contains(out, "Most links lead to") {
		t.Errorf("four of six links stay on the site: %s", out)
	}
	found, data := linkFindings(t, 1, nil)
	if got := found["internal_link_to_redirect"]; len(got) != 1 || !strings.Contains(got[0], "https://tide.test/moved (301; linked as http://tide.test/moved)") || strings.Contains(got[0], "/back") {
		t.Errorf("redirects: %q", got)
	}
	if got := found["broken_internal_link"]; len(got) != 1 || !strings.Contains(got[0], "https://tide.test/back (out_of_scope; linked as http://tide.test/back)") {
		t.Errorf("broken: %q", got)
	}
	for _, g := range data.IssueGroups {
		if g.Code == "internal_link_to_redirect" && len(g.Examples[0].Elements) != 1 {
			t.Errorf("elements %q", g.Examples[0].Elements)
		}
	}
	for _, row := range data.Graph.Rows {
		if row.URL == "https://tide.test/" && (row.Broken != 1 || row.Unobserved != 0) {
			t.Errorf("graph: %d broken, %d not seen", row.Broken, row.Unobserved)
		}
	}

	// A report on a run with older rules keeps their view.
	changeSQL(t, `UPDATE issues SET rule_version='extraction-issues-v26'`, `UPDATE issue_evaluations SET rule_version='extraction-issues-v26'`)
	old := loadReport(t, 1, nil)
	if old.Provenance.RuleVersion != "extraction-issues-v26" || old.Graph.Rows[0].Outbound != 0 || old.Run.OldLinks != 0 {
		t.Errorf("rules %s, %d links, %d old", old.Provenance.RuleVersion, old.Graph.Rows[0].Outbound, old.Run.OldLinks)
	}
	for _, b := range old.BrokenURLs {
		if b.ReferringCount != 0 {
			t.Errorf("%s has %d referrers", b.URL, b.ReferringCount)
		}
	}
}

func TestResumeOfOlderAndOfShallowRuns(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		next := map[string]string{"/": "/a", "/a": "/b", "/b": "/c", "/c": "/"}[r.URL.Path]
		if next == "" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, `<main><h1>Page `+r.URL.Path+`</h1><a href="`+next+`">Next</a></main>`)
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0", "--depth", "1")
	if _, err := command(t, "crawl", "resume", "--run", "1"); err == nil || !strings.Contains(err.Error(), "higher --depth") {
		t.Errorf("got %v", err)
	}
}

func TestOwnerReportKeepsAnEncodedSlash(t *testing.T) {
	t.Chdir(t.TempDir())
	name := "<button>Save</button>"
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/":
			html(w, 200, `<main><h1>Tides</h1><a href="/a%2Fb">One</a> <a href="/a%3Fb=c">Three</a> <a href="/a/b">Two</a></main>`)
		case "/a%2Fb", "/a%3Fb=c":
			html(w, 200, "<main><h1>One page</h1>"+name+"</main>")
		case "/a/b":
			html(w, 200, "<main><h1>Another page</h1><button>Save</button></main>")
		default:
			http.NotFound(w, r)
		}
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	name = "<button></button>"
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	ordinaryCLI(t, "report", "generate", "--run", "2", "--compare", "1", "--out", "second")
	b, err := os.ReadFile("second/stakeholder.html")
	for _, want := range []string{"tide.test/a%2Fb", "tide.test/a%3Fb=c"} {
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("the owner report does not name %s (%v)", want, err)
		}
	}
}
