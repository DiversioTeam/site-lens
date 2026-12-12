package extract

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestLanguageTagSupport(t *testing.T) {
	for _, tc := range []struct {
		input, google string
		valid         bool
	}{
		{"ja", "supported", true}, {"en-CA", "supported", true}, {"en-GB", "supported", true},
		{"zh-Hant", "supported", true}, {"zh-Hans-US", "supported", true}, {"sr-Latn-RS", "supported", true},
		{"es-419", "unsupported", true}, {"x-default", "fallback", true}, {"de-DE-u-co-phonebk", "unsupported", true},
		{"en_US", "invalid", false}, {"zzz-!", "invalid", false}, {"zh--Hans", "invalid", false},
	} {
		_, valid, support := LanguageTag(tc.input)
		if valid != tc.valid || support != tc.google {
			t.Errorf("%q valid=%v support=%s", tc.input, valid, support)
		}
	}
}

func TestLanguageTextEvidence(t *testing.T) {
	for _, tc := range []struct{ lang, dir, text, script, detected, mode string }{
		{"ja", "", "日本語を話す人のための詳しい説明です。", "Jpan", "ja", "cjk_characters"},
		{"th", "", "นี่คือการทดสอบการวิเคราะห์ข้อความภาษาไทย", "Thai", "th", "unknown"},
		{"ar", "rtl", "هذا هو الدليل الذي يساعد على التعلم في هذا الموقع", "Arab", "ar", "whitespace"},
		{"en", "", "日本語の詳細な説明です", "Jpan", "ja", "cjk_characters"},
		{"", "", "日本語の説明 Guide", "mixed", "und", "cjk_characters"},
		{"zh-Hant", "", "繁體中文網頁範例", "Hani", "und", "cjk_characters"},
	} {
		page, err := NewHTMLExtractor().Extract(context.Background(), "https://example.test/", []byte(fmt.Sprintf(`<html lang="%s" dir="%s"><body><main>%s</main></body></html>`, tc.lang, tc.dir, tc.text)))
		if err != nil {
			t.Fatal(err)
		}
		l := page.Indexing.Locale
		if l == nil || l.Direction != tc.dir || l.Script != tc.script || l.Detected != tc.detected || l.Segmentation != tc.mode {
			t.Errorf("text evidence %q: %+v", tc.text, l)
		}
		if tc.mode == "cjk_characters" && l.Tokens < 2 {
			t.Errorf("missing character tokens for %s", tc.text)
		}
		if tc.mode == "whitespace" {
			continue
		}
		for _, legacy := range []bool{false, true} {
			input := IssuePage{ID: 1, RunID: 1, URL: "https://example.test/", ContentType: "text/html", StatusCode: 200, MainText: tc.text, WordCount: 1, TextHash: "seen", Lang: tc.lang, Locale: l}
			if legacy {
				input.Locale = nil
			}
			for _, finding := range NewIssueRuleEngine().AnalyzePages([]IssuePage{input}) {
				if finding.Code == IssueCodeThinContent {
					t.Errorf("whitespace-based false positive on %s (legacy %v)", tc.text, legacy)
				}
			}
		}
	}
}

func TestLanguageAlternatesPreserveHeadersAndEvidence(t *testing.T) {
	refs := HTTPAlternates("https://example.test/", []string{`<https://example.test/a,b>; rel="alternate"; hreflang="en-GB", <https://example.test/b>; rel="canonical"`, `<https://example.test/c?token=private>; rel="alternate"; hreflang=fr`})
	if len(refs) != 2 || refs[0].Lang != "en-GB" || refs[0].URL != "https://example.test/a,b" || strings.Contains(refs[1].URL, "private") {
		t.Fatalf("header refs %+v", refs)
	}
	page, err := NewHTMLExtractor().Extract(context.Background(), "https://example.test/start", []byte(`<head><link rel="alternate" hreflang="ja" href="/ja"><link rel="alternate" hreflang="" href=""></head><body><link rel="alternate" hreflang="fr" href="https://example.test/fr"></body>`))
	if err != nil || len(page.Hreflang) != 3 || page.Hreflang[0].Error != "relative_target" || page.Hreflang[1].Error != "invalid_target" || page.Hreflang[2].Error != "outside_head" {
		t.Fatalf("html refs %+v %v", page.Hreflang, err)
	}
}
