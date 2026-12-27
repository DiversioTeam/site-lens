package report

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	FileReportJSON      = "report.json"
	FileSummaryMarkdown = "summary.md"
	FileStakeholderHTML = "stakeholder.html"
	FileTechnicalHTML   = "technical.html"
	FileManifestJSON    = "manifest.json"
)

// PackageManifest describes one dated, reproducible report package on disk.
type PackageManifest struct {
	RunKey          string            `json:"run_key,omitempty"`
	Checksums       map[string]string `json:"sha256,omitempty"`          // finds files that somebody edited
	OwnChecksum     string            `json:"manifest_sha256,omitempty"` // of this file, with zeros in this place
	ProjectSlug     string            `json:"project_slug"`
	SiteDomain      string            `json:"site_domain"`
	RunID           int64             `json:"run_id"`
	CompareRunID    *int64            `json:"compare_run_id,omitempty"`
	ReportDate      string            `json:"report_date"`
	PackageDir      string            `json:"package_dir"`
	Provenance      ReportProvenance  `json:"provenance"`
	Files           []string          `json:"files"`
	CurrentLink     string            `json:"current_link,omitempty"`
	StakeholderFile string            `json:"stakeholder_file"`
	TechnicalFile   string            `json:"technical_file"`
	SummaryFile     string            `json:"summary_file"`
	RawDataFile     string            `json:"raw_data_file"`
}

const noChecksum = "0000000000000000000000000000000000000000000000000000000000000000"

func checksum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Edited names the first file of a finished package that no longer matches its
// manifest. A missing file is no edit. ok is false when the manifest cannot vouch
// for every file.
func (m PackageManifest) Edited(raw []byte, read func(name string) ([]byte, error)) (name string, ok bool) {
	if len(m.OwnChecksum) != len(noChecksum) {
		return "", false
	}
	for _, name := range []string{FileReportJSON, FileSummaryMarkdown, FileStakeholderHTML, FileTechnicalHTML} {
		sum := m.Checksums[name]
		if sum == "" {
			return "", false
		}
		if b, err := read(name); err == nil && checksum(b) != sum || err != nil && !errors.Is(err, os.ErrNotExist) {
			return name, true
		}
	}
	if checksum(bytes.Replace(raw, []byte(m.OwnChecksum), []byte(noChecksum), 1)) != m.OwnChecksum {
		return FileManifestJSON, true
	}
	return "", true
}

// WritePackage writes report.json, summary.md, stakeholder.html,
// technical.html, and manifest.json into packageDir. If updateCurrentPointer is
// true, it also updates a sibling `current` symlink pointing to packageDir's
// base name (matching the project-local dated package layout). Right before the
// first file changes, each confirm can still stop it.
func WritePackage(data ReportData, packageDir string, updateCurrentPointer bool, confirm ...func() error) (*PackageManifest, error) {
	if strings.TrimSpace(packageDir) == "" {
		return nil, fmt.Errorf("package directory is required")
	}
	packageDir = filepath.Clean(packageDir)
	if err := os.MkdirAll(packageDir, 0o700); err != nil {
		return nil, fmt.Errorf("create report package directory: %w", err)
	}
	info, err := os.Lstat(packageDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("report package directory must be a real directory")
	}
	dir, err := os.OpenRoot(packageDir)
	if err != nil {
		return nil, fmt.Errorf("open report directory: %w", err)
	}
	defer dir.Close()
	// Never add private artifacts to a folder prepared for sharing.
	if _, err := dir.Lstat("summary.json"); err == nil || !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("choose a separate private report directory without summary.json")
	}
	for _, name := range []string{FileReportJSON, FileSummaryMarkdown, FileStakeholderHTML, FileTechnicalHTML, FileManifestJSON} {
		if info, err := dir.Lstat(name); err == nil {
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("refusing to replace non-regular report file %s", name)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("inspect report file %s: %w", name, err)
		}
	}

	jsonBytes, err := RenderJSON(data)
	if err != nil {
		return nil, fmt.Errorf("render JSON: %w", err)
	}
	md := RenderMarkdown(data)
	stakeholderHTML, err := RenderStakeholderHTML(data)
	if err != nil {
		return nil, err
	}
	technicalHTML, err := RenderTechnicalHTML(data)
	if err != nil {
		return nil, err
	}

	reportDate := data.Provenance.GeneratedAt
	if len(reportDate) >= 10 {
		reportDate = reportDate[:10]
	}
	manifest := &PackageManifest{
		RunKey:          data.RunKey,
		ProjectSlug:     data.Project.Slug,
		SiteDomain:      data.Site.BaseDomain,
		RunID:           data.Run.ID,
		ReportDate:      reportDate,
		PackageDir:      packageDir,
		Provenance:      data.Provenance,
		Files:           []string{FileReportJSON, FileSummaryMarkdown, FileStakeholderHTML, FileTechnicalHTML, FileManifestJSON},
		StakeholderFile: FileStakeholderHTML,
		TechnicalFile:   FileTechnicalHTML,
		SummaryFile:     FileSummaryMarkdown,
		RawDataFile:     FileReportJSON,
	}
	if data.Diff != nil {
		id := data.Diff.BaseRunID
		manifest.CompareRunID = &id
	}

	var parent *os.Root
	if updateCurrentPointer {
		base := filepath.Base(packageDir)
		if !filepath.IsLocal(base) || base == "." || base == "current" {
			return nil, errors.New("current pointer requires a named sibling report directory")
		}
		parent, err = os.OpenRoot(filepath.Dir(packageDir))
		if err != nil {
			return nil, fmt.Errorf("open current pointer parent: %w", err)
		}
		defer parent.Close()
		if err := validateCurrent(parent); err != nil {
			return nil, err
		}
		manifest.CurrentLink = filepath.Join(filepath.Dir(packageDir), "current")
	}
	type file struct {
		name string
		data []byte
	}
	files := []file{
		{FileReportJSON, append(jsonBytes, '\n')},
		{FileSummaryMarkdown, []byte(md)},
		{FileStakeholderHTML, []byte(stakeholderHTML)},
		{FileTechnicalHTML, []byte(technicalHTML)},
	}
	manifest.Checksums = make(map[string]string, len(files))
	for _, f := range files {
		manifest.Checksums[f.name] = checksum(f.data)
	}
	manifest.OwnChecksum = noChecksum
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	manifest.OwnChecksum = checksum(manifestBytes)
	manifestBytes = bytes.Replace(manifestBytes, []byte(noChecksum), []byte(manifest.OwnChecksum), 1)
	files = append(files, file{FileManifestJSON, manifestBytes})
	// Fresh owner-only files also protect a hard-linked destination and drop the
	// broader permissions of a previous report. Write all of them first. A full disk then leaves the
	// earlier package whole.
	prefix := ".site-lens-" + rand.Text() + "-"
	defer func() {
		for _, file := range files {
			_ = dir.Remove(prefix + file.name)
		}
	}()
	for _, file := range files {
		if err := createReportFile(dir, prefix+file.name, file.data); err != nil {
			return nil, fmt.Errorf("write %s: %w", file.name, err)
		}
	}
	for _, check := range confirm {
		if err := check(); err != nil {
			return nil, err
		}
	}
	for _, file := range files {
		if err := dir.Rename(prefix+file.name, file.name); err != nil {
			return nil, fmt.Errorf("write %s: %w", file.name, err)
		}
	}
	if updateCurrentPointer {
		if err := updateCurrent(parent, filepath.Base(packageDir)); err != nil {
			return nil, fmt.Errorf("update current pointer: %w", err)
		}
	}
	return manifest, nil
}

func validateCurrent(parent *os.Root) error {
	file, err := parent.Lstat("current")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect current pointer: %w", err)
	}
	if file.Mode()&os.ModeSymlink == 0 {
		return errors.New("refusing to replace a non-symlink current entry")
	}
	return nil
}

// Publish the pointer only after all private files are present. Never remove
// current up front. On failure a previous link remains intact.
func updateCurrent(parent *os.Root, target string) error {
	if err := parent.Symlink(target, "current"); !errors.Is(err, os.ErrExist) {
		return err
	}
	tmp := ".current-" + rand.Text()
	if err := parent.Symlink(target, tmp); err != nil {
		return err
	}
	defer parent.Remove(tmp)
	if err := validateCurrent(parent); err != nil {
		return err
	}
	return parent.Rename(tmp, "current")
}
