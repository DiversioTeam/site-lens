package crawl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestResponseHistory(t *testing.T) {
	var retried, finalHits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old":
			http.Redirect(w, r, "/middle", 301)
		case "/middle":
			http.Redirect(w, r, "/file.pdf", 302)
		case "/cycle":
			http.Redirect(w, r, "/cycle#again", 308)
		case "/bad":
			w.Header().Set("Location", "/%zz")
			w.WriteHeader(302)
		case "/transient":
			if retried.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
			http.Redirect(w, r, "/file.pdf", 303)
		case "/file.pdf":
			finalHits.Add(1)
			w.Header().Add("Content-Type", "application/pdf")
			w.Header().Add("X-Robots-Tag", "noindex")
			w.Header().Add("Link", `</html>; rel="canonical"`)
			fmt.Fprint(w, "binary")
		case "/large":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "An oversized response")
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer site.Close()
	for _, tc := range []struct {
		path     string
		noFollow bool
		limit    int
		status   seo.AttemptStatus
		stops    []string
	}{
		{"/old", true, 0, seo.AttemptRedirect, []string{"not_followed"}},
		{"/cycle", false, 0, seo.AttemptRedirectLoop, []string{"redirect_loop"}},
		{"/old", false, 1, seo.AttemptRedirectLimit, []string{"redirect", "redirect_limit"}},
		{"/bad", false, 0, seo.AttemptInvalidRedirect, []string{"invalid_redirect"}},
		{"/large", false, 0, seo.AttemptFileTooLarge, []string{"file_too_large"}},
		{"/transient", false, 0, seo.AttemptSuccess, []string{"server_error", "redirect", "success"}},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			cfg := DefaultFetcherConfig()
			cfg.MaxFileSize = 8
			cfg.StopAtRedirect = tc.noFollow
			cfg.MaxRedirects = tc.limit
			cfg.Retries = 1
			result := NewFetcher(cfg).Fetch(context.Background(), site.URL+tc.path)
			if result.Status != tc.status || len(result.Hops) != len(tc.stops) || result.IsHTML() {
				t.Fatalf("wrong terminal result: %+v", result)
			}
			for i, h := range result.Hops {
				if h.Sequence != i+1 || h.Parent != i || h.Termination != tc.stops[i] || h.RequestURL == "" || h.Truncated != (tc.path == "/large") {
					t.Fatalf("wrong trace: %+v", result.Hops)
				}
			}
			if tc.path == "/transient" {
				h := result.Hops[2]
				if h.Try != 2 || result.Hops[0].Try != 1 || h.StatusCode != 200 || h.ContentType != "application/pdf" || len(h.Links) != 1 || len(h.RobotsTags) != 1 || len(result.Body) != 0 || result.FinalURL != site.URL+"/file.pdf" {
					t.Fatalf("retry/redirect history: %+v", result)
				}
			}
		})
	}
	if retried.Load() != 2 || finalHits.Load() != 1 {
		t.Fatalf("requests %d, final %d", retried.Load(), finalHits.Load())
	}
}

type failingExtractor struct{}

func (failingExtractor) Extract(context.Context, string, []byte) (seo.PageExtraction, error) {
	return seo.PageExtraction{}, errors.New("fixture extraction failed")
}

type failingAttemptStore struct{ *testStore }

func (s failingAttemptStore) SaveAttempt(context.Context, AttemptRecord) error {
	return errors.New("fixture insert failed")
}

func TestFailedExtractionAndPersistence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<p>fixture</p>")
	}))
	defer server.Close()
	cfg := seo.RuntimeConfig{MaxURLs: 1}
	for _, failWrite := range []bool{false, true} {
		sched := NewScheduler(cfg, nil)
		if err := sched.AddSeed(server.URL, 0); err != nil {
			t.Fatal(err)
		}
		db := newTestStore()
		var store Store = db
		if failWrite {
			store = failingAttemptStore{db}
		}
		orch := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: sched, Fetcher: NewFetcher(DefaultFetcherConfig()), Extractor: failingExtractor{}, Store: store})
		stats, err := orch.Run(context.Background(), 1)
		if stats.SavedPages != 0 || len(db.pages) != 0 {
			t.Fatal("invalid page was saved")
		}
		if failWrite {
			if err == nil || db.runState != "failed" || db.coverage.CompletionReason != "failed" {
				t.Fatalf("write error: %v, %s", err, db.runState)
			}
		} else if err != nil || db.coverage.Dispositions[server.URL+"/"] != "extraction_failed" || len(db.attempts) != 1 {
			t.Fatalf("missing extraction evidence: %v %+v", err, db.coverage)
		}
	}
}

func TestNonDocumentResponses(t *testing.T) {
	for _, status := range []int{204, 205, 206} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(status)
				if status == 206 {
					fmt.Fprint(w, "<p>partial")
				}
			}))
			defer server.Close()
			cfg := seo.RuntimeConfig{MaxURLs: 1}
			scheduler := NewScheduler(cfg, nil)
			if err := scheduler.AddSeed(server.URL, 0); err != nil {
				t.Fatal(err)
			}
			store := newTestStore()
			o := NewOrchestrator(OrchestratorConfig{Config: cfg, Scheduler: scheduler, Fetcher: NewFetcher(DefaultFetcherConfig()), Store: store})
			stats, err := o.Run(context.Background(), 1)
			if err != nil || stats.SavedPages != 0 || len(store.attempts) != 1 {
				t.Fatalf("status %d: %+v, %v", status, stats, err)
			}
			if status == 206 && store.coverage.Dispositions[server.URL+"/"] != "incomplete_body" {
				t.Fatalf("missing disposition %+v", store.coverage)
			}
		})
	}
}
