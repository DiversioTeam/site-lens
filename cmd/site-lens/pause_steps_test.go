package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func interruptRun(t *testing.T) func() {
	old := crawlContext
	t.Cleanup(func() { crawlContext = old })
	ctx, cancel := context.WithCancelCause(context.Background())
	crawlContext = func(map[string]string) (context.Context, func(), <-chan struct{}) {
		return ctx, func() { cancel(nil) }, ctx.Done()
	}
	return func() { cancel(crawl.ErrInterrupt) }
}
func TestInterruptFirstLookup(t *testing.T) {
	t.Chdir(t.TempDir())
	stop := interruptRun(t)
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		stop()
		http.Redirect(w, r, "https://www.example.test/", 301)
	})
	err := run([]string{"--db", "run.db", "audit", "http://example.test"})
	if err == nil || !strings.Contains(err.Error(), "Run the command again") {
		t.Error(fmt.Sprint(err))
	}
	db, err := storage.OpenReadOnly("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	row, err := db.GetRun(1)
	if err != nil || row.State != "failed" {
		t.Errorf("state %s %v", row.State, err)
	}
}
