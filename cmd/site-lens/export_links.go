package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func cmdExportLinks(args []string, globalFlags map[string]string) error {
	if err := validateFlags(args, "run out", "read-only", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args)
	id, err := requiredRunID("report export-links", flags)
	if err != nil {
		return err
	}
	if _, ok := flags["read-only"]; ok && !boolFlag(flags, "read-only") {
		return fmt.Errorf("report export-links always uses read-only storage")
	}
	out := strings.TrimSpace(flags["out"])
	if filepath.Ext(out) != ".jsonl" || filepath.Base(out) == ".jsonl" {
		return fmt.Errorf("report export-links requires --out <new-file.jsonl>")
	}
	ctx, cancel := signalContext()
	defer cancel()
	db, _, err := openDBMode(globalFlags, true)
	if err != nil {
		return fmt.Errorf("report export-links: cannot open the local database for reading")
	}
	defer db.Close()
	if err := requireReportPages(db, id); err != nil {
		return err
	}
	asWritten, err := adapter.LinksAsWritten(db, id)
	if err != nil {
		return err
	}
	var summary storage.LinkExportSummary
	err = writeNewPrivateFile(ctx, out, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		s, err := db.StreamLinks(ctx, id, asWritten, func(row storage.LinkExportRow) error { return enc.Encode(row) })
		if err != nil {
			return err
		}
		summary = s
		return enc.Encode(s)
	})
	if err != nil {
		return fmt.Errorf("report export-links: %w", err)
	}
	printf("Private link export for run %d · %d link rows · %d unique edges · %s\n", id, summary.Rows, summary.Edges, summary.State)
	return nil
}

// Publish a completed private file in one operation. A hard link fails if
// anything appeared at the destination while the export was in progress.
// Pin the destination directory throughout writing, publishing and cleanup.
func writeNewPrivateFile(ctx context.Context, path string, write func(io.Writer) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := filepath.Base(path)
	if _, err := dir.Lstat(name); err == nil {
		return fmt.Errorf("output already exists: %w", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp := ".site-lens-links-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Remove(tmp)) }()
	buf := bufio.NewWriterSize(f, 64<<10)
	if err = write(buf); err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = buf.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return dir.Link(tmp, name)
}
