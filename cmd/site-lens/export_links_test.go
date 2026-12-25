package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/storage"
)

func TestReportExportLinksCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("demo", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, "https://example.org/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertPages([]storage.SavedPage{{RunID: rec.ID, RawURL: site.BaseURL, NormalizedURL: site.BaseURL, ContentType: "text/html", StatusCode: 200}}); err != nil {
		t.Fatal(err)
	}
	link := storage.Link{RunID: rec.ID, SourceURL: site.BaseURL, TargetURL: site.BaseURL + "guide?token=private", AnchorText: "first\nline", Placement: "navigation", IsInternal: true}
	second := link
	second.AnchorText = "second"
	if n, err := db.InsertLinks([]storage.Link{link, second}); err != nil || n != 1 {
		t.Fatalf("insert %d %v", n, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	read := func(p string) []byte {
		t.Helper()
		content, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	before := read(path)
	out := filepath.Join(dir, "links.jsonl")
	cli := func(args ...string) error {
		return run(append([]string{"--db", path, "report", "export-links"}, args...))
	}
	id := fmt.Sprint(rec.ID)
	for _, args := range [][]string{
		{"--run", id}, {"--out", out}, {"--run", "42", "--out", out}, {"--run", "0", "--out", out},
		{"--run", id, "--out", out, "--read-only=false"}, {"--run", id, "--out", out, "--limit", "1"},
		{"--run", id, "--out", out, "--run", id}, {"--run", id, "--out", out, "stray"}, {"--run", id, "--out", out + ".db"},
	} {
		if err := cli(args...); err == nil {
			t.Fatalf("accepted invalid flags %v", args)
		}
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed command left output")
	}
	if err := cli("--run", id, "--out", out); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(out)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("output permissions %+v %v", st, err)
	}
	raw := read(out)
	if bytes.Contains(raw, []byte("private")) || bytes.Count(raw, []byte("\n")) != 3 || !bytes.HasSuffix(raw, []byte("\n")) {
		t.Fatalf("bad JSONL: %s", raw)
	}
	lines := bytes.Split(raw, []byte("\n"))
	for i, name := range []string{link.AnchorText, second.AnchorText} {
		var row storage.LinkExportRow
		if err := json.Unmarshal(lines[i], &row); err != nil || row.Anchor != name || row.Position == nil || *row.Position != i+1 || row.TargetStatus != nil || !strings.Contains(row.Target, "redacted-") {
			t.Fatalf("link row %d %+v %v", i, row, err)
		}
	}
	var summary storage.LinkExportSummary
	if err := json.Unmarshal(lines[2], &summary); err != nil || summary.Type != "summary" || summary.Rows != 2 || summary.Edges != 1 || summary.EdgesWithoutStatus != 1 || summary.State != "queued" || summary.CompletionReason != nil {
		t.Fatalf("summary %+v %v", summary, err)
	}
	if err := cli("--run", id, "--out", out); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite allowed %v", err)
	}
	if err := cli("--run", id, "--out", out+".jsonl", "--read-only"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, read(out)) || !bytes.Equal(raw, read(out+".jsonl")) || !bytes.Equal(before, read(path)) {
		t.Fatal("replay or database changed")
	}
}

func TestPrivateLinkFileAtomicPublish(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "links.jsonl")
	sinkErr := errors.New("sink failure")
	for _, mode := range []string{"failed", "canceled", "raced", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "symlink" {
				if err := os.Symlink("absent.jsonl", out); err != nil {
					t.Fatal(err)
				}
			}
			err := writeNewPrivateFile(ctx, out, func(w io.Writer) error {
				if _, err := w.Write(bytes.Repeat([]byte("x"), 128<<10)); err != nil {
					return err
				}
				if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("partial output became visible")
				}
				switch mode {
				case "failed":
					return sinkErr
				case "canceled":
					cancel()
				case "raced":
					return os.WriteFile(out, []byte("prior"), 0600)
				default:
					t.Fatal("writer opened for existing symlink")
				}
				return nil
			})
			switch mode {
			case "failed":
				if !errors.Is(err, sinkErr) {
					t.Fatalf("sink failure lost %v", err)
				}
			case "canceled":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost %v", err)
				}
			case "raced", "symlink":
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("destination replaced %v", err)
				}
				if mode == "raced" {
					if data, err := os.ReadFile(out); err != nil || string(data) != "prior" {
						t.Fatal("racing writer lost")
					}
				} else if dest, err := os.Readlink(out); err != nil || dest != "absent.jsonl" {
					t.Fatalf("symlink changed: %v", err)
				}
				if err := os.Remove(out); err != nil {
					t.Fatal(err)
				}
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatalf("partial export leaked: %v %v", files, err)
			}
		})
	}
}

func TestExportLinksChainedRevalidation(t *testing.T) {
	const tag = `"private-entity-tag"`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Robots-Tag", "nosnippet")
		fmt.Fprint(w, `<html lang="en"><title>Home</title><main><a href="/">First</a><a href="/">Again</a></main></html>`)
	}))
	defer s.Close()
	dir := t.TempDir()
	db := filepath.Join(dir, "links.db")
	for _, flags := range [][]string{{"--capture-validators"}, {"--revalidate", "1"}, {"--revalidate", "2"}} {
		args := []string{"--db", db, "crawl", "run", s.URL + "/", "--max-urls", "1", "--delay", "0"}
		if err := run(append(args, flags...)); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	out := filepath.Join(dir, "observations.jsonl")
	if err := run([]string{"--db", db, "report", "export-links", "--run", "3", "--out", out}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil || bytes.Contains(raw, []byte("private-entity-tag")) {
		t.Fatalf("missing or unsafe output %v", err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) != 3 {
		t.Fatalf("expected both occurrences and a summary, got %s", raw)
	}
	for i := range 2 {
		var link storage.LinkExportRow
		if err := json.Unmarshal(lines[i], &link); err != nil || link.Position == nil || *link.Position != i+1 || link.RevalidatedFrom != 2 || !link.Conditional ||
			link.TargetStatus == nil || *link.TargetStatus != 200 || link.WireStatus == nil || *link.WireStatus != 304 || strings.Join(link.InheritedHeaders, ",") != "content-type,x-robots-tag" {
			t.Fatalf("missing source or inherited metadata %+v %v", link, err)
		}
	}
}
