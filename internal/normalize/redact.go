package normalize

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"strings"
)

var (
	userInfo      = regexp.MustCompile(`(?i)((?:https?:|^|[\s"'(<])//)[^/?#\s]+@`)
	queryField    = regexp.MustCompile(`[?&#;][^/?&;#=\s"<>]+=[^?&;#\s"'<>]*`)
	credentialKey = regexp.MustCompile(`^(auth|authorization|bearer|code|credential|jwt|key|password|passwd|secret|session|session[-_.]?id|jsessionid|phpsessid|sid|sig|signature|token|accesskeyid|access[-_.]?token|refresh[-_.]?token|id[-_.]?token|client[-_.]?secret|(?:api|auth|private|secret)[-_.]?key|x-(?:amz|goog)-(?:signature|credential|security-token))$`)
	digestValue   = regexp.MustCompile(`^redacted-[a-f0-9]{32}$`)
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
	return queryField.ReplaceAllStringFunc(s, func(field string) string {
		name, value, _ := strings.Cut(field, "=")
		key, err := url.QueryUnescape(name[1:])
		if err == nil && !credentialKey.MatchString(strings.ToLower(key)) {
			return field
		}
		// A path parameter ends at the next path segment. A query
		// credential can contain slashes and must be hidden in full.
		suffix := ""
		if name[0] == ';' {
			switch strings.ToLower(key) {
			case "jsessionid", "phpsessid", "sessionid", "sid":
				if i := strings.IndexByte(value, '/'); i >= 0 {
					value, suffix = value[:i], value[i:]
				}
			}
		}
		if value == "" || digestValue.MatchString(value) {
			return field
		}
		digest := sha256.Sum256([]byte(value))
		return name + "=redacted-" + hex.EncodeToString(digest[:16]) + suffix
	})
}
