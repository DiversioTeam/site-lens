package normalize

import (
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "lowercase scheme and host",
			raw:  "HTTP://Example.Com/Path",
			want: "http://example.com/Path",
		},
		{
			name: "strip default HTTP port",
			raw:  "http://example.com:80/page",
			want: "http://example.com/page",
		},
		{
			name: "strip default HTTPS port",
			raw:  "https://example.com:443/page",
			want: "https://example.com/page",
		},
		{
			name: "keep non-default port",
			raw:  "http://example.com:8080/page",
			want: "http://example.com:8080/page",
		},
		{
			name: "remove fragment",
			raw:  "http://example.com/page#section",
			want: "http://example.com/page",
		},
		{
			name: "keep double slashes",
			raw:  "http://example.com//a//b",
			want: "http://example.com//a//b",
		},
		{
			name: "preserve query params",
			raw:  "http://example.com?a=1&c=3&b=2",
			want: "http://example.com/?a=1&c=3&b=2",
		},
		{
			name: "preserve www prefix",
			raw:  "http://www.example.com/page",
			want: "http://www.example.com/page",
		},
		{
			name: "full normalization",
			raw:  "HTTP://www.Example.Com:80//a//b?z=1&a=2#foo",
			want: "http://www.example.com//a//b?z=1&a=2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Normalize(tt.raw)
			if err != nil {
				t.Fatalf("Normalize(%q) error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("Normalize(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestNormalizeKey(t *testing.T) {
	key, err := NormalizeKey("http://www.example.com/page?x=1")
	if err != nil {
		t.Fatal(err)
	}
	if key != "www.example.com/page?x=1" {
		t.Errorf("NormalizeKey = %q, want %q", key, "www.example.com/page?x=1")
	}
}

func TestNormalize_Invalid(t *testing.T) {
	_, err := Normalize("://bad-url")
	if err == nil {
		t.Error("expected error for invalid URL")
	}
}

func TestDistinctRequestIdentities(t *testing.T) {
	seen := map[string]bool{}
	for _, path := range []string{"/a/b", "/a//b", "/a//alice@team", "/a//bob@team", "/a%2Fb", "/a/b?a=2&b=1", "/a/b?b=1&a=2", "/a/b?a=1&a=2", "/a/b?a=2&a=1", "/a/b?sig=abc", "/a/b?sig=def"} {
		key, err := NormalizeKey("https://example.org" + path)
		if err != nil || seen[key] {
			t.Fatalf("%s shares a key or failed: %q %v", path, key, err)
		}
		seen[key] = true
	}
}

func TestRedactURLAndExamples(t *testing.T) {
	const raw = "visit https://me:secret@example.org/item?access_token=hidden&color=blue&%73ig=hidden or /pdf?X-Amz-Signature=hidden"
	got := Redact(raw)
	if strings.Contains(got, "hidden") || strings.Contains(got, "secret") || !strings.Contains(got, "color=blue") || Redact(got) != got {
		t.Fatal(got)
	}
}

func TestUnreservedIdentity(t *testing.T) {
	if got := MustNormalize("https://a.test/%7eme/%41%2f?q=%61+%26"); got != "https://a.test/~me/A%2F?q=a+%26" {
		t.Fatal(got)
	}
}

func TestDotSegments(t *testing.T) {
	for raw, want := range map[string]string{"/dir/sub/../leaf": "/dir/leaf", "/a//b/./": "/a//b/", "/x/%2e%2E/a%2Fb?x=1": "/a%2Fb?x=1", "/%7e": "/~"} {
		const base = "https://site.test"
		if got := MustNormalize(base + raw); got != base+want {
			t.Errorf("%s: %s", raw, got)
		}
	}
}

func TestQueryHexCase(t *testing.T) {
	if MustNormalize("https://a.test/?q=%c3%a9") != MustNormalize("https://a.test/?q=%C3%A9") {
		t.Error("same bytes, different keys")
	}
}

func TestSecureKey(t *testing.T) {
	const page = "https://example.test/start"
	for _, tc := range []struct{ source, target, want string }{
		{page, "http://example.test/a?b=1#c", "https://example.test/a?b=1"},
		{page, "http://EXAMPLE.test:80/a%2Fb", "https://example.test/a%2Fb"},
		{page, "http://example.test", "https://example.test/"},
		{"https://example.test:443/", "http://example.test/", "https://example.test/"},
		{"https://b\u00fccher.test/", "http://xn--bcher-kva.test/a", "https://xn--bcher-kva.test/a"},
		{page, "https://example.test/a", ""},
		{page, "http://www.example.test/a", ""},
		{page, "http://example.test:8080/a", ""},
		{page, "http://example.test:443/a", ""},
		{page, "http://name:word@example.test/a", ""},
		{page, "http://other.test/a", ""},
		{page, "ftp://example.test/a", ""},
		{page, "/a", ""},
		{page, "http://", ""},
		{"https://example.test:8443/", "http://example.test/a", ""},
		{"http://example.test/", "http://example.test/a", ""},
		{"", "http://example.test/a", ""},
	} {
		if got := SecureKey(tc.source, tc.target); got != tc.want {
			t.Errorf("%s from %s: got %q, want %q", tc.target, tc.source, got, tc.want)
		}
	}
}
