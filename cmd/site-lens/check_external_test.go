package main_test

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// TestCheckExternal exercises the exit contract a CI runner actually sees.
// The checks use only the binary's public commands and close both HTTP
// origins after capture. No test imports the evaluator or opens SQLite.
func TestCheckExternal(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "site-lens")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	t.Run("build version", func(t *testing.T) {
		info, err := buildinfo.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		want := info.Main.Version
		if want == "" || want == "(devel)" {
			want = "dev"
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					want = setting.Value
				}
			}
		}
		out, err := exec.Command(binary, "version").CombinedOutput()
		if err != nil || !strings.Contains(string(out), want) {
			t.Fatalf("got %q (%v), want %s", out, err, want)
		}
	})
	db := filepath.Join(dir, "fixture.db")
	missing := filepath.Join(dir, "missing.db")
	contract := filepath.Join(dir, "release.json")
	var prodExcluded atomic.Bool
	var requests atomic.Int32
	origin := func(preview bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			switch r.URL.Path {
			case "/robots.txt":
				fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			case "/llms.txt":
				fmt.Fprint(w, "# Fixture")
			case "/", "/guide":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				if r.URL.Path == "/" && (preview || prodExcluded.Load()) {
					w.Header().Set("X-Robots-Tag", "noindex")
				}
				fmt.Fprintf(w, `<!doctype html><html lang="en"><head><title>Release fixture %s</title><link rel="canonical" href="%s"></head><body><main><h1>Sample</h1><a href="/guide">Guide</a></main></body></html>`, r.URL.Path, r.URL.Path)
			default:
				http.NotFound(w, r)
			}
		}))
	}
	prod, preview := origin(false), origin(true)
	t.Cleanup(prod.Close)
	t.Cleanup(preview.Close)
	crawl := func(origin string, limit int, extra ...string) {
		t.Helper()
		args := []string{"--db", db, "crawl", "run", origin + "/", "--revision", "abc", "--max-urls", strconv.Itoa(limit), "--depth", "1", "--delay", "0"}
		cmd := exec.Command(binary, append(args, extra...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("capture: %v\n%s", err, out)
		}
	}
	crawl(prod.URL, 2) // 1 baseline
	crawl(prod.URL, 2) // 2 same release
	prodExcluded.Store(true)
	crawl(prod.URL, 2)    // 3 accidental production exclusion
	crawl(preview.URL, 2) // 4 expected preview exclusion
	prodExcluded.Store(false)
	crawl(prod.URL, 1) // 5 critical guide is known but unvisited
	filterConfig := filepath.Join(dir, "filters.json")
	if err := os.WriteFile(filterConfig, []byte(`{"crawl":{"filters":{"exclude":[{"type":"path","pattern":"/guide"}]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	crawl(prod.URL, 1, "--config", filterConfig) // 6 saved settings must explain the missing guide
	if err := os.Remove(filterConfig); err != nil {
		t.Fatal(err)
	}
	invalidConfig := filepath.Join(dir, "typo.json")
	if err := os.WriteFile(invalidConfig, []byte(`{"crawl":{"max_ursl":1}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"--config", invalidConfig}, {"--not-a-real-crawl-flag"}, {"--revision", "invalid revision"}, {"--max-urls", "2"}} {
		n := requests.Load()
		args := []string{"--db", db, "crawl", "run", prod.URL + "/", "--max-urls", "1", "--delay", "0"}
		out, err := exec.Command(binary, append(args, bad...)...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || requests.Load() != n {
			t.Fatalf("invalid crawl options %v should fail before network access, got %v\n%s", bad, err, out)
		}
	}
	prod.Close()
	preview.Close()

	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := read(db)
	const home = `{"path":"/","family":"main","owner":"web","visibility":"public"}`
	const guide = `{"path":"/guide","family":"guide","owner":"docs","visibility":"public"}`
	const previewHome = `{"path":"/","family":"main","owner":"web","visibility":"public","allowed_differences":["preview_noindex"]}`
	release := func(env, target, routes, waiver string) string {
		return fmt.Sprintf(`{"version":1,"base_origin":%q,"target_origin":%q,"environment":%q,"source_revision":"abc","minimum_coverage_percent":100,"routes":[%s],"waivers":[%s]}`, prod.URL, target, env, routes, waiver)
	}
	waiver := func(expiry string) string {
		return fmt.Sprintf(`{"path":"/","code":"public_noindex","owner":"web","reason":"Temporary test exception","expires":%q}`, expiry)
	}
	production := release("production", prod.URL, home, "")
	lowMinimum := strings.Replace(release("production", prod.URL, home+","+guide, ""), `"minimum_coverage_percent":100`, `"minimum_coverage_percent":50`, 1)
	optional := strings.Replace(lowMinimum, `"path":"/guide"`, `"path":"/guide","optional":true`, 1)
	type testCase struct {
		name        string
		target      int
		input       string
		dbPath      string
		wantExit    int
		wantVerdict string
		extra       []string
	}
	for _, test := range []testCase{
		{"unchanged", 2, production, db, 0, "pass", nil},
		{"re-evaluate", 2, production, db, 0, "pass", []string{"--re-eval"}},
		{"production noindex", 3, production, db, 2, "regression", nil},
		{"expected preview noindex", 4, release("preview", preview.URL, previewHome, ""), db, 0, "pass", nil},
		{"expired waiver", 3, release("production", prod.URL, home, waiver("2000-01-01")), db, 2, "regression", nil},
		{"active waiver", 3, release("production", prod.URL, home, waiver("9999-12-31")), db, 0, "pass", nil},
		{"critical unobserved route", 5, release("production", prod.URL, home+","+guide, ""), db, 3, "incomplete", nil},
		{"critical despite sufficient percentage", 5, lowMinimum, db, 3, "incomplete", nil},
		{"critical route filtered", 6, lowMinimum, db, 3, "incomplete", nil},
		{"optional threshold met", 5, optional, db, 0, "pass", nil},
		{"optional threshold missed", 5, strings.Replace(optional, `"minimum_coverage_percent":50`, `"minimum_coverage_percent":51`, 1), db, 3, "incomplete", nil},
		{"capped but cohort complete", 5, production, db, 0, "pass", nil},
		{"mismatched filters with complete cohort", 6, production, db, 3, "incomplete", nil},
		{"configuration typo", 2, production, db, 1, "execution_error", []string{"--config", invalidConfig}},
		{"wrong revision", 2, strings.Replace(production, `"abc"`, `"another-commit"`, 1), db, 3, "incomplete", nil},
		{"missing database", 2, production, missing, 1, "execution_error", nil},
		{"duplicate key", 2, `{"version":2,` + production[1:], db, 1, "execution_error", nil},
		{"unknown field", 2, `{"waive_all":true,` + production[1:], db, 1, "execution_error", nil},
		{"production disallows preview exceptions", 3, release("production", prod.URL, previewHome, ""), db, 1, "execution_error", nil},
		{"unknown flag", 2, production, db, 1, "execution_error", []string{"--not-a-check-option"}},
		{"duplicate target", 2, production, db, 1, "execution_error", []string{"--target", "3"}},
		{"read-only cannot be disabled", 2, production, db, 1, "execution_error", []string{"--read-only=false"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			write(contract, test.input)
			args := []string{"--db", test.dbPath, "check", "--base", "1", "--target", strconv.Itoa(test.target), "--contract", contract}
			cmd := exec.Command(binary, append(args, test.extra...)...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			var result struct {
				Verdict         string `json:"verdict"`
				UnknownCritical int    `json:"unknown_critical"`
				Target          struct {
					Settings struct {
						Revision     string `json:"source_revision"`
						ExcludeRules int    `json:"exclude_rules"`
						FilterDigest string `json:"filter_digest"`
					} `json:"settings"`
				} `json:"target"`
				Waived  int               `json:"waived_findings"`
				Expired []json.RawMessage `json:"expired_waivers"`
				Groups  []struct {
					Code     string `json:"code"`
					Family   string `json:"family"`
					Owner    string `json:"owner"`
					Affected int    `json:"affected_routes"`
					Eligible int    `json:"eligible_routes"`
				} `json:"groups"`
			}
			if decodeErr := json.Unmarshal(stdout, &result); decodeErr != nil || code != test.wantExit || result.Verdict != test.wantVerdict {
				t.Fatalf("expected %s/%d, got %q/%d, JSON error %v\nstdout %s\nstderr %s", test.wantVerdict, test.wantExit, result.Verdict, code, decodeErr, stdout, stderr.String())
			}
			if strings.HasPrefix(test.name, "critical ") && result.UnknownCritical != 1 {
				t.Fatalf("missing critical route count: %s", stdout)
			}
			if !strings.HasPrefix(test.name, "critical ") && result.UnknownCritical != 0 {
				t.Fatalf("unexpected unknown critical route: %s", stdout)
			}
			if test.target == 6 && (result.Target.Settings.Revision != "abc" || result.Target.Settings.ExcludeRules != 1 || result.Target.Settings.FilterDigest == "") {
				t.Fatalf("missing filter and revision evidence: %s", stdout)
			}
			if test.name == "active waiver" && result.Waived != 1 || test.name == "expired waiver" && (len(result.Expired) != 1 || result.Waived != 0) {
				t.Fatalf("waiver accounting: %s", stdout)
			}
			if test.name == "production noindex" && (len(result.Groups) != 1 || result.Groups[0].Code != "public_noindex" || result.Groups[0].Family != "main" || result.Groups[0].Owner != "web" || result.Groups[0].Affected != 1 || result.Groups[0].Eligible != 1) {
				t.Fatalf("missing release ownership or denominator: %s", stdout)
			}
		})
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing database was created: %v", err)
	}
	write(contract, production)
	outPath := filepath.Join(dir, "decision.json")
	args := []string{"--db", db, "check", "--base", "1", "--target", "2", "--contract", contract, "--out", outPath}
	if out, err := exec.Command(binary, args...).CombinedOutput(); err != nil {
		t.Fatalf("write decision: %v %s", err, out)
	}
	info, err := os.Stat(outPath)
	if err != nil || info.Mode().Perm()&0077 != 0 || !json.Valid(read(outPath)) {
		t.Fatalf("expected an owner-only JSON decision file: %v %v", info, err)
	}
	write(outPath, "keep this file")
	if err := exec.Command(binary, args...).Run(); err == nil || string(read(outPath)) != "keep this file" {
		t.Fatalf("existing output changed: %v", err)
	}
	md, err := exec.Command(binary, "--db", db, "check", "--base", "1", "--target", "3", "--contract", contract, "--format", "markdown").Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !bytes.Contains(md, []byte("regression")) || !bytes.Contains(md, []byte("public_noindex")) {
		t.Fatalf("markdown verdict or exit status disagrees with JSON: %v %s", err, md)
	}
	if !bytes.Equal(before, read(db)) {
		t.Fatal("check changed the local database")
	}
}
