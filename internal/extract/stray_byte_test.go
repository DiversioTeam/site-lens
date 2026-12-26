package extract

import (
	"strings"
	"testing"
)

// Browsers replace one stray byte in a UTF-8 page. They do not read the whole
// page in another encoding for it.
func TestStrayByteKeepsUTF8(t *testing.T) {
	page := "<html><head><meta charset=\"utf-8\"><title>Café — menü</title></head><body><a href=\"/crème\">Crème</a><footer>\xa0</footer></body></html>"
	for name, header := range map[string]string{"header": "text/html; charset=utf-8", "meta": "text/html"} {
		body, declared, info, err := decodeHTML([]byte(page), header)
		if err != nil || info.Encoding != "utf-8" || declared != "utf-8" || info.EncodingWarning == "" {
			t.Errorf("%s: %+v %q %v", name, info, declared, err)
		}
		if !strings.Contains(string(body), "Café — menü") {
			t.Errorf("%s: %s", name, body)
		}
	}
	// Without a single UTF-8 letter the label is wrong, and the page is what it was typed in.
	body, _, info, err := decodeHTML([]byte("<title>Caf\xe9 cr\xe8me</title>"), "text/html; charset=utf-8")
	if err != nil || info.Encoding != "windows-1252" || !strings.Contains(string(body), "Café crème") {
		t.Errorf("%+v %s %v", info, body, err)
	}
}
