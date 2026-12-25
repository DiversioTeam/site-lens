package normalize

import (
	"net"
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
)

// ASCIIHost returns the DNS lookup spelling without changing the actual
// request URL. Brackets and ports belong to the caller, not the DNS label.
func ASCIIHost(host string) (string, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.String(), nil
	}
	ascii, err := idna.Lookup.ToASCII(host)
	return strings.ToLower(ascii), err
}

func hostPort(host, port string) string {
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func hexUpper(b byte) byte {
	if b >= 'a' && b <= 'f' {
		return b - 'a' + 'A'
	}
	return b
}

// Decode only unreserved octets. A slash inside a segment must stay escaped.
func comparisonEscapes(path string, upper bool) string {
	if !strings.Contains(path, "%") {
		return path
	}
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] == '%' && i+2 < len(path) {
			if decoded, err := url.PathUnescape(path[i : i+3]); err == nil {
				c := decoded[0]
				if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", rune(c)) {
					b.WriteByte(c)
				} else if !upper {
					b.WriteString(path[i : i+3])
				} else {
					b.WriteByte('%')
					b.WriteByte(hexUpper(path[i+1]))
					b.WriteByte(hexUpper(path[i+2]))
				}
				i += 2
				continue
			}
		}
		b.WriteByte(path[i])
	}
	return b.String()
}

// PathKey compares paths without treating encoded slashes as path boundaries.
// A value copy keeps the request URI intact for transmission.
func PathKey(u url.URL) string {
	PreserveEncodedPath(&u)
	return comparisonEscapes(u.EscapedPath(), true)
}

// UnicodeURL is a display companion to an encoded comparison key. Delimiters
// stay encoded, and only percent-encoded non-ASCII bytes are decoded.
func UnicodeURL(key string) string {
	u, err := url.Parse(key)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := u.Hostname()
	if !strings.Contains(host, ":") {
		host, err = idna.Lookup.ToUnicode(host)
		if err != nil {
			return ""
		}
	}
	path := u.EscapedPath()
	var b strings.Builder
	b.WriteString(u.Scheme + "://" + hostPort(host, u.Port()))
	for i := 0; i < len(path); i++ {
		if path[i] == '%' && i+2 < len(path) && hexUpper(path[i+1]) >= '8' {
			if decoded, err := url.PathUnescape(path[i : i+3]); err == nil {
				b.WriteString(decoded)
				i += 2
				continue
			}
		}
		b.WriteByte(path[i])
	}
	if u.RawQuery != "" || u.ForceQuery {
		b.WriteString("?" + u.RawQuery)
	}
	return strings.ToValidUTF8(b.String(), "�")
}

// PreserveEncodedPath repairs a parsed path containing both literal Unicode
// and percent escapes. net/url otherwise discards the raw path when rendering
// the Unicode, turning an intentional %2F inside a segment into a slash.
func PreserveEncodedPath(u *url.URL) {
	if u == nil || u.RawPath == "" || u.EscapedPath() == u.RawPath {
		return
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(u.RawPath); i++ {
		c := u.RawPath[i]
		if c <= ' ' || c >= 127 || strings.ContainsRune(`"<>\^`, rune(c)) || c == '`' || c == '{' || c == '}' || c == '|' {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		} else {
			b.WriteByte(c)
		}
	}
	u.RawPath = b.String()
}
