package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestGraphProjectionCLIReadOnly(t *testing.T) {
	const preview = "http://127.0.0.1:48261"
	const public = "https://example.org"
	dir := t.TempDir()
	file := filepath.Join(dir, "test.db")
	db, err := storage.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("preview", "Preview", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, preview+"/", "127.0.0.1:48261", "")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: preview + "/", NormalizationVersion: normalize.Version})
	if err != nil {
		t.Fatal(err)
	}
	record, err := db.CreateRun(site.ID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetRunState(record.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCoverage(record.ID, seo.CrawlCoverage{CompletionReason: "exhausted", NormalizationVersion: normalize.Version}); err != nil {
		t.Fatal(err)
	}
	var pages []storage.SavedPage
	var links []storage.Link
	for i := range 53 {
		path := "/"
		if i > 0 {
			path = fmt.Sprintf("/entry/%02d", i)
			links = append(links, storage.Link{RunID: record.ID, SourceURL: preview + "/", TargetURL: public + path, AnchorText: "<script> | sample", Placement: "body"})
		}
		pages = append(pages, storage.SavedPage{RunID: record.ID, NormalizedURL: preview + path, RawURL: preview + path, StatusCode: 200, ContentType: "text/html"})
	}
	if _, err := db.InsertPages(pages); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertLinks(links); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(p string) []byte {
		t.Helper()
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read(file)
	command := func(args ...string) error { return run(append([]string{"--db", file, "query", "--run", "1"}, args...)) }
	for _, args := range [][]string{
		{"--project-origin", public}, {"--graph", "--project-origin", public + "/"}, {"--graph", "--project-origin", public, "--simulate-links", "links.json"},
		{"--graph", "--project-origin", public, "--to", public + "/entry/01", "--limit", "1"},
		{"--graph", "--project-origin", public, "--entities"}, {"--graph", "--project-origin", public, "--project-origin", public},
	} {
		if err := command(args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	capture := func(args ...string) []byte {
		t.Helper()
		f, err := os.CreateTemp(dir, "cli-*")
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = f
		defer func() { os.Stdout = stdout }()
		if err := command(args...); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return read(f.Name())
	}
	ordinary := capture("--graph", "--format", "json")
	raw := capture("--graph", "--project-origin", public, "--format", "json")
	var result adapter.QueryResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	p := result.ProjectedGraph
	if p == nil || result.Graph != nil || len(p.Rows) != 53 || p.MappedPairs != 52 || p.Observed.Reachable != 1 || p.Projected.Reachable != 53 || result.TotalMatched != 53 {
		t.Fatalf("partial or incorrect projection %+v", p)
	}
	for _, format := range []string{"text", "markdown"} {
		out := string(capture("--graph", "--project-origin", public, "--to", public+"/entry/52", "--format", format))
		if !strings.Contains(out, "Hypothetical preview projection") || !strings.Contains(out, "mapped") || !strings.Contains(out, preview+"/entry/52") || strings.Contains(out, "<script>") {
			t.Fatalf("missing or unsafe output %q", out)
		}
	}
	if bytes.Contains(ordinary, []byte("projected_graph")) || !bytes.Equal(ordinary, capture("--graph", "--format", "json")) || !bytes.Equal(before, read(file)) {
		t.Fatal("projection changed ordinary evidence or the database")
	}
}
