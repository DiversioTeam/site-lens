package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/DiversioTeam/site-lens/internal/normalize"
)

// ReleaseContract applies only to the declared, origin-relative cohort. The
// same path must be observed in both runs. There is no implicit host alias.
type ReleaseContract struct {
	Version         int             `json:"version"`
	BaseOrigin      string          `json:"base_origin"`
	TargetOrigin    string          `json:"target_origin"`
	Environment     string          `json:"environment"`
	SourceRevision  string          `json:"source_revision,omitempty"`
	MinimumCoverage int             `json:"minimum_coverage_percent"`
	Routes          []ReleaseRoute  `json:"routes"`
	Waivers         []ReleaseWaiver `json:"waivers,omitempty"`
}

type ReleaseRoute struct {
	MigrationTarget string   `json:"migration_target,omitempty"`
	Path            string   `json:"path"`
	Owner           string   `json:"owner"`
	Family          string   `json:"family"`
	Visibility      string   `json:"visibility"`
	Optional        bool     `json:"optional,omitempty"`
	Allowed         []string `json:"allowed_differences,omitempty"`
}

type ReleaseWaiver struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Owner   string `json:"owner"`
	Reason  string `json:"reason"`
	Expires string `json:"expires"`
}

// Waivers are limited to exact path and control pairs. Coverage, profile and
// execution failures cannot be waived.
func ReleaseControls() []string {
	return []string{"migration_redirect", "http_failure", "unexpected_redirect", "public_noindex", "missing_exclusion", "snippet_restricted", "canonical_changed", "canonical_invalid", "canonical_conflict", "missing_title", "template_variable_leak", "broken_internal_link", "provider_policy_mismatch"}
}

var revisionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)

func ValidRevision(value string) bool { return revisionPattern.MatchString(value) }

func ReleaseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#%") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("expected a plain absolute HTTP(S) origin with no path, credentials, query or fragment")
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return "", errors.New("invalid origin port")
		}
	}
	n, err := normalize.Normalize(u.String())
	return strings.TrimSuffix(n, "/"), err
}

func LoadReleaseContract(path string) (ReleaseContract, error) {
	var c ReleaseContract
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	const max = 4 << 20
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return c, err
	}
	if len(b) > max {
		return c, errors.New("release contract exceeds 4 MiB")
	}
	return ParseReleaseContract(b)
}

// ParseReleaseContract also validates contracts embedded in a review plan.
func ParseReleaseContract(b []byte) (ReleaseContract, error) {
	var c ReleaseContract
	if len(b) > 4<<20 {
		return c, errors.New("release contract exceeds 4 MiB")
	}
	// Reject duplicate keys, nulls and objects that differ only by case. The
	// standard decoder alone would silently accept the last duplicate.
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := checkJSONValue(dec, 0); err != nil {
		return c, err
	}
	dec = json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("decode release contract: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return c, errors.New("expected one release contract")
	}
	err := c.Validate()
	return c, err
}

func checkJSONValue(dec *json.Decoder, depth int) error {
	if depth > 8 {
		return errors.New("release contract nesting too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return errors.New("null is not allowed in a release contract")
	}
	if d, ok := tok.(json.Delim); ok {
		seen := map[string]bool{}
		for dec.More() {
			if d == '{' {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || seen[name] || strings.ToLower(name) != name {
					return errors.New("release keys must be unique and lowercase")
				}
				seen[name] = true
			}
			if err := checkJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		_, err = dec.Token()
	}
	return err
}

func (c *ReleaseContract) Validate() error {
	if c.Version != 1 || len(c.Routes) < 1 || len(c.Routes) > 10000 || len(c.Waivers) > 10000 || c.MinimumCoverage < 1 || c.MinimumCoverage > 100 {
		return errors.New("release contract requires version 1, 1–10000 routes, at most 10000 waivers and minimum_coverage_percent between 1 and 100")
	}
	var err error
	if c.BaseOrigin, err = ReleaseOrigin(c.BaseOrigin); err != nil {
		return fmt.Errorf("base_origin: %w", err)
	}
	if c.TargetOrigin, err = ReleaseOrigin(c.TargetOrigin); err != nil {
		return fmt.Errorf("target_origin: %w", err)
	}
	switch c.Environment {
	case "preview":
		if c.BaseOrigin == c.TargetOrigin {
			return errors.New("preview requires distinct production and preview origins")
		}
	case "production":
		if c.BaseOrigin != c.TargetOrigin {
			return errors.New("production requires the same base and target origin")
		}
	default:
		return errors.New("environment must be production or preview")
	}
	if c.SourceRevision != "" && !ValidRevision(c.SourceRevision) {
		return errors.New("invalid source_revision")
	}
	// Compare route identities the same way as the evidence lookup. Waivers
	// and control IDs still refer to the exact contract spelling.
	seen := map[string]bool{}
	identities := map[string]bool{}
	for i, r := range c.Routes {
		key, keyErr := normalize.Normalize(r.Path)
		if keyErr != nil || !validRoutePath(r.Path) || identities[key] || !releaseLabel(r.Family, 120) || !releaseLabel(r.Owner, 120) || (r.Visibility != "public" && r.Visibility != "excluded" && r.Visibility != "redirect") {
			return fmt.Errorf("invalid or duplicate release route %d: check path, owner, family and visibility", i+1)
		}
		if r.Visibility == "redirect" {
			dest, destErr := normalize.Normalize(r.MigrationTarget)
			if destErr != nil || !validRoutePath(r.MigrationTarget) || dest == key || len(r.Allowed) > 0 {
				return fmt.Errorf("route %d requires a distinct migration_target and no preview differences", i+1)
			}
		} else if r.MigrationTarget != "" {
			return fmt.Errorf("migration_target requires redirect visibility on route %d", i+1)
		}
		seen[r.Path] = true
		identities[key] = true
		allowed := map[string]bool{}
		for _, a := range r.Allowed {
			if c.Environment != "preview" || allowed[a] || (a != "preview_noindex" && a != "production_canonical") || (a == "preview_noindex" && r.Visibility != "public") {
				return fmt.Errorf("invalid allowed difference on route %d", i+1)
			}
			allowed[a] = true
		}
	}
	waived := map[[2]string]bool{}
	for i, w := range c.Waivers {
		_, err := time.Parse(time.DateOnly, w.Expires)
		key := [2]string{w.Path, w.Code}
		if err != nil || !seen[w.Path] || waived[key] || !slices.Contains(ReleaseControls(), w.Code) || !releaseLabel(w.Owner, 120) || !releaseLabel(w.Reason, 500) {
			return fmt.Errorf("invalid or duplicate waiver %d: check path, control, owner, reason and expiry", i+1)
		}
		waived[key] = true
	}
	return nil
}

func releaseLabel(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}

func validRoutePath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || len(path) > 8192 || strings.ContainsAny(path, "\r\n\t #\\") || normalize.RedactURL(path) != path {
		return false
	}
	u, err := url.ParseRequestURI(path)
	if err != nil || u.IsAbs() || u.Host != "" || u.String() != path {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}
