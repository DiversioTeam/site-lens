// Package normalize provides URL normalization and uniqueness rules.
// Normalized URLs are used as canonical keys for deduplication across
// crawled pages, link targets, and storage.
package normalize

import (
	"net/url"
	"strings"
)

// Normalize returns a deterministic, deduplication-safe normalized URL.
//
// Rules:
//   - Scheme and host are lowercased.
//   - Default ports (80, 443) are stripped.
//   - Fragments (#...) are removed.
//   - Path is cleaned: double slashes collapsed, trailing slash behavior
//     is config-preserving (no blanket trailing-slash removal because
//     /page and /page/ may be distinct resources on some servers).
//   - Query parameters are sorted alphabetically.
//   - www. prefix is removed from the host portion.
//
// TODO: Strip known session/tracking query parameters (utm_*, fbclid,
// gclid, msclkid, etc.) — not yet implemented.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}

	// Lowercase scheme and host
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)

	// Strip default ports
	u.Host = stripDefaultPort(u.Host, u.Scheme)

	// Strip www. prefix
	u.Host = strings.TrimPrefix(u.Host, "www.")

	// Strip fragment
	u.Fragment = ""

	// Clean path: collapse double slashes
	u.Path = cleanPath(u.Path)

	// Sort query parameters
	if u.RawQuery != "" {
		u.RawQuery = sortQuery(u.Query())
	}

	return u.String(), nil
}

// NormalizeKey is like Normalize but also removes the scheme for
// use as a scheme-agnostic dedup key when desired.
func NormalizeKey(raw string) (string, error) {
	n, err := Normalize(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(n)
	if err != nil {
		return "", err
	}
	// Keep host+path+query only
	result := u.Host + u.Path
	if u.RawQuery != "" {
		result += "?" + u.RawQuery
	}
	return result, nil
}

// MustNormalize is a convenience wrapper that panics on error.
// Only use for string literals in tests.
func MustNormalize(raw string) string {
	n, err := Normalize(raw)
	if err != nil {
		panic(err)
	}
	return n
}

func stripDefaultPort(host, scheme string) string {
	if scheme == "http" && strings.HasSuffix(host, ":80") {
		return strings.TrimSuffix(host, ":80")
	}
	if scheme == "https" && strings.HasSuffix(host, ":443") {
		return strings.TrimSuffix(host, ":443")
	}
	return host
}

func cleanPath(path string) string {
	// Collapse double slashes
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	return path
}

func sortQuery(values url.Values) string {
	return values.Encode() // Go's Encode sorts keys alphabetically
}
