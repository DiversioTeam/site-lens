package report

import (
	"reflect"
	"strings"
	"testing"
)

func TestChangeLines(t *testing.T) {
	if got := changeLines(RunDiff{FindingChanges: []FindingChange{{Code: "twitter_card_missing", Change: "introduced"}, {Code: "missing_title", Change: "unobserved"}}}); got != nil {
		t.Error("nothing to say must give no card", got)
	}
	got := changeLines(RunDiff{FixedBrokenURLs: []string{"https://site.test/a"}, NewlyBrokenURLs: []string{"https://site.test/b"}, FindingChanges: []FindingChange{
		{Code: "missing_title", Change: "introduced", URL: "https://site.test/1"}, {Code: "missing_title", Change: "introduced", URL: "https://site.test/2"},
		{Code: "unnamed_button", Change: "first_seen", URL: "https://site.test/1"},
	}})
	want := []string{"Works again — https://site.test/a", "No longer opens — https://site.test/b", "New — " + explanations["missing_title"].Problem + " (2 pages)", "Seen for the first time — " + explanations["unnamed_button"].Problem}
	if !reflect.DeepEqual(got, want) {
		t.Error(strings.Join(got, "\n"))
	}
}
