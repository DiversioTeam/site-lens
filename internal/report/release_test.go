package report

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func singleContract() config.ReleaseContract {
	return config.ReleaseContract{Version: 1, BaseOrigin: releaseEvidenceOrigin, TargetOrigin: releaseEvidenceOrigin, Environment: "production", MinimumCoverage: 100,
		Routes: []config.ReleaseRoute{{Path: "/guide/", Owner: "web", Family: "guide", Visibility: "public"}}}
}

func TestPermanentMigrationContract(t *testing.T) {
	before := releaseEvidenceRun(t, 1)
	c := singleContract()
	c.Routes[0].Visibility = "redirect"
	c.Routes[0].MigrationTarget = "/new/"
	for _, tc := range []struct {
		code     int
		to, want string
	}{
		{301, "/new/", ReleasePass}, {308, "/new/", ReleasePass}, {301, "/elsewhere/", ReleaseRegression}, {302, "/new/", ReleaseRegression}, {200, "/guide/", ReleaseRegression}, {0, "/guide/", ReleaseIncomplete},
	} {
		after := releaseEvidenceRun(t, 2)
		a := &after.Attempts[0]
		a.FinalURL = releaseEvidenceOrigin + tc.to
		if tc.code > 0 {
			a.Hops = []seo.ResponseHop{{StatusCode: tc.code, Try: 1}}
		}
		if tc.code >= 300 {
			a.Redirected = true
			a.Hops = append(a.Hops, seo.ResponseHop{Try: 1, StatusCode: 200})
		}
		result, err := CheckRelease(before, after, c, time.Time{})
		if err != nil || result.Verdict != tc.want {
			t.Fatalf("HTTP %d → %s: verdict %s, %v", tc.code, tc.to, result.Verdict, err)
		}
	}
}

func TestReleaseGroupingAndWaiverBoundary(t *testing.T) {
	before, after := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
	c := singleContract()
	for i := 0; i < 8; i++ {
		path := fmt.Sprintf("/guide/%d", i)
		c.Routes = append(c.Routes, config.ReleaseRoute{Path: path, Owner: "web", Family: "guide", Visibility: "public"})
		for _, run := range []*RunSnapshot{&before, &after} {
			u := releaseEvidenceOrigin + path
			p := run.Pages[0]
			p.URL = u
			p.CanonicalURL = u
			a := run.Attempts[0]
			a.URL = u
			a.FinalURL = u
			index := run.Indexing[0]
			index.URL = u
			if run == &after {
				index.Index = "restricted"
			}
			run.Pages = append(run.Pages, p)
			run.Attempts = append(run.Attempts, a)
			run.Indexing = append(run.Indexing, index)
		}
	}
	c.Waivers = []config.ReleaseWaiver{{Path: "/guide/1", Code: "public_noindex", Owner: "review", Reason: "review in progress", Expires: "2027-01-01"}}
	day := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	a, err := CheckRelease(before, after, c, day)
	if err != nil || a.Waived != 1 || len(a.Groups) != 1 || a.Groups[0].Affected != 7 || a.Groups[0].Eligible != 9 || len(a.Groups[0].Examples) != 5 || len(a.Routes) != 9 {
		t.Fatalf("grouping: %+v %v", a, err)
	}
	b, err := CheckRelease(before, after, c, day.Add(time.Second))
	if err != nil || b.Waived != 0 || len(b.Expired) != 1 || b.Failing != 8 {
		t.Fatal("waiver expiry did not take effect")
	}
	if !strings.Contains(ReleaseMarkdown(a), "7 of 9 eligible routes") {
		t.Fatal("missing denominator")
	}
}

func TestMappedPreviewCanonicalIsPathSpecific(t *testing.T) {
	before := releaseEvidenceRun(t, 1)
	c := singleContract()
	c.Environment = "preview"
	c.BaseOrigin = "https://production.test"
	before.BaseURL = c.BaseOrigin + "/guide/"
	before.ConfigJSON = "{}"
	before.Pages[0].URL = before.BaseURL
	before.Pages[0].CanonicalURL = before.BaseURL
	before.Indexing[0].URL = before.BaseURL
	before.Attempts[0].URL = before.BaseURL
	before.Attempts[0].FinalURL = before.BaseURL
	target := releaseEvidenceRun(t, 2)
	target.ConfigJSON = "{}"
	for _, tc := range []struct {
		url, want string
		allow     bool
	}{
		{releaseEvidenceURL, ReleasePass, false}, {before.BaseURL, ReleaseRegression, false}, {before.BaseURL, ReleasePass, true},
		{before.BaseURL + "other", ReleaseRegression, true}, {"https://production.test.other.test/guide/", ReleaseRegression, true},
	} {
		c.Routes[0].Allowed = nil
		if tc.allow {
			c.Routes[0].Allowed = []string{"production_canonical"}
		}
		target.Pages[0].CanonicalURL = tc.url
		r, err := CheckRelease(before, target, c, time.Time{})
		if err != nil || r.Verdict != tc.want {
			t.Fatalf("target %s allowed=%v: %+v %v", tc.url, tc.allow, r, err)
		}
		if tc.want == ReleaseRegression && !slices.Contains(r.Routes[0].Retest, "--max-urls") {
			t.Fatal("unbounded retest")
		}
	}
}

// The owner's report explains a script-only page once. A release must still
// fail when the title that the server sends is gone.
func TestReleaseReadsTheDeliveredTitle(t *testing.T) {
	for _, tc := range []struct {
		title    string
		script   bool
		multiple bool
		want     string
	}{
		{"Example guide", true, false, ReleasePass}, {"", true, false, ReleaseRegression}, {"\u200b", true, false, ReleaseRegression}, {"{{ page.title }}", true, false, ReleaseRegression}, {"", false, true, ReleaseRegression}, {"First", false, true, ReleasePass},
	} {
		before, after := releaseEvidenceRun(t, 1), releaseEvidenceRun(t, 2)
		after.Pages[0].Title, after.Pages[0].ScriptOnly = tc.title, tc.script
		if tc.multiple {
			after.Issues = []seo.DetectedIssue{finding(releaseEvidenceURL, "multiple_titles")}
		}
		if got := checkEvidenceVerdict(t, before, after, tc.want); tc.want == ReleaseRegression && len(got.Findings) != 1 {
			t.Error(tc, got.Findings)
		}
		// A page that was as bad before is no regression.
		same := after
		same.RunID = 1
		checkEvidenceVerdict(t, same, after, ReleasePass)
	}
}
