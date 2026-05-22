package extract

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// readHTMLFixture loads shared HTML fixtures from the repository-level
// testdata/html directory.
//
// We derive the path from this helper's source file instead of the process
// working directory. That keeps the tests stable for normal `go test ./...` and
// for compiled test binaries run from a different directory.
func readHTMLFixture(t *testing.T, name string) []byte {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate HTML fixture helper source file")
	}
	path := filepath.Join(filepath.Dir(filename), "..", "..", "testdata", "html", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read HTML fixture %s: %v", name, err)
	}
	return data
}
