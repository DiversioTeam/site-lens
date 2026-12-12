package storage

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestPassageIndexRankingAndLocale(t *testing.T) {
	idx, err := NewPassageIndex([]PassageEntry{
		{Text: "plan cost", Locale: "en"}, {Text: "plan cost", Locale: "fr"}, {Text: "plan", Locale: "en"}, {Text: "plan OR cost", Locale: "en"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	for _, tc := range []struct {
		terms []string
		bm25  bool
		want  []int
	}{
		{[]string{"plan", "cost"}, false, []int{0, 3}},
		{[]string{"plan", "cost"}, true, []int{0, 3, 2}},
		{[]string{"plan", "OR", "cost"}, false, []int{3}},
	} {
		var got []int
		err := idx.Search(tc.terms, "EN", tc.bm25, func(i int) bool { got = append(got, i); return true })
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%v bm25=%v got %v, want %v, err=%v", tc.terms, tc.bm25, got, tc.want, err)
		}
	}
}

func TestPassageStorageAtomicAndValidated(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("passages", "Passages", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.test/", "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	p := seo.Passage{Order: 1, Kind: "p", Text: "hello", Hash: "invalid"}
	page := SavedPage{RunID: run.ID, RawURL: site.BaseURL, NormalizedURL: site.BaseURL, StatusCode: 200, ContentType: "text/html", Passages: &seo.PassageSet{Items: []seo.Passage{p}}}
	if _, err := db.InsertPages([]SavedPage{page}); err == nil {
		t.Fatal("accepted invalid hash")
	}
	if rows, err := db.ListPages(run.ID); err != nil || len(rows) > 0 {
		t.Fatalf("insert was not atomic: %+v, %v", rows, err)
	}
	page.Passages.Items[0].Hash = fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))
	if n, err := db.InsertPages([]SavedPage{page, page}); err != nil || n != 1 {
		t.Fatalf("insert=%d, %v", n, err)
	}
	if sets, err := db.ListPassages(run.ID); err != nil || len(sets) != 1 {
		t.Fatalf("stored sets = %+v, %v", sets, err)
	}
	if _, err := db.Conn().Exec(`UPDATE page_passages SET payload_json='{"unknown":"value"}'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ListPassages(run.ID); err == nil {
		t.Fatal("accepted unknown JSON field")
	}
}
