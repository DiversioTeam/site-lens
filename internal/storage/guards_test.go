package storage

import "testing"

func TestGuardControlCounts(t *testing.T) {
	for _, raw := range []string{`{"unnamed_buttons":1}`, `{"unnamed_buttons":-1}`, `{"unlabelled_fields":1}`, `{"unlabelled_fields":-1}`} {
		if err := (SavedPage{AccessibilityJSON: `{"controls":` + raw + "}"}).ValidateExtractionJSON(); err == nil {
			t.Error(raw)
		}
	}
	for raw, bad := range map[string]bool{`{"hidden_links_count":1}`: true, `{"hidden_links_count":-1,"unlabelled_links_count":1}`: true, `{"hidden_links_count":1,"unlabelled_links_count":1}`: false,
		`{"controls":{"buttons":1,"unnamed_buttons":0,"hidden_buttons":1}}`: true, `{"controls":{"fields":1,"unlabelled_fields":1,"hidden_fields":1}}`: false} {
		if err := (SavedPage{AccessibilityJSON: raw}).ValidateExtractionJSON(); (err != nil) != bad {
			t.Error(raw, err)
		}
	}
}
func TestGuardRedactedFilters(t *testing.T) {
	db, id := setupExtractionJSONRun(t)
	defer db.Close()
	const raw = "https://a.test/?token=hiddenvalue"
	if err := db.InsertAttempts([]URLAttempt{{RunID: id, NormalizedURL: raw, RawURL: raw, AttemptNumber: 1, StatusCode: new(200)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec("INSERT INTO issues(run_id,url,category,issue_code,issue_title) VALUES(?,?,'SEO','missing_title','Title')", id, raw); err != nil {
		t.Fatal(err)
	}
	for sub, want := range map[string]int{"hiddenvalue": 0, "redacted": 1} {
		if _, got, err := db.QueryAttempts(id, "all", sub, 1); err != nil || got != want {
			t.Error(got, err)
		}
		if _, got, err := db.QueryIssues(id, "", "", "", sub, 1); err != nil || got != want {
			t.Error(got, err)
		}
	}
}
