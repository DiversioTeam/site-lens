package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/review"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestDeskReviewAssignWaiveAndRetest(t *testing.T) {
	var requests atomic.Int32
	var hidden atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		case "/llms.txt":
			fmt.Fprint(w, "# Fixture")
			return
		case "/private-guide/":
			if hidden.Load() {
				w.Header().Set("X-Robots-Tag", "noindex")
			}
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html lang="en"><title>Sample public guide</title><link rel="canonical" href="%s"><main><h1>Guide</h1><a href="/private-guide/">Browse</a></main></html>`, r.URL.Path)
	}))
	defer server.Close()
	dir := t.TempDir()
	path := func(s string) string { return filepath.Join(dir, s) }
	invoke := func(args ...string) error { return run(append([]string{"--db", path("audit.db")}, args...)) }
	must := func(args ...string) {
		t.Helper()
		if err := invoke(args...); err != nil {
			t.Fatalf("%v failed: %v", args, err)
		}
	}
	save := func(name string, value any) {
		t.Helper()
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path(name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(path(name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	c := config.ReleaseContract{Version: 1, BaseOrigin: server.URL, TargetOrigin: server.URL, Environment: "production", MinimumCoverage: 100, SourceRevision: "v2", Routes: []config.ReleaseRoute{{Path: "/private-guide/", Visibility: "public", Owner: "Original owner", Family: "landing"}}}
	save("contract", c)
	save("inventory", map[string]any{"version": 1, "routes": []any{map[string]any{"url": "/private-guide/", "visibility": "public"}}})
	for i := 1; i <= 4; i++ {
		hidden.Store(i == 2)
		limit := "2"
		if i == 3 {
			limit = "1"
		}
		must("crawl", "run", server.URL+"/", "--inventory", path("inventory"), "--max-urls", limit, "--delay", "0", "--revision", fmt.Sprintf("v%d", i))
	}
	server.Close()
	calls := requests.Load()
	db, err := storage.OpenReadOnly(path("audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := review.Service{DB: db}
	if inv, err := svc.Inventory(2); err != nil || inv == nil {
		t.Fatalf("inventory %+v %v", inv, err)
	}
	if diff, err := svc.Compare(1, 2); err != nil || diff.ComparablePages != 2 {
		t.Fatalf("comparison %+v %v", diff, err)
	}
	r, _, err := evaluateCheck([]string{"--base", "1", "--target", "2", "--contract", path("contract")}, map[string]string{"db": path("audit.db")})
	if err != nil || r.Verdict != "regression" || len(r.Routes[0].Findings) != 1 {
		t.Fatalf("check %+v %v", r, err)
	}
	id := r.Routes[0].Findings[0].ID
	if id == "" || id != report.ReleaseControlID(server.URL, "/private-guide/", "public_noindex") {
		t.Fatalf("bad identity %q", id)
	}
	day := r.AsOf
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	expires := start.AddDate(0, 0, 5).Format(time.DateOnly)
	must("desk", "init", "--base", "1", "--as-of", day, "--contract", path("contract"), "--out", path("plan"))
	p, err := review.ParsePlan(read("plan"))
	if err != nil {
		t.Fatal(err)
	}
	p.Cohorts = []review.Cohort{{Name: "Top pages", Annotation: "Watch after release", Paths: []string{"/private-guide/"}}}
	save("tagged", p)
	original := read("tagged")
	must("review", "desk", "--run", "2", "--file", path("tagged"), "--out", path("bundle"))
	var view review.Desk
	if err := json.Unmarshal(read("bundle/review.json"), &view); err != nil || !reflect.DeepEqual(view.Decision, r) || len(view.Items) != 1 || view.Items[0].ID != id {
		t.Fatalf("disagreement %v %+v %+v", err, view.Decision, r)
	}
	for _, name := range []string{"bundle/review.html", "bundle/summary.md"} {
		raw := string(read(name))
		if !strings.Contains(raw, id) || !strings.Contains(raw, "Top pages") {
			t.Fatal("lost identity or cohort", name)
		}
	}
	must("desk", "assign", "--file", path("tagged"), "--run", "2", "--id", id, "--owner", "Local team", "--note", "<script>unsafe</script>", "--retest", "Inspect headers", "--out", path("assigned"))
	if err := invoke("desk", "assign", "--file", path("tagged"), "--run", "2", "--id", id, "--owner", "Other", "--note", "Note", "--retest", "Read", "--out", path("assigned")); err == nil {
		t.Fatal("overwrote plan")
	}
	must("desk", "explain", "--run", "2", "--file", path("assigned"), "--id", id)
	must("desk", "waive", "--file", path("assigned"), "--run", "2", "--id", id, "--owner", "Risk team", "--reason", "Documented transition", "--expires", expires, "--out", path("waived"))
	waived, err := review.ParsePlan(read("waived"))
	if err != nil {
		t.Fatal(err)
	}
	current, err := svc.Run(2)
	if err != nil {
		t.Fatal(err)
	}
	desk, err := svc.Build(current, read("waived"))
	if err != nil {
		t.Fatal(err)
	}
	if len(waived.Parent) != 64 || desk.Decision.Verdict != "pass" || desk.Items[0].State != "waived" || desk.Items[0].Owner != "Local team" || strings.Contains(string(review.HTML(desk)), "<script>unsafe") || !reflect.DeepEqual(read("tagged"), original) {
		t.Fatalf("assignment or override changed %+v", desk)
	}
	must("desk", "contract", "--file", path("waived"), "--out", path("effective"))
	rc, err := config.LoadReleaseContract(path("effective"))
	if err != nil || !reflect.DeepEqual(rc, waived.Contract) {
		t.Fatal("contract export drift")
	}
	waived.AsOf = expires
	save("expired", waived)
	expiry, err := svc.Build(current, read("expired"))
	if err != nil || expiry.Decision.Verdict != "regression" || !expiry.Items[0].Expired || expiry.Items[0].State != "open" {
		t.Fatalf("expiry %+v %v", expiry, err)
	}
	miss, _, err := svc.Retest(desk, id, 3, expires, "v3")
	if err != nil || miss.State != "unverified" {
		t.Fatal("missing route certified", miss, err)
	}
	wrong, _, err := svc.Retest(desk, id, 4, expires, "other")
	if err != nil || wrong.State != "unverified" {
		t.Fatal("wrong revision certified", wrong, err)
	}
	must("desk", "retest", "--file", path("expired"), "--run", "2", "--id", id, "--target", "4", "--revision", "v4", "--as-of", expires, "--out", path("retest"))
	latest, err := svc.Run(4)
	if err != nil {
		t.Fatal(err)
	}
	final, err := svc.Build(latest, read("retest"))
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Items) != 1 || final.Items[0].ID != id || final.Items[0].State != "verified" || final.Decision.Verdict != "pass" || len(final.Visits) != 3 || final.Visits[1].RunID != 2 {
		t.Fatalf("incorrect final %+v", final)
	}
	must("desk", "share", "--file", path("retest"), "--run", "4", "--out", path("redacted"))
	for _, file := range []string{"summary.json", "summary.md", "index.html"} {
		b := string(read("redacted/" + file))
		for _, s := range []string{"Local team", "private-guide", server.URL, "Risk team", "Top pages", id, "unsafe"} {
			if strings.Contains(b, s) {
				t.Errorf("private field in %s", file)
			}
		}
	}
	if requests.Load() != calls {
		t.Fatal("unexpected network request")
	}
}

func TestProfilePreflightAndFrozenReplay(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/llms.txt":
			fmt.Fprint(w, "# Sample")
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html lang="fr-CA"><title>Guide</title><meta name="description" content="Installation"><link rel="canonical" href="/docs/"><main><h1>Guide</h1></main></html>`)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "profile.json")
	dbPath := filepath.Join(dir, "site.db")
	inventory := filepath.Join(dir, "routes.json")
	save := func(f, s string) {
		if err := os.WriteFile(f, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw := `{"version":1,"id":"guide","revision":"v1","owner":"Docs","effective":"2020-01-01","expires":"9999-01-01","templates":[{"id":"docs","path":"/docs/","intent":"public","checks":["title","canonical","locale","mobile_vitals"],"locales":["fr-CA"]}]}`
	args := []string{"--db", dbPath, "crawl", "run", server.URL + "/docs/", "--profile", file, "--delay", "0", "--max-urls", "1"}
	for _, bad := range []string{strings.Replace(raw, "9999", "2021", 1), strings.Replace(raw, "title", "javascript", 1), strings.Replace(raw, "title", "https://example.test/script.js", 1)} {
		save(file, bad)
		if err := run(args); err == nil || calls.Load() != 0 {
			t.Fatalf("invalid profile reached network %v", err)
		}
	}
	save(file, raw)
	for _, field := range []string{`"visibility":"excluded"`, `"preferred":"/other/"`, `"locale":"de"`} {
		save(inventory, `{"version":1,"routes":[{"url":"/docs/",`+field+`}]}`)
		if err := run(append(args, "--inventory", inventory)); err == nil || calls.Load() != 0 {
			t.Fatal("conflicting profile reached server")
		}
	}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	db, err := storage.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	snap, err := adapter.LoadReportData(db, 1, adapter.ReportLoadOptions{})
	if err != nil || snap.Profile == nil || snap.Profile.Status != "unknown" || snap.Profile.Counts["pass"] != 4 || snap.Profile.Counts["unknown"] != 1 {
		t.Fatalf("missing stored profile %+v %v", snap.Profile, err)
	}
	html, err := report.RenderTechnicalHTML(snap)
	if err != nil || !strings.Contains(html, "Site profile · guide") || !strings.Contains(report.RenderMarkdown(snap), "mobile_vitals") {
		t.Fatal("profile missing from report")
	}
	if !slices.Contains(snap.Profile.Limitations, "missing_evidence") {
		t.Fatal("missing evidence unreported")
	}
}
