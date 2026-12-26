package crawl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const maxManifestEntries = 50_000

type xmlEntry struct {
	Loc, Lastmod, Published, Updated string
	Links                            []manifestLink
	ambiguous, hasImages             bool
}
type manifestLink struct {
	Rel  string `xml:"rel,attr"`
	Lang string `xml:"hreflang,attr"`
	Href string `xml:"href,attr"`
	Text string `xml:",chardata"`
}

func supportedNamespace(kind, space string) bool {
	if space == "" {
		return true
	}
	switch kind {
	case "urlset", "sitemapindex":
		return space == "http://www.sitemaps.org/schemas/sitemap/0.9" || space == "https://www.sitemaps.org/schemas/sitemap/0.9"
	case "feed":
		return space == "http://www.w3.org/2005/Atom"
	}
	return false
}

// Decode only direct members in the document's namespace. Extension elements
// such as image:loc must not silently replace a URL or widen a crawl.
func (e *xmlEntry) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	seenLoc := false
	for {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.EndElement:
			return nil
		case xml.StartElement:
			local := t.Name.Space == start.Name.Space
			if !local && t.Name.Local == "image" && strings.HasSuffix(t.Name.Space, "/schemas/sitemap-image/1.1") {
				e.hasImages = true
			}
			if t.Name.Local == "link" && (local || t.Name.Space == "http://www.w3.org/1999/xhtml") {
				var link manifestLink
				if err := d.DecodeElement(&link, &t); err != nil {
					return err
				}
				if len(e.Links) >= 1024 {
					return errors.New("too many alternate links on one entry")
				}
				e.Links = append(e.Links, link)
				continue
			}
			var text *string
			if local {
				switch t.Name.Local {
				case "loc":
					if seenLoc {
						e.ambiguous = true
					}
					seenLoc = true
					text = &e.Loc
				case "lastmod":
					text = &e.Lastmod
				case "pubDate":
					text = &e.Published
				case "updated":
					text = &e.Updated
				}
			}
			if text == nil {
				if err := d.Skip(); err != nil {
					return err
				}
			} else if err := d.DecodeElement(text, &t); err != nil {
				return err
			}
		}
	}
}

func (e xmlEntry) address(kind string) string {
	if kind == "feed" || kind == "rss" {
		for _, link := range e.Links {
			if kind == "rss" && strings.TrimSpace(link.Text) != "" {
				return link.Text
			}
			if kind == "feed" && (link.Rel == "" || link.Rel == "alternate") && link.Href != "" {
				return link.Href
			}
		}
		return ""
	}
	return e.Loc
}

func (e xmlEntry) modified(kind string) string {
	switch kind {
	case "rss":
		return strings.TrimSpace(e.Published)
	case "feed":
		return strings.TrimSpace(e.Updated)
	default:
		return strings.TrimSpace(e.Lastmod)
	}
}

func validLastmod(raw, kind string) bool {
	if raw == "" {
		return true
	}
	if kind == "rss" {
		_, err := mail.ParseDate(raw)
		return err == nil
	}
	if _, err := time.Parse(time.RFC3339, raw); err == nil {
		return true
	}
	if kind == "feed" {
		return false
	}
	_, err := time.Parse(time.DateOnly, raw)
	return err == nil
}

// Decode one entry at a time. Only direct members of the expected container
// are seeds. Nested media extension locations cannot become page candidates.
func streamManifest(ctx context.Context, r io.Reader, m *seo.Manifest, visit func(xmlEntry) error) error {
	bounded := &io.LimitedReader{R: r, N: defaultSitemapMaxSize + 1}
	br := bufio.NewReader(bounded)
	bom, _ := br.Peek(3)
	utf16 := bytes.HasPrefix(bom, []byte{0xff, 0xfe}) || bytes.HasPrefix(bom, []byte{0xfe, 0xff})
	if utf16 {
		br = bufio.NewReader(unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Reader(br))
	} else if bytes.Equal(bom, []byte("\xef\xbb\xbf")) {
		br.Discard(3)
	}
	for {
		first, err := br.Peek(1)
		if err != nil || !bytes.ContainsAny(first, " \t\r\n") {
			break
		}
		br.Discard(1)
	}
	if first, _ := br.Peek(1); len(first) > 0 && first[0] != '<' {
		m.Kind = "urlset"
		m.Format = "text"
		lines := bufio.NewScanner(br)
		lines.Buffer(make([]byte, 8192+2), 8192+2)
		for lines.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			if bounded.N <= 0 {
				return errors.New("manifest exceeds 50 MiB after decompression")
			}
			raw := strings.TrimSpace(lines.Text())
			if raw == "" {
				continue
			}
			if _, err := absoluteSitemapURL("", raw); err != nil || !utf8.ValidString(raw) || strings.ContainsAny(raw, " \t\r") || len(raw) > 8192 {
				return errors.New("use one full HTTP or HTTPS URL per line in a UTF-8 text sitemap")
			}
			if m.Count >= maxManifestEntries {
				return fmt.Errorf("manifest exceeds %d entries", maxManifestEntries)
			}
			m.Count++
			if err := visit(xmlEntry{Loc: raw}); err != nil {
				return err
			}
		}
		if bounded.N <= 0 {
			return errors.New("manifest exceeds 50 MiB after decompression")
		}
		return lines.Err()
	}
	dec := xml.NewDecoder(br)
	dec.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		if utf16 && strings.HasPrefix(strings.ToLower(label), "utf-16") {
			return input, nil
		}
		enc, name := charset.Lookup(label)
		if utf16 || enc == nil || name == "replacement" {
			return nil, errors.New("check the XML character encoding")
		}
		return enc.NewDecoder().Reader(input), nil
	}
	var stack []xml.Name
	var namespace string
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := dec.Token()
		if bounded.N <= 0 {
			return errors.New("manifest exceeds 50 MiB after decompression")
		}
		if err == io.EOF {
			if m.Kind == "" || len(stack) != 0 {
				return errors.New("missing or incomplete XML root")
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if len(stack) == 0 {
				if m.Kind != "" {
					return errors.New("multiple XML roots")
				}
				switch name {
				case "urlset", "sitemapindex", "rss", "feed":
					m.Kind = name
					namespace = t.Name.Space
					if !supportedNamespace(name, namespace) {
						return errors.New("unsupported XML namespace")
					}
				default:
					return errors.New("unsupported sitemap or feed root")
				}
			}
			member := len(stack) == 1 && (m.Kind == "urlset" && name == "url" || m.Kind == "sitemapindex" && name == "sitemap" || m.Kind == "feed" && name == "entry") ||
				len(stack) == 2 && m.Kind == "rss" && stack[1].Space == namespace && stack[1].Local == "channel" && name == "item"
			if member && t.Name.Space == namespace {
				if m.Count >= maxManifestEntries {
					return fmt.Errorf("manifest exceeds %d entries", maxManifestEntries)
				}
				var entry xmlEntry
				if err := dec.DecodeElement(&entry, &t); err != nil {
					return err
				}
				m.Count++
				if err := visit(entry); err != nil {
					return err
				}
				continue
			}
			if len(stack) > 64 {
				return errors.New("manifest XML nesting limit reached")
			}
			stack = append(stack, t.Name)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 && len(bytes.TrimSpace(bytes.TrimPrefix(t, []byte{0xef, 0xbb, 0xbf}))) > 0 {
				return errors.New("text outside XML root")
			}
		}
	}
}
