package extract

import (
	"mime"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// LanguageTag distinguishes general language tags from the narrower Google
// hreflang syntax. Never infer a language or script from the target country.
func LanguageTag(raw string) (canonical string, valid bool, google string) {
	if strings.EqualFold(raw, "x-default") {
		return "x-default", true, "fallback"
	}
	if raw == "" || len(raw) > 255 || strings.ContainsAny(raw, "_ \t\n\r") {
		return "", false, "invalid"
	}
	tag, err := language.Parse(raw)
	if err != nil {
		return "", false, "invalid"
	}
	parts := strings.Split(strings.ToLower(raw), "-")
	canonical = tag.String()
	if len(parts[0]) != 2 {
		return canonical, true, "unsupported"
	}
	parts = parts[1:]
	if len(parts) > 0 && len(parts[0]) == 4 {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return canonical, true, "supported"
	}
	if len(parts) != 1 || len(parts[0]) != 2 || slices.Contains([]string{"uk", "un", "eu", "xk"}, parts[0]) {
		return canonical, true, "unsupported"
	}
	region, err := language.ParseRegion(parts[0])
	if err != nil || !region.IsCountry() || region.IsPrivateUse() {
		return canonical, true, "unsupported"
	}
	return canonical, true, "supported"
}

func htmlAlternate(base string, n *html.Node) seo.HreflangReference {
	ref := localeReference(base, attr(n, "href"), attr(n, "hreflang"))
	if n.Parent == nil || n.Parent.Data != "head" {
		ref.Error = "outside_head"
	}
	return ref
}

func localeReference(base, href, tag string) seo.HreflangReference {
	ref := seo.HreflangReference{Lang: strings.TrimSpace(tag)}
	u, err := url.Parse(strings.TrimSpace(href))
	target, _, ok := resolveHTTPLinkMustParse(base, href)
	if err != nil || !ok || strings.ContainsAny(href, "# \t\n\r") || strings.TrimSpace(href) == "" {
		ref.Error = "invalid_target"
		return ref
	}
	ref.URL = normalize.RedactURL(target)
	if !u.IsAbs() {
		ref.Error = "relative_target"
	}
	return ref
}

func HTTPAlternates(base string, fields []string) []seo.HreflangReference {
	var out []seo.HreflangReference
	forEachLink(fields, func(link string) {
		link = strings.TrimSpace(link)
		raw, params, closed := strings.Cut(link, ">")
		raw, opened := strings.CutPrefix(raw, "<")
		_, attrs, err := mime.ParseMediaType("link" + strings.TrimSpace(params))
		if !slices.Contains(strings.Fields(strings.ToLower(attrs["rel"])), "alternate") {
			return
		}
		tag, found := attrs["hreflang"]
		if !found {
			return
		}
		ref := localeReference(base, raw, tag)
		if err != nil || !opened || !closed || attrs["anchor"] != "" {
			ref.Error = "invalid_link"
		}
		out = append(out, ref)
	})
	return out
}

func NeedsSegmentation(lang string) bool {
	base, _, _ := strings.Cut(strings.ToLower(lang), "-")
	switch base {
	case "ja", "ko", "zh", "yue", "cmn", "th", "lo", "km", "my", "bo", "dz":
		return true
	}
	return false
}

// DetectLocale records script evidence independently of the HTML tag.
// Script-only inference is deliberately conservative for shared alphabets.
func DetectLocale(text, declared string) seo.LocaleEvidence {
	out := seo.LocaleEvidence{Detected: "und", Confidence: "unknown", Script: "Zyyy", Segmentation: "whitespace"}
	var n, han, kana, thai, hangul, arab, hebr, latin, cyril, other int
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		n++
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Thai, r):
			thai++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Arabic, r):
			arab++
		case unicode.Is(unicode.Hebrew, r):
			hebr++
		case unicode.Is(unicode.Latin, r):
			latin++
		case unicode.Is(unicode.Cyrillic, r):
			cyril++
		case unicode.In(r, unicode.Lao, unicode.Khmer, unicode.Myanmar, unicode.Tibetan):
			other++
		}
	}
	if n == 0 {
		out.Segmentation = "unknown"
		return out
	}
	if NeedsSegmentation(declared) || (han+kana+hangul+thai+other)*10 >= n {
		out.Segmentation = "unknown"
		if (han+kana+hangul)*10 >= n {
			out.Segmentation = "cjk_characters"
		}
	}
	switch {
	case (han+kana)*4 >= 3*n:
		out.Script = "Hani"
		if kana > 0 {
			out.Script = "Jpan"
		}
		if kana >= 3 {
			out.Detected, out.Confidence = "ja", "high"
		}
	case thai*4 >= 3*n:
		out.Script = "Thai"
		if thai >= 8 {
			out.Detected, out.Confidence = "th", "high"
		}
	case hangul*4 >= 3*n:
		out.Script = "Hang"
		if hangul >= 8 {
			out.Detected, out.Confidence = "ko", "high"
		}
	case arab*4 >= 3*n:
		out.Script = "Arab"
	case hebr*4 >= 3*n:
		out.Script = "Hebr"
	case latin*4 >= 3*n:
		out.Script = "Latn"
	case cyril*4 >= 3*n:
		out.Script = "Cyrl"
	case other*4 >= 3*n:
		out.Script = "Zzzz"
	default:
		out.Script = "mixed"
	}
	if out.Script == "Arab" || out.Script == "Latn" {
		out.Detected, out.Confidence = lexicalHint(text)
	}
	return out
}

// Use distinct cues to resist repeated words and abstain on ties. This is
// an advisory hint, never a source of page language or a release verdict.
func lexicalHint(text string) (string, string) {
	seen := map[string]bool{}
	for _, word := range strings.Fields(strings.ToLower(truncateUTF8(text, 8192))) {
		seen[word] = true
	}
	best, second, lang := 0, 0, "und"
	for _, profile := range []struct{ tag, markers string }{
		{"ar", "هذا هذه من على إلى التي في بين عن مع هو"},
		{"en", "the of is and this for from are with your our"},
		{"fr", "la le des une les avec pour dans aux est nous"},
		{"es", "el los las una con del para por esta que como y es muy más"},
		{"pt", "o os as uma com do da para por não que como em são mais"},
		{"it", "il di che per non una sono con della gli nel più"},
		{"nl", "het een van en dat niet zijn voor met op aan ook"},
		{"de", "der das und eine den mit für ist die von im"},
	} {
		score := 0
		for _, marker := range strings.Fields(profile.markers) {
			if seen[marker] {
				score++
			}
		}
		if score > best {
			second, best, lang = best, score, profile.tag
		} else if score > second {
			second = score
		}
	}
	if best >= 3 && best-second >= 2 {
		return lang, "medium"
	}
	return "und", "unknown"
}

// Use separate character tokens for CJK fingerprints. They are not a
// dictionary word count. Unknown dictionary boundaries never count as one word.
func localeTokens(text, lang, mode string) []string {
	if mode == "unknown" {
		return nil
	}
	if mode == "cjk_characters" {
		text = truncateUTF8(text, DefaultMainTextLimit)
		var chars strings.Builder
		for _, r := range text {
			if unicode.In(r, unicode.Han, unicode.Katakana, unicode.Hiragana) {
				chars.WriteByte(' ')
				chars.WriteRune(r)
				chars.WriteByte(' ')
			} else {
				chars.WriteRune(r)
			}
		}
		text = chars.String()
	}
	if lang == "" || strings.EqualFold(lang, "en") || strings.HasPrefix(strings.ToLower(lang), "en-") {
		return tokenizeContentText(norm.NFC.String(text))
	}
	return strings.FieldsFunc(strings.ToLower(norm.NFC.String(text)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
}
