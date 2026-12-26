package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadmeGate500(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "site-lens"), ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := os.Mkdir(filepath.Join(dir, "site"), 0700); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(filepath.Join(dir, "site/index.html")); err == nil {
			http.Error(w, "down", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<title>Shop</title><h1>Shop</h1>"))
	}))
	defer server.Close()
	doc, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, script, ok := strings.Cut(string(doc), "set -e\ncat > title.json")
	if !ok {
		t.Fatal("missing script")
	}
	script, _, _ = strings.Cut(script, "```")
	cmd := exec.Command("sh", "-c", "set -e\ncat > title.json"+strings.ReplaceAll(script, "http://127.0.0.1:18761", server.URL))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), "http_failure") || !strings.Contains(string(out), "HTTP 500") {
		t.Fatalf("%v %s", err, out)
	}
}
