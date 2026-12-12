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
	credentialKey = regexp.MustCompile(`(^|[-_.])(auth|authorization|bearer|code|credential|jwt|key|apikey|password|passwd|secret|session|sessionid|sid|sig|signature|token|accesskeyid|policy|accesstoken|refreshtoken|idtoken|clientsecret|authkey)($|[-_.])`)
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
		if value == "" || digestValue.MatchString(value) {
			return field
		}
		digest := sha256.Sum256([]byte(value))
		return name + "=redacted-" + hex.EncodeToString(digest[:16])
	})
}
