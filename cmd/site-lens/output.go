package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/report"
)

// Check even absent sidecars. A read-only database may have neither file.
func protectOutput(database, path string) error {
	if database == "" || database == ":memory:" || path == "" {
		return nil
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
		for _, suffix := range []string{"", "-wal", "-shm"} {
			protected := name + suffix
			for _, out := range []string{path, filepath.Clean(path)} {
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
	return report.WritePackage(data, dir, current)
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
