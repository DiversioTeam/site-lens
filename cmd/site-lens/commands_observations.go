package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func cmdObservations(sub string, flags, globalFlags map[string]string) error {
	allowed := map[string][]string{
		"import-observations": {"file", "data"},
		"fetch":               {"file", "token-env"},
		"observations":        {"source", "scope", "history", "read-only"},
		"compare":             {"base", "target", "read-only"},
	}
	for key, v := range flags {
		if key != "site" && !slices.Contains(allowed[sub], key) {
			return fmt.Errorf("unknown flag --%s for analytics %s", key, sub)
		}
		if key != "history" && key != "read-only" && (strings.TrimSpace(v) == "" || v == flagValueTrue) {
			return fmt.Errorf("analytics %s requires a value for --%s", sub, key)
		}
	}
	if flags["site"] == "" {
		return fmt.Errorf("analytics %s requires --site", sub)
	}
	read := sub == "compare" || sub == "observations"
	if !read && flags["file"] == "" {
		return fmt.Errorf("analytics %s requires --file", sub)
	}
	if sub == "fetch" && flags["token-env"] == "" {
		return fmt.Errorf("fetch requires an explicit --token-env name")
	}
	db, _, err := openDBMode(globalFlags, read)
	if err != nil {
		return err
	}
	defer db.Close()
	site, err := lookupSiteByRef(db, flags["site"])
	if err != nil {
		return err
	}
	write := func(data any) error {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(data)
	}
	switch sub {
	case "observations":
		rows, err := db.ListObservations(site.ID, flags["source"], flags["scope"], boolFlag(flags, "history"))
		if err != nil {
			return err
		}
		return write(rows)
	case "compare":
		get := func(k string) (seo.StoredObservations, error) {
			id, err := strconv.ParseInt(flags[k], 10, 64)
			if err != nil || id <= 0 {
				return seo.StoredObservations{}, fmt.Errorf("analytics compare requires a positive --%s ID", k)
			}
			return db.GetObservations(site.ID, id)
		}
		base, err := get("base")
		if err != nil {
			return err
		}
		target, err := get("target")
		if err != nil {
			return err
		}
		diff, err := analytics.CompareObservations(base, target)
		if err != nil {
			return err
		}
		return write(diff)
	}

	manifest, err := observationFile(flags["file"])
	if err != nil {
		return err
	}
	var set seo.ObservationSet
	if sub == "fetch" {
		token := strings.TrimSpace(os.Getenv(flags["token-env"]))
		if token == "" {
			return fmt.Errorf("no access token in requested environment variable")
		}
		ctx, cancel := signalContext()
		defer cancel()
		set, err = analytics.NewGoogleReader(token).Fetch(ctx, site.BaseDomain, manifest)
	} else {
		var export []byte
		if flags["data"] != "" {
			export, err = observationFile(flags["data"])
			if err != nil {
				return err
			}
		}
		set, err = analytics.ParseObservations(site.BaseDomain, manifest, export)
	}
	if err != nil {
		return err
	}
	rec, err := db.SaveObservations(site.ID, set)
	if err != nil {
		return err
	}
	return write(map[string]any{"id": rec.ID, "site_id": rec.SiteID, "source": rec.Source, "scope": rec.Scope, "revision": rec.Revision, "rows": len(rec.Rows), "completeness": rec.Completeness})
}

func observationFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return analytics.ReadExport(f)
}
