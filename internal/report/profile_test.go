package report

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestPreviewProfileReportsKeepCanonicalContextAndException(t *testing.T) {
	a := &seo.ProfileAudit{
		CanonicalOrigin: "https://example.org",
		Rows: []seo.ProfileCheck{{
			State: "excepted", Path: "/docs/", Check: "canonical", Reason: "Declaration only.",
			Exception: &seo.ProfileException{Owner: "Editors", Reason: "Pending migration", Expires: "2027-06-30"},
		}},
	}
	for _, body := range []string{ProfileMarkdown(a), string(ProfileHTML(a))} {
		for _, want := range []string{a.CanonicalOrigin, "Declaration only.", "Editors", "Pending migration", "2027-06-30"} {
			if !strings.Contains(body, want) {
				t.Errorf("preview report omitted %q", want)
			}
		}
	}
}

func TestProfileReportsPreserveFailuresAndEscapeEvidence(t *testing.T) {
	a := &seo.ProfileAudit{ProfileID: "demo", Status: "fail", Owner: "<script>", Counts: map[string]int{"pass": 100, "fail": 1, "excepted": 1}}
	for range 100 {
		a.Rows = append(a.Rows, seo.ProfileCheck{State: "pass", Path: "/ok", Check: "title"})
	}
	a.Rows = append(a.Rows, seo.ProfileCheck{State: "fail", Path: "/late", Check: "locale", Observed: "<img src=x onerror=bad>"}, seo.ProfileCheck{State: "excepted", Path: "/archive", Check: "description", Exception: &seo.ProfileException{Owner: "Editors", Reason: "Temporary", Expires: "2027-06-30"}})
	for _, s := range []string{ProfileMarkdown(a), string(ProfileHTML(a))} {
		if strings.Contains(s, "<img") || strings.Contains(s, "<script>") || !strings.Contains(s, "/late") || !strings.Contains(s, "Temporary") || !strings.Contains(s, "Showing 80 of 102") {
			t.Fatalf("unsafe or incomplete: %.400s", s)
		}
	}
	if a.Rows[0].State != "pass" {
		t.Fatal("rendering changed order")
	}
}
