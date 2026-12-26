package storage

import (
	"os"
	"path/filepath"
	"runtime"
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

func TestPrivateDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	name := filepath.Join(t.TempDir(), "private", "test.db")
	db, err := Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for p, want := range map[string]os.FileMode{name: 0600, name + "-wal": 0600, name + "-shm": 0600, filepath.Dir(name): 0700} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", p, st, err)
		}
	}
}
