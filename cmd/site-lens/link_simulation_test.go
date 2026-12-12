package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestLinkSimulationIsOfflineAndKeepsOriginalPaths(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		case "/llms.txt":
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html lang="en"><main>Some public sample copy. More than ten words appear in this fixture to make a comparison possible.`)
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<a href="/hub">Go to the hub</a>`)
		case "/island":
			fmt.Fprint(w, `<a href="/child">Child</a>`)
		case "/child":
			fmt.Fprint(w, `<a href="/island">Cycle</a>`)
		}
		fmt.Fprint(w, "</main></html>")
	}))
	defer server.Close()
	dir := t.TempDir()
	path, inv, file := filepath.Join(dir, "sample.db"), filepath.Join(dir, "inventory.json"), filepath.Join(dir, "plan.json")
	if err := os.WriteFile(inv, []byte(`{"version":1,"routes":[{"url":"/island"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", path, "crawl", "run", server.URL + "/", "--workers", "2", "--inventory", inv, "--delay", "0", "--max-urls", "4"}); err != nil {
		t.Fatal(err)
	}
	server.Close()
	db, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	original, err := adapter.LoadReportData(db, 1, adapter.ReportLoadOptions{})
	if err != nil || original.Graph == nil || original.Graph.MinimumLinks != 1 || original.Graph.Reachable != 2 {
		t.Fatalf("wrong source graph: %+v %v", original.Graph, err)
	}
	const raw = `{"version":1,"links":[{"source":"/hub","target":"/island","anchor":"Further reading","owner":"Editorial","retest":"Verify two-click route"}]}`
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "markdown"} {
		if err := run([]string{"--db", path, "query", "--run", "1", "--graph", "--simulate-links", file, "--format", format}); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"--db", path, "query", "--run", "1", "--overlap", "--format", format}); err != nil {
			t.Fatal(err)
		}
	}
	q, err := adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, Graph: true, LinkPlan: []byte(raw)})
	if err != nil {
		t.Fatal(err)
	}
	s := q.Simulation
	if s == nil || s.Before != 2 || s.After != 4 || s.Improved != 2 || s.Changes[0].Before != nil || s.Changes[0].After != 3 || s.Changes[1].After != 2 {
		t.Fatalf("incorrect hypothetical result: %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(b), `"kind":"simulation"`) {
		t.Fatal("missing simulation label")
	}
	for _, invalid := range []string{raw + "{}", strings.Replace(raw, "/hub", "/child", 1), strings.Replace(raw, "/hub", "/island", 1), strings.Replace(raw, "/island", "/missing", 1), strings.Replace(raw, "/hub", "//external.example", 1), strings.Replace(raw, "/hub", "/hub?token=secret", 1), strings.Replace(raw, "Editorial", "", 1)} {
		if _, err := adapter.QueryRun(db, adapter.QueryFilter{RunID: 1, Graph: true, LinkPlan: []byte(invalid)}); err == nil {
			t.Errorf("accepted invalid proposal %s", invalid)
		}
	}
	after, err := adapter.LoadReportData(db, 1, adapter.ReportLoadOptions{})
	if err != nil || !reflect.DeepEqual(original.Graph, after.Graph) || !reflect.DeepEqual(original.Health, after.Health) {
		t.Fatal("simulation changed recorded facts")
	}
}
