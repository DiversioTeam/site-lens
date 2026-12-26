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
