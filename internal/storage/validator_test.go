package storage

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const validatorKey = "https://example.test/a%2Fb/?q=1&q=2"

func validatorFixture(t *testing.T) (*DB, int64, seo.ResponseHop) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "validators.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	project, err := db.CreateProject("validator", "Validator", "")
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
	id := run.ID
	const text = "Test paragraph"
	const ext = "https://outside.example/"
	page := SavedPage{RunID: id, RawURL: validatorKey, NormalizedURL: validatorKey, CanonicalURL: validatorKey, ContentType: "text/html", StatusCode: 200,
		Title: "A title", H1: "Guide", H1Count: 1, H2: []string{"First", "Second"}, H3: []string{"Third"}, MainText: text,
		Indexing:           &seo.HTMLIndexing{Canonicals: []seo.CanonicalDeclaration{{Source: "html", URL: validatorKey}}, Locale: &seo.LocaleEvidence{Segmentation: "whitespace"}},
		InternalLinksCount: 2, ExternalLinksCount: 1, Passages: &seo.PassageSet{Items: []seo.Passage{{Order: 1, Kind: "p", Text: text, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}}}}
	if _, err := db.InsertPages([]SavedPage{page, {RunID: id, RawURL: ext, NormalizedURL: ext, StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	const local = "https://example.test/next/"
	if n, err := db.InsertLinks([]Link{
		{RunID: id, SourceURL: validatorKey, TargetURL: local, AnchorText: "First", TargetDomain: "example.test", IsInternal: true, Placement: "body"},
		{RunID: id, SourceURL: validatorKey, TargetURL: ext, AnchorText: "Second", TargetDomain: "outside.example", Placement: "footer"},
		{RunID: id, SourceURL: validatorKey, TargetURL: local, AnchorText: "Third", TargetDomain: "example.test", IsInternal: true, Placement: "body"},
	}); err != nil || n != 2 {
		t.Fatalf("links %d: %v", n, err)
	}
	return db, id, seo.ResponseHop{Sequence: 1, Try: 1, RequestURL: validatorKey, StatusCode: 200, ContentType: "text/html", Termination: "success", RobotsTags: []string{"nosnippet"}, ContentLanguage: []string{"en"}}
}

func TestValidatorStorageImmutableAndScoped(t *testing.T) {
	db, id, hop := validatorFixture(t)
	const tag = `"opaque,v1"`
	if err := db.SaveValidator(id, validatorKey, tag, hop); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveValidator(id, validatorKey, `"duplicate"`, hop); err == nil {
		t.Fatal("validator overwritten")
	}
	if err := db.SaveValidator(id+1, validatorKey, tag, hop); err == nil {
		t.Fatal("missing page accepted")
	}
	// A broken unrelated document must not be decoded during this lookup.
	if _, err := db.Conn().Exec("UPDATE saved_pages SET indexing_json='not-json' WHERE normalized_url<>?", validatorKey); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, reader := range []*DB{db, ro} {
		v, err := reader.Validator(id, validatorKey)
		if err != nil || v == nil || v.Tag != tag || !reflect.DeepEqual(v.Hop, hop) {
			t.Fatalf("unexpected validator: %+v %v", v, err)
		}
		p := v.Page
		if p.ID == 0 || p.RunID != id || p.NormalizedURL != validatorKey || p.Title != "A title" || p.H1Count != 1 || len(p.H2) != 2 || len(p.H3) != 1 ||
			p.Passages == nil || len(p.Passages.Items) != 1 || p.Passages.Items[0].Text != p.MainText || p.Indexing == nil || p.Indexing.Locale == nil || len(p.Indexing.Canonicals) != 1 || p.Indexing.Canonicals[0].URL != validatorKey {
			t.Fatalf("incomplete facts %+v", p)
		}
		if len(v.Links) != 3 || v.Links[0].ID != v.Links[2].ID || v.Links[1].Placement != "footer" {
			t.Fatalf("lost link occurrences %+v", v.Links)
		}
		for i, text := range []string{"First", "Second", "Third"} {
			if v.Links[i].AnchorText != text || v.Links[i].IsInternal != (i != 1) {
				t.Fatalf("wrong link order %+v", v.Links)
			}
		}
		if other, err := reader.Validator(id+1, validatorKey); err != nil || other != nil {
			t.Fatal("cross-run match")
		}
		if other, err := reader.Validator(id, "https://example.test/a/b/?q=1&q=2"); err != nil || other != nil {
			t.Fatal("collapsed encoded slash")
		}
	}
}

func TestValidatorStorageRejectsInvalidTagAndHop(t *testing.T) {
	db, id, hop := validatorFixture(t)
	for _, tag := range []string{"", `""`, `W/"one"`, `"one","two"`, `"text with spaces"`, `"é"`, `"quote""`, "\"x\r\ny\"", `"` + strings.Repeat("x", 255) + `"`} {
		if err := db.SaveValidator(id, validatorKey, tag, hop); err == nil {
			t.Fatalf("accepted %q", tag)
		}
	}
	for _, mutate := range []func(*seo.ResponseHop){
		func(h *seo.ResponseHop) { h.RequestURL = "https://other.example/" },
		func(h *seo.ResponseHop) { h.RequestURL = "https://user:pass@example.test/a%2Fb/?q=1&q=2" },
		func(h *seo.ResponseHop) { h.StatusCode = 304 },
		func(h *seo.ResponseHop) { h.Sequence = 2 },
		func(h *seo.ResponseHop) { h.Truncated = true },
		func(h *seo.ResponseHop) { h.Conditional = true },
		func(h *seo.ResponseHop) { h.ContentType = "application/json" },
	} {
		invalid := hop
		mutate(&invalid)
		if err := db.SaveValidator(id, validatorKey, `"v1"`, invalid); err == nil {
			t.Fatalf("invalid hop accepted %+v", invalid)
		}
	}
	if err := db.SaveValidator(id, validatorKey, `"`+strings.Repeat("x", 254)+`"`, hop); err != nil {
		t.Fatal(err)
	}
}

func TestValidatorStorageDeclinesIncompleteSources(t *testing.T) {
	for _, stmt := range []string{
		"DROP TABLE page_validators",
		"DROP TABLE link_occurrences",
		"DROP TABLE page_passages",
		"DELETE FROM page_passages",
		"UPDATE saved_pages SET indexing_json=NULL",
		"DELETE FROM link_occurrences WHERE position=2",
		"DELETE FROM link_occurrences WHERE position=3",
		"UPDATE links SET target_url='" + normalize.Redact("https://outside.example/?token=example") + "' WHERE is_internal=0",
	} {
		t.Run(stmt, func(t *testing.T) {
			db, id, hop := validatorFixture(t)
			if err := db.SaveValidator(id, validatorKey, `"v1"`, hop); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Conn().Exec(stmt); err != nil {
				t.Fatal(err)
			}
			if v, err := db.Validator(id, validatorKey); err != nil || v != nil {
				t.Fatalf("expected full fetch fallback %+v %v", v, err)
			}
		})
	}
}

func TestValidatorStorageDetectsDamagedEvidence(t *testing.T) {
	for _, stmt := range []string{
		"UPDATE page_validators SET etag='invalid'",
		"UPDATE page_validators SET page_id=(SELECT max(id) FROM saved_pages)",
		"UPDATE page_validators SET hop_json='{}'",
		"UPDATE page_validators SET digest='invalid'",
		"UPDATE saved_pages SET title='other'",
		"UPDATE saved_pages SET raw_url='https://different.example/'",
		"UPDATE page_passages SET payload_json='{}'",
		"UPDATE link_occurrences SET anchor_text='edited'",
		"UPDATE link_occurrences SET position=1 WHERE position=2",
		"UPDATE links SET target_url='file:///local' WHERE is_internal=0",
		"UPDATE links SET target_domain='example.test' WHERE is_internal=0",
	} {
		t.Run(stmt, func(t *testing.T) {
			db, id, hop := validatorFixture(t)
			if err := db.SaveValidator(id, validatorKey, `"v1"`, hop); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Conn().Exec(stmt); err != nil {
				t.Fatal(err)
			}
			if v, err := db.Validator(id, validatorKey); err == nil || v != nil {
				t.Fatalf("accepted damaged validator %+v %v", v, err)
			}
		})
	}
}
