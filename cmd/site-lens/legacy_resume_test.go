package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestOlderPause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `<html><a href="/next">next</a>`) }))
	defer srv.Close()
	dbPath := filepath.Join(t.TempDir(), "run.db")
	if err := run([]string{"--db", dbPath, "crawl", "run", srv.URL, "--delay", "0", "--pause-after", "1"}); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Conn().Exec("UPDATE runs SET config_json=replace(config_json,?,'url-v3')", normalize.Version)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--db", dbPath, "crawl", "resume", "--run", "1"}); err == nil || !strings.Contains(err.Error(), "url-v3") || !strings.Contains(err.Error(), "new crawl") {
		t.Error(err)
	}
}
