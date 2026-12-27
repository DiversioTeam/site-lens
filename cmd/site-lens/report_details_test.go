package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestFolderNameOfHostWithPort(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html><title>Quay</title></html>") })
	run := func(want string) {
		t.Helper()
		if out, err := command(t, "audit", "http://quay.example:8080/", "--no-sitemaps", "--delay", "0"); err != nil {
			t.Fatal(out, err)
		}
		if out, err := command(t, "project", "list"); err != nil || !strings.Contains(out, want) || strings.Count(out, "quay-example") != 1 {
			t.Errorf("want %s: %s, %v", want, out, err)
		}
	}
	run("quay-example-8080")
	run("quay-example-8080")
}

// A project that 0.4.0 made keeps its name and gets the next run.
func TestFolderNameOfOlderProject(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html><title>Quay</title></html>") })
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	project, err := db.CreateProject("quay-example:8080", "Quay", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CreateSite(project.ID, "http://quay.example:8080/", "quay.example:8080", ""); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if out, err := command(t, "audit", "http://quay.example:8080/", "--no-sitemaps", "--delay", "0"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := command(t, "project", "list"); err != nil || !strings.Contains(out, "quay-example:8080") || strings.Contains(out, "quay-example-8080") {
		t.Error(out, err)
	}
}

func TestAnalyticsSummaryAsMarkdown(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html><title>Quay</title></html>") })
	const file = `{"source":"gsc","period_start":"2026-08-01","period_end":"2026-08-31","metrics":{"clicks":42,"impressions":900}}`
	if err := os.WriteFile("numbers.json", []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	ordinaryCLI(t, "audit", "https://quay.example/", "--no-sitemaps", "--delay", "0", "--out", "report")
	ordinaryCLI(t, "analytics", "import", "--site", "quay.example", "--file", "numbers.json")
	out, err := command(t, "analytics", "summary", "--site", "quay.example", "--format", "markdown")
	if err != nil || !strings.HasPrefix(out, "## Analytics summary for quay.example") || !strings.Contains(out, "\n\n- Latest period") || !strings.Contains(out, "\n- ") || strings.Contains(out, "\n  ") {
		t.Error(out, err)
	}
	if out, err = command(t, "analytics", "summary", "--site", "quay.example"); err != nil || strings.Contains(out, "## ") || !strings.Contains(out, "\n  Latest period") {
		t.Error(out, err)
	}
}
