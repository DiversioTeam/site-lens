// Package normalize provides URL normalization and uniqueness rules.
// Normalized URLs are used as canonical keys for deduplication across
// crawled pages, link targets, and storage.
package normalize

import (
	"net/url"
	"strings"
)

const Version = "url-v6"

// HTTPHost returns a canonical DNS spelling with an optional non-default
// port. Do not copy a comparison key's redacted query into a request.
func HTTPHost(u *url.URL) (string, error) {
	host, err := ASCIIHost(u.Hostname())
	if err != nil {
		return "", err
	}
	return stripDefaultPort(hostPort(host, u.Port()), u.Scheme), nil
}

// Origin returns the scheme and canonical host including any non-default port.
func Origin(u *url.URL) string {
	host, err := HTTPHost(u)
	if err != nil || host == "" {
		return ""
	}
	return u.Scheme + "://" + host
}

// Secure returns the HTTPS form of an old HTTP link from an HTTPS page to its own
// host, both on default ports, or "" for any other link. Browsers try it first.
func Secure(source, target string) string {
	from, err := url.Parse(source)
	if err != nil || from.Scheme != "https" {
		return ""
	}
	to, err := url.Parse(target)
	if err != nil || to.Scheme != "http" || to.User != nil {
		return ""
	}
	to.Host = stripDefaultPort(to.Host, "http")
	to.Scheme = "https"
	if to.Port() != "" || Origin(to) == "" || Origin(to) != Origin(from) {
		return ""
	}
	return to.String()
}

// SecureKey is the comparison key of the Secure form, or "".
func SecureKey(source, target string) string {
	secure := Secure(source, target)
	if secure == "" {
		return ""
	}
	key, _ := Normalize(secure)
	return key
}

// Normalize builds a comparison key without modifying the request. Keep the
// original host, escaped path and query ordering. Even repeated slashes or
// query keys can identify different resources. Never fetch this key.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}

	// Lowercase scheme and host
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Host != "" {
		host, err := HTTPHost(u)
		if err != nil {
			return "", err
		}
		u.Host = host
	}
	u.RawPath = PathKey(*u)
	// Use escaped segments so %2F and repeated slashes keep their meaning.
	if u.Host != "" && strings.Contains(u.RawPath, "/.") {
		u = u.ResolveReference(u)
	}
	u.RawQuery = comparisonEscapes(u.RawQuery)

	// HTTP origin-form serializes an empty request target as "/".
	if u.Host != "" && u.Path == "" && (u.Scheme == "https" || u.Scheme == "http") {
		u.Path = "/"
	}
	u.User = nil
	u.Fragment = ""
	u.RawFragment = ""
	return RedactURL(u.String()), nil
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
	result := u.Host + u.EscapedPath()
	if u.RawQuery != "" || u.ForceQuery {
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

// Escape bytes in place so repeated keys, escapes and literal plus signs survive.
func EscapeQuery(raw string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		badEscape := false
		if c == '%' {
			_, err := url.PathUnescape(raw[i:min(i+3, len(raw))])
			badEscape = err != nil
		}
		if badEscape || c <= ' ' || c >= 127 || strings.ContainsRune("\"<>#'\\^`{|}", rune(c)) {
			out.WriteByte('%')
			out.WriteByte(hex[c>>4])
			out.WriteByte(hex[c&15])
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

// EmailPath identifies a script-decoded email link, not an HTTP document.
func EmailPath(u *url.URL) bool {
	return u != nil && strings.HasPrefix(u.Path, "/cdn-cgi/l/email-protection")
}

// OutsideSeedPath compares complete path segments, keeping encoded slashes.
func OutsideSeedPath(seed, raw string) bool {
	start, err := url.Parse(seed)
	if err != nil {
		return false
	}
	prefix := strings.TrimRight(start.EscapedPath(), "/")
	if prefix == "" {
		return false
	}
	u, err := url.Parse(raw)
	return err != nil || Origin(start) != Origin(u) || u.EscapedPath() != prefix && !strings.HasPrefix(u.EscapedPath(), prefix+"/")
}

// Destination follows captured redirects and refreshes without fetching them.
func Destination(start string, moves map[string]string) string {
	key, _ := Normalize(start)
	for range len(moves) {
		next := moves[key]
		if next == "" || next == key {
			break
		}
		key = next
	}
	return key
}
