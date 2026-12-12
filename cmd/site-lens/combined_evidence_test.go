package main_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Two language profiles share the same seed and browser plan. No worker
// exists. Closing the fixture and removing both configuration files before
// querying proves replay depends only on the individual run's saved facts.
func TestCombinedEvidenceCLI(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "site-lens")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	path := filepath.Join(dir, "runs.db")
	cfg := filepath.Join(dir, "settings.json")
	plan := filepath.Join(dir, "plan.json")
	worker := filepath.Join(dir, "missing-worker.mjs")
	for file, content := range map[string]string{
		cfg: `{"locale_profiles":{"english":{"accept_language":"en-CA,en;q=0.9"},"french":{"accept_language":"fr-CA,fr;q=0.9"}},
			"entity_profiles":[{"prefix":"/plans/","type":"offer","required":["price","availability"]}]}`,
		plan: `{"version":1,"max_pages":1,"path_prefixes":["/plans/"],"axe":true}`,
	} {
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"--db", path}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("command %v: %v\n%s\n%s", args, err, out, stderr.String())
		}
		return out
	}
	decode := func(dst any, args ...string) {
		t.Helper()
		out := run(append(args, "--format", "json", "--read-only")...)
		if err := json.Unmarshal(out, dst); err != nil {
			t.Fatalf("decode %v: %v\n%s", args, err, out)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	const en, fr = "en-CA,en;q=0.9", "fr-CA,fr;q=0.9"
	var documents atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/llms.txt":
			fmt.Fprint(w, "# Local fixture")
		case "/plans/":
			documents.Add(1)
			lang, title, copy := "en-CA", "Monthly service plans", "Basic costs CAD 18 per month."
			switch r.Header.Get("Accept-Language") {
			case en:
			case fr:
				lang, title, copy = "fr-CA", "Forfaits de service mensuels", "Le forfait Basic coûte 18 CAD par mois."
				w.Header().Set("X-Robots-Tag", "noindex")
			default:
				t.Errorf("unexpected Accept-Language %q", r.Header.Get("Accept-Language"))
			}
			w.Header().Set("Content-Language", lang)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="%s"><head><title>%s</title>
				<link rel="canonical" href="/plans/"><meta name="robots" content="index">
				<script type="application/ld+json">{"@context":"https://schema.org","@type":"Offer","name":"Basic","price":18,"priceCurrency":"CAD"}</script>
				<script>document.title="Browser-only title"</script></head>
				<body><main><h1>%s</h1><p>%s</p></main></body></html>`, lang, title, title, copy)
		default:
			t.Errorf("unexpected fixture request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	seed := server.URL + "/plans/"
	for _, profile := range []string{"english", "french"} {
		run("--config", cfg, "crawl", "run", seed, "--locale-profile", profile, "--render-plan", plan, "--render-worker", worker, "--max-urls", "1", "--delay", "0")
	}
	server.Close()
	for _, file := range []string{plan, cfg} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if documents.Load() != 2 {
		t.Fatalf("expected one HTTP page per profile, got %d", documents.Load())
	}
	before := read(path)
	var locales, entities, rendering adapter.QueryResult
	for _, test := range []struct {
		flag string
		dst  *adapter.QueryResult
	}{
		{"--locales", &locales}, {"--entities", &entities}, {"--render", &rendering},
	} {
		decode(test.dst, "query", "--run", "2", test.flag)
		if test.dst.TotalMatched != 1 || test.dst.RunID != 2 {
			t.Fatalf("%s missing page: %+v", test.flag, test.dst)
		}
	}
	l := locales.Locale
	if l == nil || l.Profile != "french" || l.AcceptLanguage != fr || len(l.Rows) != 1 || l.Rows[0].Declared != "fr-CA" || !slices.Equal(l.Rows[0].ContentLanguage, []string{"fr-CA"}) {
		t.Fatalf("locale evidence: %+v", l)
	}
	e := entities.Entities
	if e == nil || e.Coverage.Typed != 1 || len(e.Pages) != 1 || e.Pages[0].Locale != "fr-CA" || !e.Pages[0].PassagesObserved || !slices.ContainsFunc(e.Pages[0].Checks, func(check seo.EntityCheck) bool {
		return check.Layer == "owner" && slices.Contains(check.Missing, "availability")
	}) {
		t.Fatalf("entity profile or typed source missing: %+v", e)
	}
	r := rendering.Rendering
	if r == nil || r.Plan == nil || r.Plan.Locale != "fr-CA" || r.Unknown != 1 || r.Observed != 0 || len(r.Pages) != 1 {
		t.Fatalf("render evidence: %+v", r)
	}
	observation := r.Pages[0]
	if observation.URL != seed || observation.Reason != "worker_unavailable" || observation.After != nil || observation.Axe != nil || observation.Requests != 0 || observation.Before.NoIndex || observation.Before.Blocks != 1 || observation.Before.Title == "" {
		t.Fatalf("failed worker should retain only raw HTML signals: %+v", observation)
	}
	// The French response has a header exclusion and an explicit HTML index.
	// Neither the English run nor the source meta rule can inherit that header.
	for _, tc := range []struct {
		id, rule string
		want     int
	}{
		{"1", "x_robots_noindex", 0},
		{"2", "x_robots_noindex", 1},
		{"2", "noindex_robots_meta", 0},
	} {
		var q adapter.QueryResult
		decode(&q, "query", "--run", tc.id, "--issue", tc.rule)
		if q.TotalMatched != tc.want {
			t.Fatalf("run %s has %d findings for %s, want %d", tc.id, q.TotalMatched, tc.rule, tc.want)
		}
	}

	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range []string{"Monthly service plans", "Forfaits de service mensuels"} {
		pages, err := db.ListPages(int64(id + 1))
		if err != nil || len(pages) != 1 {
			t.Fatalf("page %d: %v %+v", id, err, pages)
		}
		p := pages[0]
		if p.Title != want || p.H1 != want || p.CanonicalURL != seed || p.RobotsMeta != "index" || strings.Contains(p.MainText, "Browser-only") || (id == 1 && p.TextHash != observation.Before.Text) {
			t.Fatalf("raw HTML changed: %+v", p)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "report")
	run("report", "generate", "--run", "2", "--out", outDir, "--read-only", "--re-eval")
	var snapshot report.ReportData
	if err := json.Unmarshal(read(filepath.Join(outDir, report.FileReportJSON)), &snapshot); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot.Locale, l) || !reflect.DeepEqual(snapshot.Entities, e) || !reflect.DeepEqual(snapshot.Rendering, r) || snapshot.Experience != nil || snapshot.Coverage.NoindexPages != 1 || snapshot.Coverage.SavedHTMLPages != 1 {
		t.Fatalf("offline report disagrees with query, header or source evidence: %+v %+v %+v %+v", snapshot.Locale, snapshot.Entities, snapshot.Rendering, snapshot.Coverage)
	}
	for _, file := range []string{report.FileSummaryMarkdown, report.FileTechnicalHTML, report.FileStakeholderHTML, report.FileManifestJSON} {
		body := string(read(filepath.Join(outDir, file)))
		if body == "" || strings.Contains(body, "Browser-only title") || strings.Contains(body, worker) || strings.Contains(body, "ZgotmplZ") {
			t.Errorf("invalid private output %s", file)
		}
		if file == report.FileTechnicalHTML {
			for _, view := range []string{`id="locales"`, `id="entities"`, `id="rendering"`, "worker_unavailable"} {
				if !strings.Contains(body, view) {
					t.Errorf("technical report missing %s", view)
				}
			}
		}
		if file == report.FileSummaryMarkdown {
			for _, section := range []string{"Languages and regional variants", "Structured entities and visible facts", "Source and browser comparison", "worker_unavailable"} {
				if !strings.Contains(body, section) {
					t.Errorf("Markdown report missing %s", section)
				}
			}
		}
	}
	var normal report.RunDiff
	decode(&normal, "compare", "--base", "1", "--target", "2")
	if normal.IncompatibleReason == "" || normal.OverallScoreDelta != nil {
		t.Fatalf("ordinary comparison should reject different profiles: %+v", normal)
	}
	var comparison seo.LocaleComparison
	decode(&comparison, "compare", "--base", "1", "--target", "2", "--locales")
	if comparison.BaseLanguage != en || comparison.TargetLanguage != fr || len(comparison.Rows) != 1 || comparison.Rows[0].URL != seed || comparison.Rows[0].After != "fr-CA" || comparison.Rows[0].Before != "en-CA" {
		t.Fatalf("wrong locale pair %+v", comparison)
	}
	for _, key := range []string{"html_language", "content_language", "text", "indexing"} {
		if !slices.Contains(comparison.Rows[0].Changes, key) {
			t.Errorf("locale diff missing %s: %+v", key, comparison.Rows[0])
		}
	}
	if !bytes.Equal(before, read(path)) {
		t.Fatal("read-only evidence review modified SQLite")
	}
}
