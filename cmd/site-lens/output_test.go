package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectDatabase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<title>Home</title>"))
	}))
	defer server.Close()
	dir := t.TempDir()
	db := filepath.Join(dir, "report.json")
	if err := run([]string{"--db", db, "crawl", "run", server.URL, "--delay", "0"}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "link")
	if err := os.Symlink(db, alias); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{db + "-wal", alias + "-shm", dir + "/./report.json"} {
		if err := run([]string{"--db", alias, "report", "export-links", "--run", "1", "--read-only", "--out", out}); err == nil || !strings.Contains(err.Error(), "database") {
			t.Errorf("%s: %v", out, err)
		}
	}
	if err := run([]string{"--db", alias, "report", "generate", "--run", "1", "--read-only", "--out", dir}); err == nil {
		t.Error("replaced database")
	}
	if err := run([]string{"--db", db, "query", "--run", "1", "--read-only"}); err != nil {
		t.Fatal(err)
	}
}

func TestOutputAliases(t *testing.T) {
	dir := t.TempDir()
	database := filepath.Join(dir, "open.db")
	if err := os.WriteFile(database, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(dir, "hard")
	if err := os.Link(database, hard); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"audit", "report generate", "report export", "report export-links", "desk init", "desk assign", "desk share", "review claims", "check"} {
		for _, out := range []string{hard, alias + "/open.db-wal", alias + "/./open.db-shm", alias + "/open.db"} {
			args := append([]string{"--db", database}, strings.Fields(cmd)...)
			text, err := captureStdout(t, func() error { return run(append(args, "--out="+out)) })
			if err == nil || !strings.Contains(text+err.Error(), "database") {
				t.Fatalf("%s %s %v %s", cmd, out, err, text)
			}
		}
	}
}

func TestReportOutputOwnership(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Write([]byte("<html>Home</html>"))
			return
		}
		http.NotFound(w, r)
	})
	for _, db := range []string{"one.db", "one.db", "two.db"} {
		if err := run([]string{"--db", db, "crawl", "run", "https://site.test/", "--delay", "0"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"empty", "notes", "damaged"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"notes/summary.md", "damaged/manifest.json"} {
		if err := os.WriteFile(name, []byte("mine"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Use the same path for the ownership check and the eventual write.
	if err := os.MkdirAll("parent/child", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("parent/child", "alias"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		db, id, dir string
		ok          bool
	}{
		{"one.db", "1", "empty", true},
		{"./one.db", "1", "empty", true},
		{"one.db", "2", "empty", false},
		{"two.db", "1", "empty", false},
		{"one.db", "1", "notes", false},
		{"one.db", "1", "damaged", false},
		{"one.db", "1", "alias/../notes", false},
	} {
		err := run([]string{"--db", tc.db, "report", "generate", "--run", tc.id, "--read-only", "--out", tc.dir})
		if (err == nil) != tc.ok || err != nil && !strings.Contains(err.Error(), "empty folder") {
			t.Error(tc, err)
		}
	}
	// A replacement at the same path may even have identical run metadata.
	if err := os.Rename("one.db", "saved.db"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("saved.db")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("one.db", b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = run([]string{"--db", "one.db", "report", "generate", "--run", "1", "--read-only", "--out", "empty"}); err == nil {
		t.Error("accepted a replacement database")
	}
	if b, _ := os.ReadFile("notes/summary.md"); string(b) != "mine" {
		t.Error("overwrote notes")
	}
	out, err := captureStdout(t, func() error { return run([]string{"report", "generate", "--help"}) })
	if err != nil || !strings.Contains(out, "same run") {
		t.Error("missing --out instructions")
	}
}
