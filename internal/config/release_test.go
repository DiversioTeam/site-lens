package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReleaseContractIsStrict(t *testing.T) {
	const valid = `{"version":1,"base_origin":"https://EXAMPLE.org:443/","target_origin":"https://example.org","environment":"production","minimum_coverage_percent":100,"routes":[{"path":"/","owner":"Web","family":"home","visibility":"public"}]}`
	path := filepath.Join(t.TempDir(), "contract.json")
	for _, tc := range []struct{ old, replace string }{
		{`"version":1`, `"version":1,"version":1`}, {`"version":1`, `"Version":1`}, {`"version":1`, `"version":2`},
		{`"path":"/"`, `"path":"//elsewhere.test/"`}, {`"path":"/"`, `"path":"/a/../b"`}, {`"path":"/"`, `"path":"/a?token=secret"`},
		{`"Web"`, `" \u001b"`}, {`"home"`, `"home","optional":null`}, {`"home"`, `"home","optionl":true`},
		{`"public"`, `"redirect"`}, {`"public"`, `"redirect","migration_target":"/"`},
		{`"public"`, `"public","allowed_differences":["preview_noindex"]`}, {`"production"`, `"preview"`},
		{`"https://example.org"`, `"https://example.org/path"`}, {`"https://example.org"`, `"https://user:pass@example.org"`},
		{"100", "0"}, {`"routes":`, `"source_revision":"two words","routes":`},
		{`"routes":`, `"waivers":[{"path":"/","code":"missing_title","owner":"me","reason":"test","expires":"2026-02-29"}],"routes":`},
		{"}]}", "}]} {}"},
	} {
		raw := strings.Replace(valid, tc.old, tc.replace, 1)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadReleaseContract(path); err == nil {
			t.Errorf("invalid input accepted: %s", raw)
		}
	}
	if err := os.WriteFile(path, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadReleaseContract(path)
	if err != nil || c.BaseOrigin != c.TargetOrigin {
		t.Fatalf("normalizing origins: %+v, %v", c, err)
	}
}

func TestConfigValidatesCrawlFilters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if _, err := Load(path); err == nil {
		t.Fatal("an explicit missing configuration disabled filters")
	}
	for _, raw := range []string{
		`null`, `{} {}`, `{"crawl":{"filters":{"exclude":[{"type":"function","pattern":"*"}]}}}`,
		`{"crawl":{"filters":{"exclude":[{"type":"path","pattern":""}]}}}`,
		`{"crawl":{"filters":{"include":[{"type":"path","pattern":"*","negate":true}]}}}`,
		`{"crawl":{"filters":{"exclude":[{"type":"path","pattern":"[","is_regex":true}]}}}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestReleaseExamplesAndSchema(t *testing.T) {
	for _, name := range []string{"production", "preview"} {
		if _, err := LoadReleaseContract(filepath.Join("..", "..", "testdata", "release", name+".json")); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "release-v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Defs["waiver"].Properties["code"].Enum; !slices.Equal(got, ReleaseControls()) {
		t.Fatalf("waiver schema drift: %v", got)
	}
}

func TestContractCountsEscapedRouteOnlyOnce(t *testing.T) {
	route := ReleaseRoute{Path: "/docs/a%2fb", Owner: "Web", Family: "docs", Visibility: "public"}
	other := route
	other.Path = "/docs/a%2Fb"
	c := ReleaseContract{Version: 1, BaseOrigin: "https://example.org", TargetOrigin: "https://example.org", Environment: "production", MinimumCoverage: 100, Routes: []ReleaseRoute{route, other}}
	if c.Validate() == nil {
		t.Error("counted the same observed path twice")
	}
	c.Routes = c.Routes[:1]
	c.Routes[0].Visibility = "redirect"
	c.Routes[0].MigrationTarget = other.Path
	if c.Validate() == nil {
		t.Error("accepted migration to the same escaped path")
	}
	c.Routes[0].MigrationTarget = "/docs/a/b"
	if err := c.Validate(); err != nil || c.Routes[0].Path != route.Path {
		t.Fatalf("encoded path and literal slash must stay distinct: %v", err)
	}
}
