package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/report"
)

// Check even absent sidecars. A read-only database may have neither file.
func protectOutput(database, path string) error {
	if database == "" || database == ":memory:" || path == "" {
		return nil
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	db, err := filepath.Abs(database)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(db)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, name := range []string{db, resolved} {
		if name == "" {
			continue
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			protected := name + suffix
			for _, out := range []string{path, full} {
				if sameFile(out, protected) || filepath.Base(out) == filepath.Base(protected) && sameFile(rawParent(out), filepath.Dir(protected)) {
					return fmt.Errorf("choose another output path. This one belongs to the database")
				}
			}
		}
	}
	return nil
}

func rawParent(path string) string {
	parent, _ := filepath.Split(path)
	if parent == "" {
		return "."
	}
	return parent
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func checkOutput(global map[string]string, args []string) error {
	flags, _ := parseFlags(args)
	out := flags["out"]
	if out == "" {
		return nil
	}
	db, ok := global["db"]
	if !ok {
		cfg := config.Default()
		if path, ok := global["config"]; ok {
			var err error
			cfg, err = config.Load(path)
			if err != nil {
				return err
			}
		}
		db = cfg.DBPath
	}
	if err := protectOutput(db, out); err != nil {
		return err
	}
	return protectOutput(db, strings.TrimSpace(out))
}

// Identify the source without putting a local database path in the report.
func reportRunKey(database string, data report.ReportData) (string, error) {
	file, err := databaseIdentity(database)
	if err != nil || file == "" {
		return "", err
	}
	key := fmt.Sprintf("%s\x00%d\x00%s\x00%s", file, data.Run.ID, data.Run.CreatedAt, data.Site.BaseURL)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key))), nil
}

func checkReportFolder(dir string, data report.ReportData) error {
	if st, err := os.Lstat(filepath.Clean(dir)); err == nil && !st.IsDir() {
		return fmt.Errorf("%s is not a real folder. Choose a new or empty folder with --out", dir)
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) || err == nil && len(entries) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	file := filepath.Join(dir, report.FileManifestJSON)
	if st, err := os.Lstat(file); err == nil && st.Mode().IsRegular() && st.Size() <= 1<<20 {
		var m report.PackageManifest
		if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &m) == nil && m.RunID == data.Run.ID && m.RunKey != "" && m.RunKey == data.RunKey {
			// A report that never finished leaves only its claim behind.
			if claim, err := json.Marshal(report.PackageManifest{RunKey: m.RunKey, RunID: m.RunID}); err == nil && bytes.Equal(b, claim) && !holdsReport(entries) {
				return nil
			}
			edited, ok := m.Edited(b, func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) })
			if edited != "" {
				return fmt.Errorf("%s was changed after this report was written. Choose a new folder with --out", filepath.Join(dir, edited))
			}
			if ok {
				return nil
			}
			return fmt.Errorf("cannot confirm that nobody changed the report in %s. Choose a new or empty folder with --out", dir)
		}
	}
	return fmt.Errorf("cannot confirm that %s belongs to run %d in this database. Choose a new or empty folder with --out", dir, data.Run.ID)
}

func holdsReport(entries []os.DirEntry) bool {
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		switch e.Name() {
		case report.FileReportJSON, report.FileSummaryMarkdown, report.FileStakeholderHTML, report.FileTechnicalHTML:
			return true
		}
		return false
	})
}

// Claim a folder for one run. Creating the manifest is a single step, so of two
// reports that start together only one gets the folder. The result undoes a
// claim that was not used.
func claimReportFolder(dir string, data report.ReportData) (func(), error) {
	keep := func() {}
	if err := checkReportFolder(dir, data); err != nil {
		return keep, err
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(dir)), 0700); err != nil {
		return keep, err
	}
	err := os.Mkdir(dir, 0700)
	created := err == nil
	if err != nil && !os.IsExist(err) {
		return keep, err
	}
	claim, err := json.Marshal(report.PackageManifest{RunKey: data.RunKey, RunID: data.Run.ID})
	if err != nil {
		return keep, err
	}
	name := filepath.Join(dir, report.FileManifestJSON)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return keep, checkReportFolder(dir, data)
	}
	if err != nil {
		return keep, err
	}
	undo := func() {
		// A second report of the same run can have finished in the meantime.
		if b, err := os.ReadFile(name); err == nil && bytes.Equal(b, claim) {
			os.Remove(name)
		}
		if created {
			os.Remove(dir) // Only an empty folder goes.
		}
	}
	_, err = f.Write(claim)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(name) // Half a claim would keep the folder closed.
		undo()
		return keep, err
	}
	return undo, nil
}

// outputErr is the first text that did not arrive. The command then fails.
var outputErr error

func outputFailed(err error) {
	// A reader such as head may close the pipe when it has enough.
	if err != nil && outputErr == nil && !errors.Is(err, syscall.EPIPE) {
		outputErr = fmt.Errorf("the output is incomplete: %w", err)
	}
}

func printf(format string, args ...any) {
	_, err := fmt.Printf(format, args...)
	outputFailed(err)
}

func println(args ...any) {
	_, err := fmt.Println(args...)
	outputFailed(err)
}

func print(args ...any) {
	_, err := fmt.Print(args...)
	outputFailed(err)
}

// printAll reports output that did not arrive. Programs read these formats, so
// half a document must not look like success.
func printAll(text string) error {
	if _, err := os.Stdout.WriteString(text); err != nil {
		return fmt.Errorf("the output is incomplete: %w", err)
	}
	return nil
}

func writePackage(database string, data report.ReportData, dir string, current bool) (*report.PackageManifest, error) {
	for _, file := range []string{report.FileReportJSON, report.FileSummaryMarkdown, report.FileStakeholderHTML, report.FileTechnicalHTML, report.FileManifestJSON} {
		if err := protectOutput(database, filepath.Join(dir, file)); err != nil {
			return nil, err
		}
	}
	if current {
		if err := protectOutput(database, filepath.Join(filepath.Dir(dir), "current")); err != nil {
			return nil, err
		}
	}
	if data.RunKey == "" && database != "" && database != ":memory:" {
		var err error
		data.RunKey, err = reportRunKey(database, data)
		if err != nil {
			return nil, err
		}
	}
	// A person can write into the folder while the report is made.
	return report.WritePackage(data, dir, current, confirmFolder(dir, data))
}

// confirmFolder looks at the folder now and returns the check for the moment
// before the files change. A folder without a manifest belongs to nobody yet.
func confirmFolder(dir string, data report.ReportData) func() error {
	if _, err := os.Lstat(filepath.Join(dir, report.FileManifestJSON)); err == nil {
		return func() error { return checkReportFolder(dir, data) }
	}
	return func() error {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || holdsReport(entries) || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == report.FileManifestJSON }) {
			return errors.Join(err, fmt.Errorf("%s holds files that this report did not write. Choose a new or empty folder with --out", dir))
		}
		return nil
	}
}

// A single warning covers the database and all existing SQLite side files.
// Never change access to files that someone may have shared intentionally.
func warnDatabase(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	var exposed []string
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		name := path + suffix
		if st, err := os.Stat(name); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0044 != 0 {
			exposed = append(exposed, shellQuote(name))
		}
	}
	if len(exposed) > 0 {
		fmt.Fprintf(os.Stderr, "Others on this computer may be able to read these files. To make them private, run chmod 600 -- %s\n", strings.Join(exposed, " "))
	}
}
