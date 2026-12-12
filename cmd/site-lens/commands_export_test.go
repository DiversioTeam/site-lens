package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

// Exercise the process entrypoint and stdout/stderr in a subprocess, without
// building a second binary or redirecting the parent process's output streams.
func TestReportExportCLI(t *testing.T) {
	if os.Getenv("SITE_LENS_TEST_EXPORT_CHILD") == "1" && len(os.Args) > 3 && os.Args[2] == "--" {
		os.Args = append(os.Args[:1], os.Args[3:]...)
		main()
		return
	}
	const secret = "embedded-private-token"
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := db.CreateProject(secret, secret, "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(proj.ID, "https://"+secret+".example/", secret+".example", "")
	if err != nil {
		t.Fatal(err)
	}
	runRecord, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetRunState(runRecord.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	page := site.BaseURL + "?query=" + secret
	if _, err := db.InsertPages([]storage.SavedPage{{RunID: runRecord.ID, RawURL: page, NormalizedURL: page, StatusCode: 200, ContentType: "text/html", Title: secret, MainText: secret}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(file string) []byte {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read(path)
	exportPath := filepath.Join(dir, "summary")
	argv := []string{"--db", path, "report", "export", "--run", fmt.Sprint(runRecord.ID), "--out", exportPath, "--re-eval"}
	cli := exec.Command(os.Args[0], append([]string{"-test.run=^TestReportExportCLI$", "--"}, argv...)...)
	cli.Env = append(os.Environ(), "SITE_LENS_TEST_EXPORT_CHILD=1")
	output, err := cli.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("redacted summary")) || bytes.Contains(output, []byte(secret)) {
		t.Fatalf("export: %v %s", err, output)
	}
	for _, name := range []string{"summary.json", "summary.md", "index.html"} {
		if bytes.Contains(read(filepath.Join(exportPath, name)), []byte(secret)) {
			t.Fatalf("private data in %s", name)
		}
	}
	if !bytes.Equal(before, read(path)) {
		t.Fatal("export wrote to the database")
	}
	if _, err := os.Lstat(filepath.Join(dir, "current")); !os.IsNotExist(err) {
		t.Fatalf("current pointer created: %v", err)
	}
	if err := run(argv); err == nil {
		t.Fatal("reused export directory")
	}
	for _, extra := range [][]string{{"--format", "technical"}, {"--out"}, {"--update-current"}, {"--read-only=false"}, {"--compare", "2"}} {
		fresh := append([]string{"--db", path, "report", "export", "--run", fmt.Sprint(runRecord.ID)}, extra...)
		if err := run(fresh); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("unsafe option or leaked error: %v", err)
		}
	}
}
