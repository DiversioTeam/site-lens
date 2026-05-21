package normalize

import "testing"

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
			name: "collapse double slashes",
			raw:  "http://example.com//a//b",
			want: "http://example.com/a/b",
		},
		{
			name: "sort query params",
			raw:  "http://example.com?a=1&c=3&b=2",
			want: "http://example.com?a=1&b=2&c=3",
		},
		{
			name: "strip www prefix",
			raw:  "http://www.example.com/page",
			want: "http://example.com/page",
		},
		{
			name: "full normalization",
			raw:  "HTTP://www.Example.Com:80//a//b?z=1&a=2#foo",
			want: "http://example.com/a/b?a=2&z=1",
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
	if key != "example.com/page?x=1" {
		t.Errorf("NormalizeKey = %q, want %q", key, "example.com/page?x=1")
	}
}

func TestNormalize_Invalid(t *testing.T) {
	_, err := Normalize("://bad-url")
	if err == nil {
		t.Error("expected error for invalid URL")
	}
}
