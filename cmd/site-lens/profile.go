package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"golang.org/x/text/language"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func readSiteProfile(path string) (*seo.SiteProfile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, config.MaxProfileBytes+1))
	if err != nil {
		return nil, err
	}
	return config.ParseProfile(data)
}

func cmdProfile(args []string) error {
	if err := validateFlags(args, "file as-of", "", 1); err != nil {
		return err
	}
	flags, extra := parseFlags(args)
	if len(extra) != 1 || extra[0] != "validate" || flags["file"] == "" {
		return fmt.Errorf("profile validate requires --file profile.json")
	}
	p, err := readSiteProfile(flags["file"])
	if err != nil {
		return err
	}
	date := flags["as-of"]
	if date == "" {
		date = time.Now().UTC().Format(time.DateOnly)
	}
	if err := config.ValidateProfileDate(p, date); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"profile_id": p.ID, "revision": p.Revision, "owner": p.Owner, "valid_on": date, "expires": p.Expires, "templates": len(p.Templates), "variants": len(p.Variants), "exceptions": len(p.Exceptions)})
}

// Inventory owns admission. A template cannot silently contradict an
// explicit route declaration or alter the network scope of the crawl.
func checkProfileInventory(p *seo.SiteProfile, d *seo.Discovery, origin string) error {
	if p == nil || d == nil {
		return nil
	}
	preferred := map[string]string{}
	for _, v := range p.Variants {
		preferred[v.Path] = origin + v.Canonical
	}
	canonical := func(path string) string {
		if dest, ok := preferred[path]; ok {
			return dest
		}
		return origin + path
	}
	for _, r := range d.Inventory {
		if !strings.HasPrefix(r.URL, origin+"/") {
			continue
		}
		for _, alias := range r.Aliases {
			if !strings.HasPrefix(alias, origin+"/") {
				continue
			}
			path := strings.TrimPrefix(alias, origin)
			t := config.ProfileTemplateFor(p, path)
			if t == nil {
				continue
			}
			destination := r.Preferred
			if destination == "" {
				destination = r.URL
			}
			if t.Intent == "redirect" && origin+t.Evidence.Destination != destination ||
				slices.Contains(t.Checks, "canonical") && canonical(path) != destination {
				return fmt.Errorf("profile contradicts inventory alias %s", path)
			}
		}
		path := strings.TrimPrefix(r.URL, origin)
		t := config.ProfileTemplateFor(p, path)
		if t == nil {
			continue
		}
		if r.Visibility != "" && r.Visibility != "unspecified" && t.Intent != r.Visibility ||
			r.MigrationTarget != "" && (t.Intent != "redirect" || t.Evidence == nil || origin+t.Evidence.Destination != r.MigrationTarget) {
			return fmt.Errorf("profile template %s contradicts the inventory intent for %s", t.ID, path)
		}
		if r.Preferred != "" && slices.Contains(t.Checks, "canonical") && r.Preferred != canonical(path) {
			return fmt.Errorf("profile canonical contradicts inventory for %s", path)
		}
		if r.Locale != "" && slices.Contains(t.Checks, "locale") {
			tag, err := language.Parse(r.Locale)
			if err != nil || !slices.Contains(t.Locales, tag.String()) {
				return fmt.Errorf("profile locale contradicts inventory for %s", path)
			}
		}
	}
	return nil
}
