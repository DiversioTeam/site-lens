package normalize

import (
	"net/url"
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

func TestAddressBesideAnEmail(t *testing.T) {
	for _, s := range []string{
		`<https://site.test>;rel="canonical",<mailto:ops@site.test>;rel="author"`,
		"Visit https://site.test—info@mail.test", "公式サイトhttps://site.test（連絡先info@mail.test）", `"https://site.test" "info@mail.test"`,
		"See https://site.test(info@mail.test)", "[https://site.test](mailto:ops@site.test)", "https://site.test:8080(info@mail.test)", "https://site.test,info@mail.test",
		"fetch('https://site.test/?page=2', 'x')", "https://site.test/docs/token=1?page=2",
	} {
		if got := Redact(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	for _, s := range []string{
		"https://user:pw-secret@site.test/", "ftp://user:pw-secret@site.test/", "https://user:pre@pw-secret@site.test/", "https://me@mail.test:pw-secret@site.test/", "//user:pw-secret@site.test/", "5;url=//user:pw-secret@site.test/", "https://user,x:pw-secret@site.test/", "https://user:p!$&'()*+,;=pw-secret@site.test/", "https://üser:pw-secret@site.test/",
		"/?next=https%3A%2F%2Fuser%3Apw-secret%40site.test%2F", "https://user:1234'pw-secret@site.test/", "https://user:1234,pw-secret@site.test/",
		"/login?next=https%3A%2F%2Fuser%2Cx%40mail.test%3Apw-secret%40site.test%2F", "/login?next=https%3A%2F%2Fme%201%40mail.test%3Apw-secret%40site.test%2F",
	} {
		if got := Redact(s); strings.Contains(got, "pw-secret") || Redact(got) != got {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// Nothing stands beside an address in a field of its own.
func TestOneAddress(t *testing.T) {
	for _, s := range []string{
		"https://user:pa secret@site.test/x", `https://user:pa"secret@site.test/x`, "https://john.doe:12,secret@site.test/x", "https://john.doe:12[secret@site.test/x", `https:\\user:secret@site.test/x`, "https:/user:secret@site.test/x",
		`/cb?data={"token":"secret"}`, `/cb?data={"token": 77secret}`, `/cb?data={"token":["secret"]}`, `/cb?data={\"token\":\"secret\"}`, "/z?data=%7B%22token%22%3A77secret%7D", "/cb?next=https://user:pa secret@site.test/", "/cb?next=https://john.doe:12,secret@site.test/",
		"/cb?tokenId=secret", "/cb?SAMLResponse=secret", "/cb?oauth_verifier=secret",
	} {
		if got := RedactURL(s); strings.Contains(got, "secret") || RedactURL(got) != got {
			t.Error(s, got)
		}
	}
	for _, s := range []string{"/a?session_type=workshop&token_type=bearer&auth_method=email", `/a?filter={"color":"red","token":null}`, "/a?text=Look: https://site.test, mail info@mail.test", "/@name/x?u=info@mail.test", "mailto:info@mail.test"} {
		if got := RedactURL(s); got != s {
			t.Error(s, got)
		}
	}
}

// Go accepts a space in the query of an address.
func TestSpaceInAnAddress(t *testing.T) {
	for _, query := range []string{"token=part1 secret", "next=%2Fcb%3Ftoken%3Dpart1 secret", "Policy=redacted-and-then-forty-characters-of-the-secret", "Policy=redacted-0123456789abcdef0123456789abcdef'secret"} {
		raw := "https://site.test/?" + query + "&x=1"
		for _, got := range []string{MustNormalize(raw), RedactURL(raw)} {
			if strings.Contains(got, "secret") || !strings.HasSuffix(got, "&x=1") || RedactURL(got) != got {
				t.Error(query, got)
			}
		}
	}
}

// Random tests found these. The hidden form must not be hidden once more.
func TestHiddenOnce(t *testing.T) {
	for _, s := range []string{"https://site.test/?Policy=statetoken=redacted-=https://", "https://site.test/%26?Policy==secret=redacted-,", "https://site.test/#https://%40=%25%40[x]next&@"} {
		if got := RedactURL(s); got == s || RedactURL(got) != got {
			t.Error(s, got)
		}
	}
}

func TestMoreCredentialNames(t *testing.T) {
	long := strings.Repeat("eyJTdGF0ZW1lbnQi", 4)
	for _, name := range []string{"reset_code", "client_key", "consumer_key", "auth[token]", "user[password]", "AWSAccessKeyId", "GoogleAccessId", "passcode", "otp", "pw", "csrf", "xsrf_token", "magic_link", "sharing_key", "resetCode", "Policy"} {
		got := Redact("/?" + name + "=" + long + "&page=2")
		if strings.Contains(got, long) || !strings.HasSuffix(got, "&page=2") {
			t.Error(name, got)
		}
	}
	for _, field := range []string{"filter[color]=blue", "policy=shipping", "discount_code=SUMMER", "product_code=12", "pass_through=1", "tag=a%26b", "q=50%25", "next=%2Fshop%3Fpage%3D2", "utm_term=a%3Db", "utm_term=a=b", "q=50%=x"} {
		if s := "/?" + field; Redact(s) != s {
			t.Error(s, Redact(s))
		}
	}
}

func TestEncodedAddressInAParameter(t *testing.T) {
	s := "/cb?token=deep-secret&x=1"
	for range 7 {
		s = "/login?next=" + url.QueryEscape(s)
		got := Redact(s)
		if strings.Contains(got, "secret") || Redact(got) != got {
			t.Fatal(got)
		}
	}
	for _, value := range []string{
		"%2Fcb%3Ftoken%3Dpart1+secret%26x%3D1", "%2Fcb%3Ftoken%3D+secret%26x%3D1", "%2Fcb%3Ftoken%3Dpart1%27secret", "%2Fcb%3Ftoken%3Dpart1%20secret", "%2Fcb%3Ftoken%3Dsecret%zz",
		"https%3A%2F%2Fuser%3Apass+secret%40site.test%2F", "https%3A%2F%2Fuser%3A%22secret%40site.test", "%252Fcb%253Ftoken%253Dsecret", "https%253A%252F%252Fuser%253Asecret%2540site.test%252F", "%2Fcb%3Fauth%255Btoken%255D%3Dsecret", "/cb?token%3Dsecret", "%7B%22token%22%3A%22secret%22%7D", "ftp%3A%2F%2Fuser%3Asecret%40site.test%2F", "%2Fcb%3Ftoken%3Dpart1?secret", "%7B%22token%22%3A+%22secret%22%7D",
		"api_key%3Dsecret%26foo%3Dbar", "token%3Dsecret", "1?state=token%3Dsecret", "state%3Dtoken%253Dsecret", "token=secret", "a=b=api_key=secret",
	} {
		got := Redact("/login?next=" + value + "&lang=en")
		if strings.Contains(got, "secret") || !strings.HasSuffix(got, "&lang=en") || Redact(got) != got {
			t.Error(value, got)
		}
	}
	for _, value := range []string{"%252Fshop%253Fpage%253D2", "https%3A%2F%2Fsite.test%2F%40name", "50%25", "a%20b%27c", "%zz", "%7B%22page%22%3A%222%22%7D", "Look%3A%20https%3A%2F%2Fsite.test%20-%20mail%20info%40mail.test"} {
		if s := "/login?next=" + value; Redact(s) != s {
			t.Error(s, Redact(s))
		}
	}
}

// In text, a closing quote stays outside. In an address it belongs to the value.
func TestQuotesAroundAnAddress(t *testing.T) {
	got := Redact("fetch('https://site.test/?token=secret', 'x') and \"https://site.test/?key=secret\", <https://site.test/;token=secret>")
	if strings.Contains(got, "secret") || strings.Count(got, "redacted-") != 3 || !strings.Contains(got, "', 'x') and \"https") || !strings.HasSuffix(got, ">") || Redact(got) != got {
		t.Error(got)
	}
	for _, s := range []string{"/?token=abc'secret", "/?token=\"secret\"", "/?token='secret'", "/?a=1;token=secret?secret", "/?a=1;x/token=secret", "/?token%3Dsecret", "/?page&token%3D?secret", "/?next=%2Fcb%3Ftoken%3D%3Fsecret", "/p;token='secret"} {
		if got := Redact(s); strings.Contains(got, "secret") || Redact(got) != got {
			t.Error(s, got)
		}
	}
}

// Another pair can stand in front of the secret, with any mark in between.
func TestSecretBehindAnotherPair(t *testing.T) {
	for _, raw := range []string{"state=mode=1,api_key=private-value", "state=mode=1%20api_key=private-value", "state=x:api_key=private-value", "state=a=1|token=private-value", "state=mode%3D1%2Capi_key%3Dprivate-value", "state=%7Bapi_key=private-value%7D", "state=mode=1%0Aapi_key=private-value", "to=https://user:a%26b@site.test&token=private-value", "to=https://user:private-value&x@site.test", "next=%2Fcb%3Fstate%3Dmode%3D1%2Capi_key%3Dprivate-value"} {
		if got := RedactURL("https://site.test/c?" + raw); strings.Contains(got, "private-value") {
			t.Error(got)
		}
	}
	for _, plain := range []string{"https://site.test/c?q=size=2,color=red", "https://site.test/c?q=size%3D2%2Ccolor%3Dred", "https://site.test/share?to=https://partner.test&contact=info@site.test"} {
		if got := RedactURL(plain); got != plain {
			t.Error(got)
		}
	}
}
