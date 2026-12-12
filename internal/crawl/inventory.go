package crawl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const maxInventoryBytes = 8 << 20

type inventoryFile struct {
	Version int               `json:"version"`
	Routes  []seo.RouteIntent `json:"routes"`
}

// AddInventory validates the whole document before mutating the frontier.
// Only declared route URLs, their aliases and expected destinations become
// candidates. They enter through the existing scope and robots gates.
func (s *Scheduler) AddInventory(reader io.Reader, origin string) ([]string, error) {
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	if len(s.discovery.Inventory) > 0 {
		return nil, errors.New("inventory already loaded")
	}
	if err := s.policy.checkURL(origin, true); err != nil {
		return nil, err
	}
	base, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = "/", "", "", ""
	bounded := &io.LimitedReader{R: reader, N: maxInventoryBytes + 1}
	dec := json.NewDecoder(bounded)
	dec.DisallowUnknownFields()
	var file inventoryFile
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("decode inventory: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF || bounded.N == 0 {
		return nil, errors.New("inventory must contain one document of at most 8 MiB")
	}
	if file.Version != 1 || len(file.Routes) == 0 {
		return nil, errors.New("inventory requires version 1 and nonempty routes")
	}
	identities := make(map[string]bool)
	rawURLs := make(map[string]string)
	resolve := func(raw string, unique bool) (string, error) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || len(raw) > 8192 || strings.HasPrefix(raw, "//") || strings.Contains(raw, "#") || strings.ContainsAny(raw, "\n\r\t ") || (!u.IsAbs() && (!strings.HasPrefix(raw, "/") || u.Host != "")) {
			return "", errors.New("expected an absolute HTTP(S) URL or root-relative path without a fragment")
		}
		normalize.PreserveEncodedPath(u)
		absolute := base.ResolveReference(u)
		if _, err := requestOrigin(absolute); err != nil {
			return "", errors.New("invalid inventory URL or credentials")
		}
		normalized, err := normalize.Normalize(absolute.String())
		if err != nil {
			return "", err
		}
		if unique {
			if identities[normalized] {
				return "", fmt.Errorf("duplicate inventory URL or alias %q", normalized)
			}
			identities[normalized] = true
		}
		rawURLs[normalized] = absolute.String()
		return normalized, nil
	}
	for i := range file.Routes {
		r := &file.Routes[i]
		if r.Visibility == "" {
			r.Visibility = "unspecified"
		}
		if (r.Visibility != "public" && r.Visibility != "excluded" && r.Visibility != "unspecified") || r.Priority < 0 || strings.ContainsAny(r.Family+r.Locale, "\r\n\t") {
			return nil, fmt.Errorf("invalid inventory row %d: check priority, visibility, family and locale", i+1)
		}
		if r.URL, err = resolve(r.URL, true); err != nil {
			return nil, fmt.Errorf("route %d: %w", i+1, err)
		}
		for _, field := range []*string{&r.Preferred, &r.MigrationTarget} {
			if *field == "" {
				continue
			}
			if *field, err = resolve(*field, false); err != nil {
				return nil, fmt.Errorf("destination of route %d: %w", i+1, err)
			}
		}
		if r.MigrationTarget != "" && r.Preferred != "" && r.MigrationTarget != r.Preferred {
			return nil, fmt.Errorf("conflicting expected destinations on row %d", i+1)
		}
		if r.MigrationTarget == r.URL {
			return nil, fmt.Errorf("migration target equals source on row %d", i+1)
		}
		for j, alias := range r.Aliases {
			if r.Aliases[j], err = resolve(alias, true); err != nil {
				return nil, fmt.Errorf("alias of route %d: %w", i+1, err)
			}
		}
	}
	slices.SortStableFunc(file.Routes, func(a, b seo.RouteIntent) int { return b.Priority - a.Priority })
	var priority []string
	for _, r := range file.Routes {
		if err := s.scheduleFrom(rawURLs[r.URL], "", 0, inventoryCandidate, true); err != nil {
			return nil, err
		}
		if r.Priority > 0 {
			priority = append(priority, rawURLs[r.URL])
		}
	}
	// Explicit inventory rows precede their derived targets and aliases.
	for _, r := range file.Routes {
		for _, key := range append([]string{r.Preferred, r.MigrationTarget}, r.Aliases...) {
			if key != "" {
				if err := s.scheduleFrom(rawURLs[key], "", 0, inventoryCandidate, true); err != nil {
					return nil, err
				}
			}
		}
	}
	s.discovery.Inventory = file.Routes
	return priority, nil
}

// Discovery returns the redacted run inputs after discovery has finished.
// Consumers treat the slices as immutable.
func (s *Scheduler) Discovery() *seo.Discovery {
	s.discoveryMu.Lock()
	defer s.discoveryMu.Unlock()
	d := s.discovery
	if !d.Declared && len(d.Inventory) == 0 && len(d.Manifests) == 0 {
		return nil
	}
	return &d
}
