package normalize

import "testing"

func TestLocaleIdentities(t *testing.T) {
	const unicodeURL = "https://bücher.example/café/a%2Fb?b=2&a=1"
	const asciiURL = "https://xn--bcher-kva.example/caf%C3%A9/a%2Fb?b=2&a=1"
	for _, raw := range []string{unicodeURL, asciiURL, "https://BÜCHER.example:443/caf%c3%a9/a%2fb?b=2&a=1"} {
		key, err := Normalize(raw)
		if err != nil || key != asciiURL {
			t.Fatalf("key %q, %v", key, err)
		}
		if display := UnicodeURL(key); display != unicodeURL {
			t.Fatalf("display %q", display)
		}
	}
	if MustNormalize("https://bücher.example/café/a/b?b=2&a=1") == asciiURL {
		t.Fatal("encoded path separator lost")
	}
	if got := MustNormalize("http://[::1]:8080/a//b"); got != "http://[::1]:8080/a//b" {
		t.Fatalf("IPv6 host %s", got)
	}
}
