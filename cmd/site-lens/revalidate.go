package main

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Bump on any incompatible change to typed extraction or its replay.
const (
	validatorPrefix  = "html-v1/"
	validatorVersion = validatorPrefix + extract.DefaultIssueRuleVersion
)

func configureValidation(db *storage.DB, runtime *seo.RuntimeConfig, flags map[string]string) error {
	runtime.CaptureValidators = boolFlag(flags, "capture-validators")
	if v, ok := flags["revalidate"]; ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return fmt.Errorf("--revalidate requires a positive run ID")
		}
		if _, ok := flags["capture-validators"]; ok && !runtime.CaptureValidators {
			return fmt.Errorf("--revalidate also records eligible validators")
		}
		runtime.CaptureValidators, runtime.RevalidateRunID = true, n
	}
	if runtime.CaptureValidators {
		runtime.ValidatorVersion = validatorVersion
	}
	if runtime.CaptureValidators && runtime.Render != nil {
		return fmt.Errorf("conditional audits require an HTTP-only run")
	}
	if runtime.RevalidateRunID == 0 {
		return nil
	}
	return validateSource(db, *runtime, 0)
}

// settledBefore returns the address where the source of a validation began, so
// nobody downloads the page to find out. It is empty for any other address. One
// that forwarded then has to be asked again, because it may not forward today.
func settledBefore(db *storage.DB, id int64, raw string) (string, error) {
	if id == 0 {
		return "", nil
	}
	base, err := db.GetRun(id)
	if err != nil || base == nil {
		return "", err
	}
	previous, err := storage.UnmarshalConfig(base.ConfigJSON)
	if err != nil || raw != normalize.RedactURL(raw) {
		return "", nil
	}
	key, err := normalize.Normalize(raw)
	if err != nil {
		return "", nil
	}
	if known, err := normalize.Normalize(previous.SeedURL); err == nil && known == key {
		return previous.SeedURL, nil
	}
	return "", nil
}

func validateSource(db *storage.DB, current seo.RuntimeConfig, siteID int64) error {
	base, err := db.GetRun(current.RevalidateRunID)
	if err != nil {
		return err
	}
	if base == nil || base.State != string(seo.RunCompleted) || siteID != 0 && base.SiteID != siteID {
		return fmt.Errorf("validation source must be a completed run on the same site")
	}
	previous, err := storage.UnmarshalConfig(base.ConfigJSON)
	if err != nil || !previous.CaptureValidators || previous.ValidatorVersion != validatorVersion || current.ValidatorVersion != validatorVersion || previous.NormalizationVersion != current.NormalizationVersion || previous.AcceptLanguage != current.AcceptLanguage || previous.UserAgent != current.UserAgent || previous.Render != nil {
		return fmt.Errorf("source requires --capture-validators and matching extraction version, URL version, user agent and language")
	}
	if siteID == 0 {
		return nil
	}
	origin := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		value, err := config.ReleaseOrigin(u.Scheme + "://" + u.Host)
		if err != nil {
			return ""
		}
		return value
	}
	if src := origin(previous.SeedURL); src == "" || src != origin(current.SeedURL) {
		return fmt.Errorf("source must have the same seed origin")
	}
	return nil
}
