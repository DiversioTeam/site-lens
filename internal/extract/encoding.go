package extract

import (
	"bytes"
	"mime"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Only ASCII-compatible declarations can be read before decoding the tree.
// A byte order mark also lets us reject a contradictory transport label.
func decodeHTML(body []byte, contentType string) ([]byte, string, seo.HTMLIndexing, error) {
	var info seo.HTMLIndexing
	bom := ""
	for prefix, name := range map[string]string{"\xef\xbb\xbf": "utf-8", "\xff\xfe": "utf-16le", "\xfe\xff": "utf-16be"} {
		if bytes.HasPrefix(body, []byte(prefix)) {
			bom = name
			break
		}
	}
	declared := ""
	choose := func(label, source string) bool {
		label = strings.ToLower(strings.TrimSpace(label))
		if label == "" {
			return false
		}
		_, name := charset.Lookup(label)
		if label == "utf-16" && strings.HasPrefix(bom, "utf-16") {
			name = bom
		}
		if name == "" || name == "replacement" ||
			bom != "" && name != bom ||
			strings.HasPrefix(name, "utf-16") && bom == "" && bytes.IndexByte(body, 0) < 0 ||
			name == "utf-8" && bom == "" && source != "inferred" && !utf8.Valid(body) {
			info.EncodingWarning = "Ignored an invalid " + source + " character encoding. Check the page headers and meta tags."
			return false
		}
		info.Encoding = name
		info.EncodingSource = source
		if source != "inferred" {
			declared = label
		}
		return true
	}
	_, params, _ := mime.ParseMediaType(contentType)
	if !choose(params["charset"], "http") && !choose(bom, "bom") {
		root, err := html.Parse(bytes.NewReader(body))
		if err != nil {
			return nil, "", info, err
		}
		if head := findElement(root, "head"); head != nil {
			for n := range head.ChildNodes() {
				if n.Namespace != "" || n.Type != html.ElementNode || n.Data != "meta" {
					continue
				}
				var p seo.PageExtraction
				extractMeta(n, &p)
				if choose(p.Charset, "meta") {
					break
				}
			}
		}
		if info.Encoding == "" {
			if utf8.Valid(body) {
				choose("utf-8", "inferred")
			} else {
				choose("windows-1252", "inferred")
			}
		}
	}
	enc, _ := charset.Lookup(info.Encoding)
	decoded, err := enc.NewDecoder().Bytes(body)
	return decoded, declared, info, err
}
