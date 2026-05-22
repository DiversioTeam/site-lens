package extract

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const (
	// fixtureMetadataComplete is the full "happy path" HTML page. It exercises
	// metadata, social tags, JSON-LD, analytics markers, images, hreflang, text,
	// and link extraction in one readable file.
	fixtureMetadataComplete = "metadata-complete.html"

	// fixtureMissingTitle is intentionally valid HTML with only one SEO defect:
	// no <title>. Issue tests use it to prove the missing-title rule is driven by
	// extracted facts, not by hand-built IssuePage shortcuts.
	fixtureMissingTitle = "missing-title.html"

	// fixtureNoindex isolates a robots meta noindex directive while keeping other
	// core metadata valid.
	fixtureNoindex = "noindex.html"

	// fixtureCanonicalInvalid contains a javascript: canonical. The extractor
	// drops unsafe canonicals, so downstream issue rules see this as a missing
	// canonical fact.
	fixtureCanonicalInvalid = "canonical-invalid.html"

	// fixtureLinksAndBase proves relative URL resolution respects <base href>
	// while internal/external classification still compares against the real page
	// URL.
	fixtureLinksAndBase = "links-and-base.html"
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
