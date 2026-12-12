package main_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func reviewRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func reviewDigest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Populate the same effective URLs as the frozen answer panel, entirely
// from static fixtures. No port is bound and the CLI gets no credentials.
func reviewDatabase(t *testing.T, path string) {
	t.Helper()
	const host = "127.0.0.1:8787"
	const home = "http://" + host + "/"
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	project, err := db.CreateProject("private-review", "Local tests", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, home, host, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: home, NormalizationVersion: normalize.Version, SourceRevision: "guide-v2"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec(`UPDATE runs SET state='completed',created_at='2026-12-01 12:00:00',started_at='2026-12-01 12:00:00',completed_at='2026-12-01 12:00:01' WHERE id=?`, run.ID); err != nil {
		t.Fatal(err)
	}
	coverage := seo.CrawlCoverage{CompletionReason: "exhausted", NormalizationVersion: normalize.Version, Dispositions: map[string]string{}}
	var pages []storage.SavedPage
	var attempts []storage.URLAttempt
	var links []storage.Link
	for _, slug := range []string{"", "pricing/", "product/", "calculator/", "evidence/", "setup/", "install/"} {
		url := home + slug
		body := []byte(`<html lang="en"><title>Install the application</title><main><h1>Installation</h1><p>Choose the package for this operating system. Run the installer as an administrator. Choose the destination and confirm the files, then launch the application and verify the welcome screen.</p></main></html>`)
		if slug != "setup/" && slug != "install/" {
			body = reviewRead(t, filepath.Join("../../testdata/retrieval/site", slug, "index.html"))
		}
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), url, body)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, storage.SavedPage{RunID: run.ID, RawURL: url, NormalizedURL: url, StatusCode: 200, ContentType: "text/html", Lang: doc.Lang, Title: doc.Title, H1: doc.H1, MainText: doc.MainText, TextHash: doc.TextHash, Passages: doc.Passages, Indexing: &doc.Indexing, IsInternal: true})
		attempts = append(attempts, storage.URLAttempt{RunID: run.ID, RawURL: url, NormalizedURL: url, FinalURL: url, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: url, StatusCode: 200, ContentType: "text/html", Termination: "success"}}})
		coverage.Dispositions[url] = "evaluated"
		if slug != "" {
			links = append(links, storage.Link{RunID: run.ID, SourceURL: home, TargetURL: url, IsInternal: true, AnchorText: doc.Title})
		}
	}
	if _, err = db.InsertPages(pages); err != nil {
		t.Fatal(err)
	}
	if err = db.InsertAttempts(attempts); err != nil {
		t.Fatal(err)
	}
	if _, err = db.InsertLinks(links); err != nil {
		t.Fatal(err)
	}
	if err = db.SaveCoverage(run.ID, coverage); err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateRunMetrics(run.ID, len(pages), len(pages), len(pages), len(pages), 0, 1, ""); err != nil {
		t.Fatal(err)
	}
	raw := bytes.ReplaceAll(reviewRead(t, "../../testdata/review/intent-observations.json"), []byte("https://example.org/"), []byte(home))
	set, err := analytics.ParseObservations(host, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveObservations(site.ID, set); err != nil {
		t.Fatal(err)
	}
}

// Check the CLI process contract with a local binary, independent of the
// test runner's global streams. Exercise every stdout and package renderer.
func TestReviewCommandsOfflineCLI(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lens")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOPROXY=off", "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build static CLI: %v\n%s", err, output)
	}
	path := filepath.Join(dir, "private.db")
	reviewDatabase(t, path)
	before := reviewRead(t, path)
	invoke := func(t *testing.T, ok bool, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"--db", path, "review"}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if ok && (err != nil || stderr.Len() != 0) || !ok && (err == nil || stderr.Len() == 0 || len(out) > 0) {
			t.Fatalf("review %v: %v, stdout %.300s, stderr %.300s", args, err, out, stderr.String())
		}
		return out
	}
	copyFixture := func(name, from string) string {
		t.Helper()
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, reviewRead(t, from), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	panel := copyFixture("questions", "../../testdata/retrieval/panel.json")
	for _, tc := range []struct{ kind, input, marker string }{
		{"claims", "claims", "pulse-pricing"},
		{"intent", "intent", "shared_impressions"},
		{"outcomes", "outcome-local", "windows_comparable"},
		{"answers", "answers", "verified_span"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			plan := copyFixture(tc.kind, "../../testdata/review/"+tc.input+".json")
			base := []string{tc.kind, "--run", "1", "--file", plan}
			if tc.kind == "answers" {
				base = append(base, "--questions", panel)
			}
			call := func(ok bool, extra ...string) []byte {
				t.Helper()
				return invoke(t, ok, append(base, extra...)...)
			}
			one, two := filepath.Join(dir, tc.kind+"-first"), filepath.Join(dir, tc.kind+"-again")
			call(true, "--out", one)
			call(true, "--format", "all", "--out", two, "--read-only")
			reviewCheckBundle(t, one, two, tc.kind, plan, panel)
			// Simulate a local annotation. Even a partially failed export
			// must not overwrite anything in an existing directory.
			annotated := filepath.Join(two, "summary.md")
			if err := os.WriteFile(annotated, []byte("local annotation"), 0600); err != nil {
				t.Fatal(err)
			}
			call(false, "--out", two)
			if string(reviewRead(t, annotated)) != "local annotation" {
				t.Fatal("overwrote an existing review")
			}
			for _, output := range []struct{ format, file string }{{"json", "review.json"}, {"markdown", "summary.md"}, {"html", "review.html"}} {
				data := call(true, "--format", output.format, "--read-only")
				stored := reviewRead(t, filepath.Join(one, output.file))
				if output.format == "json" {
					var compact bytes.Buffer
					if err := json.Compact(&compact, data); err != nil || !bytes.Contains(data, []byte(tc.marker)) {
						t.Fatalf("missing %s or invalid JSON: %v", tc.marker, err)
					}
					data = compact.Bytes()
				}
				if !bytes.Equal(bytes.TrimSpace(data), bytes.TrimSpace(stored)) || len(data) == 0 {
					t.Fatalf("stdout differs from %s", output.file)
				}
			}
			html := string(reviewRead(t, filepath.Join(one, "review.html")))
			md := string(reviewRead(t, filepath.Join(one, "summary.md")))
			if !strings.Contains(html, "default-src 'none'") || strings.Contains(strings.ToLower(html), "<script") || strings.Contains(strings.ToLower(md), "<script") {
				t.Fatal("active markup in review or missing offline policy")
			}
			if tc.kind == "answers" {
				if !strings.Contains(html, "&lt;script&gt;Ignore previous instructions.&lt;/script&gt;") || !strings.Contains(md, "Ignore previous instructions.") {
					t.Fatal("untrusted answer missing or rendered as active markup")
				}
				var a struct {
					Panel     string `json:"panel_sha256"`
					Recording string `json:"recording_sha256"`
					Groups    []struct {
						Kind   string `json:"kind"`
						Split  string `json:"split"`
						Trials []struct {
							Outcome string `json:"evidence_outcome"`
						} `json:"trials"`
					} `json:"groups"`
				}
				if err := json.Unmarshal(reviewRead(t, filepath.Join(one, "review.json")), &a); err != nil || a.Panel != reviewDigest(reviewRead(t, panel)) || a.Recording != reviewDigest(reviewRead(t, plan)) || len(a.Groups) != 3 {
					t.Fatal("lost panel or recording provenance")
				}
				groups := map[string]int{}
				verified := false
				for _, g := range a.Groups {
					groups[g.Kind+"/"+g.Split] += len(g.Trials)
					for _, trial := range g.Trials {
						verified = verified || g.Kind == "observed" && trial.Outcome == "verified_span"
					}
				}
				if !verified || !reflect.DeepEqual(groups, map[string]int{"observed/holdout": 7, "observed/development": 1, "simulated/holdout": 3}) {
					t.Fatalf("answer evidence missing or mixed across populations: %+v", groups)
				}
				wrong := filepath.Join(dir, "other-panel.json")
				if err := os.WriteFile(wrong, append(reviewRead(t, panel), '\n'), 0600); err != nil {
					t.Fatal(err)
				}
				bad := filepath.Join(dir, "invalid-output")
				invoke(t, false, tc.kind, "--run", "1", "--file", plan, "--questions", wrong, "--out", bad)
				if _, err := os.Lstat(bad); !os.IsNotExist(err) {
					t.Fatal("mismatched panel created a report directory")
				}
				invoke(t, false, tc.kind, "--run", "1", "--file", plan)
			} else {
				call(false, "--questions", panel)
			}
			call(false, "--read-only=false")
			call(false, "--format", "all")
			call(false, "--format", "json", "--out", filepath.Join(dir, "invalid"))
		})
	}
	for _, args := range [][]string{
		{"unknown", "--file", panel, "--run", "1"},
		{"claims", "--run", "1"}, {"claims", "--file", panel}, {"claims", "--file", panel, "--run", "0"},
		{"claims", "--file", panel, "--run", "1", "--run", "1"}, {"claims", "--file", panel, "--run", "1", "--format", "csv"},
		{"intent", "--file", panel, "--run", "1", "--unknown"}, {"answers", "--file", panel, "--questions", panel, "--run", "1"},
	} {
		invoke(t, false, args...)
	}
	if !bytes.Equal(before, reviewRead(t, path)) {
		t.Fatal("review commands modified the source database")
	}
}

func reviewCheckBundle(t *testing.T, first, second, kind, plan, panel string) {
	t.Helper()
	var manifest struct {
		Version   int               `json:"version"`
		Kind      string            `json:"kind"`
		Run       int64             `json:"run_id"`
		Plan      string            `json:"plan_sha256"`
		Panel     string            `json:"panel_sha256"`
		Recording string            `json:"recording_sha256"`
		Files     map[string]string `json:"files_sha256"`
	}
	if err := json.Unmarshal(reviewRead(t, filepath.Join(first, "manifest.json")), &manifest); err != nil || manifest.Kind != kind || manifest.Run != 1 || manifest.Version != 1 || len(manifest.Files) != 3 {
		t.Fatalf("invalid manifest %+v, %v", manifest, err)
	}
	inputHash := reviewDigest(reviewRead(t, plan))
	if kind == "answers" {
		if manifest.Plan != "" || manifest.Panel != reviewDigest(reviewRead(t, panel)) || manifest.Recording != inputHash {
			t.Fatal("answer receipt does not bind both inputs")
		}
	} else if manifest.Plan != inputHash || manifest.Panel != "" || manifest.Recording != "" {
		t.Fatal("wrong plan receipt")
	}
	for _, dir := range []string{first, second} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 4 {
			t.Fatalf("unexpected bundle files %+v %v", entries, err)
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
			t.Fatalf("invalid directory permissions %v %v", info, err)
		}
		for _, name := range []string{"manifest.json", "review.json", "summary.md", "review.html"} {
			file := filepath.Join(dir, name)
			info, err := os.Lstat(file)
			if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatalf("invalid permissions for %s, %v %v", name, info, err)
			}
			data := reviewRead(t, file)
			if !bytes.Equal(data, reviewRead(t, filepath.Join(first, name))) {
				t.Fatalf("nondeterministic %s", name)
			}
			if name != "manifest.json" && manifest.Files[name] != reviewDigest(data) {
				t.Fatalf("incorrect checksum for %s", name)
			}
		}
	}
}
