package normalize

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"strings"
)

var (
	userInfo   = regexp.MustCompile(`(?i)((?:https?:|^|[\s"'(<])//)[^/?#\s]+@`)
	queryField = regexp.MustCompile(`[?&#;][^/?&;#=\s"<>]+=[^?&;#\s"'<>]*`)
	// Words that name a secret wherever they stand in a parameter name. "code" and
	// "key" do so only alone or beside a word such as api: country_code and
	// sort_key are ordinary.
	credentialKey = regexp.MustCompile(`(?:^|[-_.])(?:auth|authorization|bearer|credential|jwt|password|passwd|secret|session|sessionid|jsessionid|phpsessid|sid|sig|signature|token)(?:$|[-_.])` +
		`|(?:token|secret|password|passwd)$` +
		`|^(?:code|key)$` +
		`|(?:^|[-_.])(?:api|auth|access|private|secret|signing|encryption)[-_.]?key(?:[-_.]?id)?$`)
	digestValue = regexp.MustCompile(`^redacted-[a-f0-9]{32}$`)
)

// Redact removes URL userinfo and replaces known credential parameters with
// stable opaque IDs. Preserve distinct signed links and repeated parameters.
// Intended for URL fields and URL examples in human-readable text, never
// for requests or as a general-purpose scrubber for arbitrary page content.
func Redact(s string) string {
	if strings.Contains(s, "@") {
		s = userInfo.ReplaceAllString(s, "$1")
	}
	if !strings.ContainsAny(s, "?&;#") {
		return s
	}
	var out strings.Builder
	written := 0
	for _, match := range queryField.FindAllStringIndex(s, -1) {
		start, end := match[0], match[1]
		if start < written {
			continue
		}
		name, value, _ := strings.Cut(s[start:end], "=")
		key, err := url.QueryUnescape(name[1:])
		if err == nil && !credentialKey.MatchString(strings.ToLower(key)) {
			continue
		}
		// A second question mark can belong to the value. Scan past it
		// only for credentials, so nested links in plain values are still checked.
		if name[0] != ';' && end < len(s) && s[end] == '?' {
			tail := s[end:]
			if i := strings.IndexAny(tail, "&;# \t\r\n\f\"'<>"); i >= 0 {
				tail = tail[:i]
			}
			value += tail
			end += len(tail)
		}
		if name[0] == ';' {
			// A session ID in a path ends at the next segment.
			switch strings.ToLower(key) {
			case "jsessionid", "phpsessid", "sessionid", "sid":
				if i := strings.IndexByte(value, '/'); i >= 0 {
					end -= len(value) - i
					value = value[:i]
				}
			}
		}
		if value == "" || digestValue.MatchString(value) {
			continue
		}
		digest := sha256.Sum256([]byte(value))
		out.WriteString(s[written : start+len(name)+1])
		out.WriteString("redacted-")
		out.WriteString(hex.EncodeToString(digest[:16]))
		written = end
	}
	if written == 0 {
		return s
	}
	out.WriteString(s[written:])
	return out.String()
}
