package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestVisibleBeforeNetwork(t *testing.T) {
	t.Chdir(t.TempDir())
	stderr, err := os.Create("log")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = old; stderr.Close() }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		db, err := storage.OpenReadOnly("test.db")
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		if row, err := db.GetRun(1); err != nil || row == nil {
			t.Errorf("before %s: missing run %v", r.URL, err)
		}
		log, _ := os.ReadFile("log")
		if !strings.Contains(string(log), "Run 1 started") {
			t.Errorf("before %s: %s", r.URL, log)
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "<html>Test</html>")
	}))
	defer srv.Close()
	if err := run([]string{"--db", "test.db", "audit", srv.URL}); err != nil {
		t.Fatal(err)
	}
}
