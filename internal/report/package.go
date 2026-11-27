package report

import (
	"encoding/json"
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
	ProjectSlug     string           `json:"project_slug"`
	SiteDomain      string           `json:"site_domain"`
	RunID           int64            `json:"run_id"`
	CompareRunID    *int64           `json:"compare_run_id,omitempty"`
	ReportDate      string           `json:"report_date"`
	PackageDir      string           `json:"package_dir"`
	Provenance      ReportProvenance `json:"provenance"`
	Files           []string         `json:"files"`
	CurrentLink     string           `json:"current_link,omitempty"`
	StakeholderFile string           `json:"stakeholder_file"`
	TechnicalFile   string           `json:"technical_file"`
	SummaryFile     string           `json:"summary_file"`
	RawDataFile     string           `json:"raw_data_file"`
}

// WritePackage writes report.json, summary.md, stakeholder.html,
// technical.html, and manifest.json into packageDir. If updateCurrentPointer is
// true, it also updates a sibling `current` symlink pointing to packageDir's
// base name (matching the project-local dated package layout).
func WritePackage(data ReportData, packageDir string, updateCurrentPointer bool) (*PackageManifest, error) {
	if strings.TrimSpace(packageDir) == "" {
		return nil, fmt.Errorf("package directory is required")
	}
	if err := os.MkdirAll(packageDir, 0o755); err != nil {
		return nil, fmt.Errorf("create report package directory: %w", err)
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

	filesToWrite := map[string][]byte{
		FileReportJSON:      append(jsonBytes, '\n'),
		FileSummaryMarkdown: []byte(md),
		FileStakeholderHTML: []byte(stakeholderHTML),
		FileTechnicalHTML:   []byte(technicalHTML),
	}
	for name, content := range filesToWrite {
		if err := os.WriteFile(filepath.Join(packageDir, name), content, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", name, err)
		}
	}

	reportDate := data.Provenance.GeneratedAt
	if len(reportDate) >= 10 {
		reportDate = reportDate[:10]
	}
	manifest := &PackageManifest{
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

	if updateCurrentPointer {
		parentDir := filepath.Dir(filepath.Clean(packageDir))
		currentPath := filepath.Join(parentDir, "current")
		targetName := filepath.Base(filepath.Clean(packageDir))
		_ = os.Remove(currentPath)
		if err := os.Symlink(targetName, currentPath); err == nil {
			manifest.CurrentLink = currentPath
		}
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, FileManifestJSON), append(manifestBytes, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", FileManifestJSON, err)
	}
	return manifest, nil
}
