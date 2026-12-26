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
	// Words that name a secret wherever they stand in a parameter name. "code" and
	// "key" do so only alone or beside a word such as api: country_code and
	// sort_key are ordinary.
	credentialKey = regexp.MustCompile(`(?:^|[-_.])(?:auth|authorization|bearer|credential|jwt|password|passwd|secret|csrf|xsrf|session|sessionid|jsessionid|phpsessid|sid|sig|signature|token)(?:$|[-_.])` +
		`|(?:token|secret|password|passwd)$` +
		`|^(?:code|key|pass|pw|pwd|magic[-_.]?link|otp|passcode|awsaccesskeyid|googleaccessid)$` +
		`|(?:^|[-_.])(?:auth|access|reset|recovery|verify|verification|confirm|confirmation|activation|login|invite|invitation|security|otp|pass)[-_.]?code$` +
		`|(?:^|[-_.])(?:api|auth|access|private|secret|signing|encryption|client|consumer|license|reset|activation|share|sharing)[-_.]?key(?:[-_.]?id)?$`)
	jsonName    = regexp.MustCompile(`"([^"]+)"[\s+]*:[\s+]*"[^"]`)
	digests     = regexp.MustCompile(`redacted-[a-f0-9]{32}`)
	digestValue = regexp.MustCompile(`^redacted-[a-f0-9]{32}$`)
	// One address and nothing else. In text, a quote or a space ends an address.
	oneAddress  = regexp.MustCompile(`^(?:(?:[A-Za-z][A-Za-z0-9+.-]*:)?//|[/?])\S*$`)
	hostAndPort = regexp.MustCompile(`^(?:localhost|[^:()\[\],']+\.[^:()\[\],']+):[0-9]+[()\[\],]`)
)

// Redact removes URL userinfo and replaces known credential parameters with
// stable opaque IDs. Preserve distinct signed links and repeated parameters.
// Intended for URL fields and URL examples in human-readable text, never
// for requests or as a general-purpose scrubber for arbitrary page content.
func Redact(s string) string {
	if !strings.ContainsAny(s, "@?&;#") {
		return s
	}
	if oneAddress.MatchString(s) {
		return RedactURL(s)
	}
	s = hideUserInfo(s)
	var out strings.Builder
	for s != "" {
		end := strings.IndexAny(s, " \t\r\n\f\"<>")
		if end < 0 {
			end = len(s)
		}
		word, _ := hideFields(s[:end])
		out.WriteString(word)
		if end < len(s) {
			end++
			out.WriteByte(s[end-1])
		}
		s = s[end:]
	}
	return out.String()
}

// RedactURL is Redact for one address. A quote or a space belongs to it here.
func RedactURL(s string) string {
	// What is left after one pass can read like a name and password.
	for range 4 {
		next, _ := hideFields(hideUserInfo(s))
		if next == s {
			break
		}
		s = next
	}
	return s
}

// SecretName reports an address with a parameter that is meant for a secret,
// also when it is empty or hidden already.
func SecretName(s string) bool {
	_, found := hideFields(s)
	return found
}

func hideUserInfo(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	return userInfo.ReplaceAllStringFunc(s, func(match string) string {
		start := strings.Index(match, "//") + 2
		if besideEmail(match[start : len(match)-1]) {
			return match
		}
		return match[:start]
	})
}

// besideEmail reports text such as site.test(info in site.test(info@mail.test).
// A name with a password always has a colon.
func besideEmail(user string) bool {
	user = strings.ReplaceAll(user, "mailto:", "")
	if hostAndPort.MatchString(user) {
		_, user, _ = strings.Cut(user, ":")
	}
	return strings.ContainsAny(user, "()[],'") && !strings.Contains(user, ":")
}

// hideFields replaces the secrets in the parameters of one address. Everything
// that asks for secrets uses it, so that no two answers can differ.
func hideFields(s string) (hidden string, found bool) {
	var out strings.Builder
	query := strings.IndexAny(s, "?#&")
	if query < 0 {
		query = len(s)
	}
	// In a path, only a parameter after a semicolon counts.
	for i, part := range strings.Split(s[:query], ";") {
		if i > 0 {
			out.WriteByte(';')
		}
		name, value, ok := strings.Cut(part, "=")
		if i == 0 || !ok || strings.Contains(name, "/") || !secretName(name, value) && !encodedSecret(value) {
			out.WriteString(part)
			continue
		}
		found = true
		rest := ""
		// A session ID in a path ends at the next segment.
		switch key, _ := url.QueryUnescape(name); strings.ToLower(key) {
		case "jsessionid", "phpsessid", "sessionid", "sid":
			if end := strings.IndexByte(value, '/'); end >= 0 {
				value, rest = value[:end], value[end:]
			}
		}
		out.WriteString(name + "=" + opaque(value) + rest)
	}
	for s = s[query:]; s != ""; {
		out.WriteByte(s[0])
		end := strings.IndexAny(s[1:], "&;#") + 1
		if end == 0 {
			end = len(s)
		}
		field := s[1:end]
		s = s[end:]
		// A second question mark can belong to the value. Without a secret in
		// front of it, it starts the query of a nested address.
		for encoded := encodedSecret(field); ; {
			part, _, more := strings.Cut(field, "?")
			if start := secretStart(part, encoded); start > 0 {
				found = true
				out.WriteString(field[:start] + opaque(field[start:]))
				break
			}
			if encoded { // The equals sign can be encoded too.
				found = true
				out.WriteString(opaque(field))
				break
			}
			out.WriteString(part)
			if !more {
				break
			}
			out.WriteByte('?')
			field = field[len(part)+1:]
		}
	}
	return out.String(), found
}

// secretStart returns where the secret in one parameter begins, or 0. A second
// name can stand in the value, as in state=token=secret.
func secretStart(part string, encoded bool) int {
	name, value, ok := strings.Cut(part, "=")
	if !ok {
		return 0
	}
	start := len(name) + 1
	if encoded || secretName(name, value) {
		return start
	}
	for {
		name, value, ok = strings.Cut(value, "=")
		if !ok {
			return 0
		}
		start += len(name) + 1
		if credential(unescape(name), value) {
			return start
		}
	}
}

func secretName(name, value string) bool {
	key, err := url.QueryUnescape(name)
	return err != nil || credential(key, value)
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
			at := strings.LastIndexByte(host, '@')
			if user := host[:max(at, 0)]; at >= 0 && !besideEmail(user) && (strings.Contains(user, ":") || !strings.ContainsAny(user, " \t\r\n")) {
				return true
			}
			rest = after
		}
		for _, field := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("&;#", r) }) {
			for more := true; more; {
				var part string
				part, _, more = strings.Cut(field, "?")
				for start, v := 0, part; ; {
					key, rest, ok := strings.Cut(v, "=")
					if !ok {
						break
					}
					start, v = start+len(key)+1, rest
					if credential(key, v) && field[start:] != opaque(field[start:]) {
						return true
					}
				}
				field = field[min(len(field), len(part)+1):]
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

// opaque keeps an empty value and one that is hidden already. A closing quote
// belongs to the text around the address.
func opaque(value string) string {
	end := len(value)
	if i := strings.LastIndexByte(value, '\''); i >= 0 && strings.Trim(value[i:], "'),.]}") == "" {
		end = i
	}
	if end == 0 || digestValue.MatchString(value[:end]) {
		return value
	}
	digest := sha256.Sum256([]byte(value[:end]))
	return "redacted-" + hex.EncodeToString(digest[:16]) + value[end:]
}

// A key that is hidden already must not make a short value long.
func longPolicy(value string) bool {
	if digest := digests.FindStringIndex(value); digest != nil && digest[0] == 0 {
		return true
	}
	return len(value) >= 40 && len(digests.ReplaceAllString(value, "")) >= 40
}

var brackets = strings.NewReplacer("[", ".", "]", "")

// credential reads auth[token] like auth.token. A signed policy is long. Other
// uses of that word, as in policy=shipping, are short.
func credential(key, value string) bool {
	key = strings.ToLower(brackets.Replace(key))
	return credentialKey.MatchString(key) || key == "policy" && longPolicy(value)
}
