package extract

import (
	"os"
	"path/filepath"
	"testing"
)

func readHTMLFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "html", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read HTML fixture %s: %v", name, err)
	}
	return data
}
