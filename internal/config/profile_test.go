package config

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const simpleProfile = `{"version":1,"id":"custom","revision":"1.0","owner":"Editors","effective":"2026-01-01","expires":"2029-01-01","templates":[{"id":"docs","path_prefix":"/docs/","intent":"public","checks":["title","description"]}]}`

func TestProfileRejectsConflictsAndCode(t *testing.T) {
	for _, edit := range [][2]string{
		{`"version":1`, `"version":2`}, {`"version":1`, `"version":1,"version":1`}, {`"version":1`, `"VERSION":1`},
		{`"owner":"Editors"`, `"owner":null`}, {"Editors", "<script>"}, {"Editors", "https://example.org/file"},
		{"2029-01-01", "2025-01-01"}, {"2029-01-01", "2029-02-29"},
		{"description", "title"}, {"description", "not_a_check"}, {"description", "locale"}, {"description", "entity_types"},
		{"description", "permanent_redirect"}, {"public", "redirect"},
		{"/docs/", "//other.test/"}, {"/docs/", "/docs/../"}, {"/docs/", "/docs/%2E%2E"}, {"/docs/", "/docs/?token=private"}, {"/docs/", "/docs/?print=1"},
		{`"path_prefix":`, `"path":"/docs/a","path_prefix":`}, {`"path_prefix":`, `"path":"","path_prefix":`},
		{`"checks":`, `"code":"local.mjs","checks":`}, {`"checks":`, `"$ref":"https://example.org/data","checks":`},
		{`"checks":`, `"evidence":{"snippet":"restricted"},"checks":`}, {`"checks":`, `"locales":["en"],"checks":`},
		{`"templates":`, `"variants":[{"path":"/docs/x","canonical":"/docs/y","reason":"test"}],"templates":`},
		{`"templates":`, `"exceptions":[{"path":"/else","check":"title","owner":"Editors","expires":"2027-01-01","reason":"Archived"}],"templates":`},
		{`"templates":`, `"exceptions":[{"path":"/docs/x","check":"intent","owner":"Editors","expires":"2027-01-01","reason":"Archived"}],"templates":`},
	} {
		input := strings.Replace(simpleProfile, edit[0], edit[1], 1)
		if _, err := ParseProfile([]byte(input)); err == nil {
			t.Errorf("accepted invalid edit %q", edit)
		}
	}
	for _, raw := range []string{simpleProfile + "{}", strings.Repeat(" ", MaxProfileBytes) + simpleProfile} {
		if _, err := ParseProfile([]byte(raw)); err == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
}

func TestProfileSelectionDatesAndNormalizedConflicts(t *testing.T) {
	p, err := ParseProfile([]byte(simpleProfile))
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []string{"2026-01-01", "2028-12-31"} {
		if err := ValidateProfileDate(p, day); err != nil {
			t.Fatal(err)
		}
	}
	for _, day := range []string{"2025-12-31", "2029-01-01", "invalid"} {
		if err := ValidateProfileDate(p, day); err == nil {
			t.Errorf("invalid date %s", day)
		}
	}
	exact := seo.ProfileTemplate{ID: "print", Path: "/docs/café/a%2fb?print=yes", Intent: "excluded", Checks: []string{"title"}}
	deep := seo.ProfileTemplate{ID: "fr", Prefix: "/docs/café/", Intent: "public", Checks: []string{"locale"}, Locales: []string{"fr-ca"}}
	p.Templates = append(p.Templates, exact, deep)
	if err := ValidateProfile(p); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/docs/caf%C3%A9/a%2Fb?print=yes": "print", "/docs/caf%C3%A9/a/b?print=yes": "fr", "/docs/overview": "docs", "/docs": "docs"} {
		if got := ProfileTemplateFor(p, path); got == nil || got.ID != want {
			t.Errorf("%s selected %+v", path, got)
		}
	}
	if ProfileTemplateFor(p, "/docstring") != nil {
		t.Fatal("crossed path boundary")
	}
	deep.ID = "fr2"
	deep.Prefix = "/docs/caf%c3%a9"
	p.Templates = append(p.Templates, deep)
	if err := ValidateProfile(p); err == nil {
		t.Fatal("duplicate normalized selector")
	}
}

func TestProfileSchemaMatchesTypesAndChecks(t *testing.T) {
	type object struct {
		Additional *bool                      `json:"additionalProperties"`
		Properties map[string]json.RawMessage `json:"properties"`
		Enum       []string                   `json:"enum"`
	}
	var schema struct {
		object
		Defs map[string]object `json:"$defs"`
	}
	raw, err := os.ReadFile("../../docs/schemas/profile-v1.schema.json")
	if err != nil || json.Unmarshal(raw, &schema) != nil {
		t.Fatal("invalid profile schema", err)
	}
	if !slices.Equal(schema.Defs["check"].Enum, profileChecks) {
		t.Fatal("profile schema and available checks differ")
	}
	for name, sample := range map[string]any{"": seo.SiteProfile{}, "template": seo.ProfileTemplate{}, "evidence": seo.ProfileEvidence{}, "variant": seo.ProfileVariant{}, "exception": seo.ProfileException{}} {
		obj := schema.Defs[name]
		if name == "" {
			obj = schema.object
		}
		typ := reflect.TypeOf(sample)
		if obj.Additional == nil || *obj.Additional || len(obj.Properties) != typ.NumField() {
			t.Fatalf("schema %s differs from %s", name, typ.Name())
		}
		for i := range typ.NumField() {
			key, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if _, ok := obj.Properties[key]; !ok {
				t.Errorf("missing property %s.%s", name, key)
			}
		}
	}
}
