package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProfileCanonicalOriginValidation(t *testing.T) {
	profileWith := func(origin string) []byte {
		quoted, err := json.Marshal(origin)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(strings.Replace(simpleProfile, `"templates":`, `"canonical_origin":`+string(quoted)+`,"templates":`, 1))
	}
	for _, origin := range []string{"https://example.org", "https://www.example.org:8443", "https://xn--bcher-kva.example", "https://[2001:db8::7]:65535"} {
		p, err := ParseProfile(profileWith(origin))
		if err != nil || p.CanonicalOrigin != origin {
			t.Fatalf("valid origin %q: %+v %v", origin, p, err)
		}
	}
	for _, origin := range []string{"", "//example.org", "http://example.org", "file:///a", "https://", "https:///example.org", "https://example.org/", "https://example.org/a", "https://example.org/?a", "https://example.org?", "https://example.org#", "https://example.org#example", "https://user:private-value@example.org", "https://user@example.org", "https://example.org?token=private-value", "https://example.org:0", "https://example.org:65536", "https://example.org:", "https://example.org:0443", "https://example.org:443", "https://Example.org", "HTTPS://example.org", "https://example.org.", "https://..", "https://a..example", "https://*.example.org", "https://[fe80::1%25en0]", "https://[broken]", "https://example.org\n", " https://example.org", "https://example.org\t", "https://example.org\x7f", "https://example.org\u0085", "https://example.org\\bad", "https://example.org%2fpath", "https://" + strings.Repeat("x", 64) + ".example.org"} {
		if _, err := ParseProfile(profileWith(origin)); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Errorf("accepted or disclosed invalid origin %q", origin)
		}
	}
	for _, raw := range []string{
		strings.Replace(simpleProfile, `"templates":`, `"canonical_origin":null,"templates":`, 1),
		strings.Replace(simpleProfile, `"templates":`, `"canonical_origin":"https://example.org","canonical_origin":"https://other.example","templates":`, 1),
		strings.Replace(simpleProfile, `"checks":`, `"canonical_origin":"https://example.org","checks":`, 1),
	} {
		if _, err := ParseProfile([]byte(raw)); err == nil {
			t.Fatal("invalid override shape accepted")
		}
	}
}
