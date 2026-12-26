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
