package normalize

import (
	"strings"
	"testing"
)

func TestWholeCredentials(t *testing.T) {
	const benign = "/item?country_code=US&postal_code=1&sort_key=price&policy=shipping"
	if got := Redact(benign); got != benign {
		t.Error(got)
	}
	for _, name := range []string{"key", "TOKEN", "sid", "api_key", "access_token", "phpsessid", "session_id", "jsessionid"} {
		got := Redact("/?" + name + "=private")
		if strings.Contains(got, "private") || Redact(got) != got {
			t.Error(got)
		}
	}
}

func TestSessionPathKeepsFollowingSegments(t *testing.T) {
	got := Redact("/shop;jsessionid=private/guide?sort_key=price")
	if strings.Contains(got, "private") || !strings.HasSuffix(got, "/guide?sort_key=price") || Redact(got) != got {
		t.Fatal(got)
	}
}

// A name that holds a token or a secret is masked whatever stands before it.
// "key" and "code" alone say too little: country_code and sort_key are no secrets.
func TestCompoundCredentials(t *testing.T) {
	for _, name := range []string{
		"oauth_token", "oauth_token_secret", "access_key_id", "access_key", "auth_token", "csrf_token", "csrfToken", "session_token", "app_secret", "user_password",
		"X-Amz-Security-Token", "api.key", "apiKey", "authToken", "private-key", "accessKeyId", "client_secret", "OAuth_Token",
	} {
		got := Redact("https://example.test/?" + name + "=open-sesame&page=2")
		if strings.Contains(got, "open-sesame") || !strings.HasSuffix(got, "&page=2") {
			t.Errorf("%s: %s", name, got)
		}
	}
	for _, name := range []string{"country_code", "postal_code", "sort_key", "policy", "keyword", "monkey", "broken", "design", "sidebar", "authors", "codec"} {
		if raw := "https://example.test/?" + name + "=blue"; Redact(raw) != raw {
			t.Errorf("%s was masked", name)
		}
	}
}

func TestQuestionMarkInCredential(t *testing.T) {
	for _, raw := range []string{"/?%74oken=secret?private-value&x=1", "/?next=/path?code=private-value&x=1", "/?sid=secret?key=private-value&x=1", "/path;sid=secret/page?token=private-value&x=1"} {
		got := Redact(raw)
		if strings.Contains(got, "secret") || strings.Contains(got, "private-value") || !strings.HasSuffix(got, "&x=1") || Redact(got) != got {
			t.Fatal(got)
		}
	}
}
