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
	userInfo = regexp.MustCompile(`(?i)((?:[a-z][a-z0-9+.-]*:|^|[\s"'(<=,;])//)(?:[!$-.0-;=@A-Z\[-~]|\p{L}|\p{M}|\p{N})+@`)
	// In a path, a parameter after a semicolon ends at the next segment.
	queryField = regexp.MustCompile(`(?:[?&#][^?&;#=\s"<>]*|;[^/?&;#=\s"<>]+)=[^?&;#\s"'<>]*`)
	// Words that name a secret wherever they stand in a parameter name. "code" and
	// "key" do so only alone or beside a word such as api: country_code and
	// sort_key are ordinary.
	credentialKey = regexp.MustCompile(`(?:^|[-_.])(?:auth|authorization|bearer|credential|jwt|password|passwd|secret|csrf|xsrf|session|sessionid|jsessionid|phpsessid|sid|sig|signature|token)(?:$|[-_.])` +
		`|(?:token|secret|password|passwd)$` +
		`|^(?:code|key|pass|pw|pwd|magic[-_.]?link|otp|passcode|awsaccesskeyid|googleaccessid)$` +
		`|(?:^|[-_.])(?:auth|access|reset|recovery|verify|verification|confirm|confirmation|activation|login|invite|invitation|security|otp|pass)[-_.]?code$` +
		`|(?:^|[-_.])(?:api|auth|access|private|secret|signing|encryption|client|consumer|license|reset|activation|share|sharing)[-_.]?key(?:[-_.]?id)?$`)
	jsonName    = regexp.MustCompile(`"([^"]+)"\s*:\s*"[^"]`)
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
		// A second question mark can belong to the value. Scan past it
		// only for a secret, so nested links in plain values are still checked.
		tail := ""
		if name[0] != ';' && end < len(s) && s[end] == '?' {
			tail = s[end:]
			if i := strings.IndexAny(tail, "&;# \t\r\n\f\"'<>"); i >= 0 {
				tail = tail[:i]
			}
		}
		if err == nil && !credential(key, value) && !encodedSecret(value+tail) {
			continue
		}
		value += tail
		end += len(tail)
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

// SecretField reports whether a raw query field holds a credential, by its name
// or inside its value. It reads the whole field, also behind a quote or a space.
func SecretField(name, value string) bool {
	key, err := url.QueryUnescape(name)
	return err != nil || credential(key, value) || encodedSecret(value)
}

// A parameter can hold a whole address, encoded once more at each level.
const maxNestedAddresses = 4

// encodedSecret looks for a secret in the decoded layers of a value. Escaped
// quotes, spaces and plus signs belong to the value here, so nothing ends early.
// The caller hides the whole value. Deeper layers than anyone needs count as one.
func encodedSecret(value string) bool {
	for range maxNestedAddresses {
		next := unescape(value)
		if next == value {
			return false
		}
		value = next
		for rest := value; ; {
			_, after, ok := strings.Cut(rest, "//")
			if !ok {
				break
			}
			host := after
			if i := strings.IndexAny(after, "/?#"); i >= 0 {
				host = after[:i]
			}
			// Words between an address and an email address are a sentence.
			user, _, ok := strings.Cut(host, "@")
			if ok && (strings.Contains(user, ":") || !strings.ContainsAny(user, " \t\r\n")) {
				return true
			}
			rest = after
		}
		for _, field := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("?&;#", r) }) {
			key, v, ok := strings.Cut(field, "=")
			if ok && v != "" && !digestValue.MatchString(v) && credential(key, v) {
				return true
			}
		}
		for _, match := range jsonName.FindAllStringSubmatch(value, -1) {
			if credential(match[1], "") {
				return true
			}
		}
	}
	return unescape(value) != value
}

// unescape skips a broken escape, which must not protect the rest.
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if b, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				out.WriteByte(b[0])
				i += 2
				continue
			}
		}
		out.WriteByte(s[i])
	}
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
