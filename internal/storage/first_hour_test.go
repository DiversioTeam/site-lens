package storage

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestStoreUncountedWords(t *testing.T) {
	db, id := setupExtractionJSONRun(t)
	defer db.Close()
	const u = "https://site.test/"
	p := SavedPage{RunID: id, RawURL: u, NormalizedURL: u, StatusCode: 200, Indexing: &seo.HTMLIndexing{Locale: &seo.LocaleEvidence{Segmentation: "cjk_characters"}}}
	if _, err := db.InsertPages([]SavedPage{p}); err != nil {
		t.Fatal(err)
	}
	var missing bool
	if err := db.Conn().QueryRow("SELECT word_count IS NULL FROM saved_pages").Scan(&missing); err != nil || !missing {
		t.Fatal(missing, err)
	}
}
