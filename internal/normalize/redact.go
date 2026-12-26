package normalize

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"strings"
)

var (
	// A name and password end before a bracket, a quote or a sign such as a long
	// dash. Text can hold an address and an email address side by side.
	userInfo   = regexp.MustCompile(`(?i)((?:https?:|^|[\s"'(<=,;])//)(?:[!$-.0-;=@A-Z\[-~]|\p{L}|\p{M}|\p{N})+@`)
	queryField = regexp.MustCompile(`[?&#;][^/?&;#=\s"<>]+=[^?&;#\s"'<>]*`)
	// Words that name a secret wherever they stand in a parameter name. "code" and
	// "key" do so only alone or beside a word such as api: country_code and
	// sort_key are ordinary.
	credentialKey = regexp.MustCompile(`(?:^|[-_.])(?:auth|authorization|bearer|credential|jwt|password|passwd|secret|session|sessionid|jsessionid|phpsessid|sid|sig|signature|token)(?:$|[-_.])` +
		`|(?:token|secret|password|passwd)$` +
		`|^(?:code|key|pass|pwd|otp|passcode|awsaccesskeyid|googleaccessid)$` +
		`|(?:^|[-_.])(?:auth|access|reset|recovery|verify|verification|confirm|confirmation|activation|login|invite|invitation|security|otp|pass)[-_.]?code$` +
		`|(?:^|[-_.])(?:api|auth|access|private|secret|signing|encryption|client|consumer|license|reset|activation)[-_.]?key(?:[-_.]?id)?$`)
	digestValue = regexp.MustCompile(`^redacted-[a-f0-9]{32}$`)
)

// Redact removes URL userinfo and replaces known credential parameters with
// stable opaque IDs. Preserve distinct signed links and repeated parameters.
// Intended for URL fields and URL examples in human-readable text, never
// for requests or as a general-purpose scrubber for arbitrary page content.
func Redact(s string) string { return redact(s, 0) }

// A parameter can hold a whole address, encoded once more at each level.
const maxNestedAddresses = 4

func redact(s string, depth int) string {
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
		if err == nil && !credential(key, value) {
			inner, err := url.QueryUnescape(value)
			if err != nil || inner == value || !strings.ContainsAny(inner, "=%@") {
				continue
			}
			clean := ""
			if depth < maxNestedAddresses {
				if clean = redact(inner, depth+1); clean == inner {
					continue
				}
			} else {
				clean = opaque(value)
			}
			out.WriteString(s[written : start+len(name)+1])
			out.WriteString(url.QueryEscape(clean))
			written = end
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
		out.WriteString(s[written : start+len(name)+1])
		out.WriteString(opaque(value))
		written = end
	}
	if written == 0 {
		return s
	}
	out.WriteString(s[written:])
	return out.String()
}

func opaque(value string) string {
	digest := sha256.Sum256([]byte(value))
	return "redacted-" + hex.EncodeToString(digest[:16])
}

// credential reads auth[token] like auth.token. A signed policy is long. Other
// uses of that word, as in policy=shipping, are short.
func credential(key, value string) bool {
	key = strings.ToLower(strings.NewReplacer("[", ".", "]", "").Replace(key))
	return credentialKey.MatchString(key) || key == "policy" && len(value) >= 40
}
