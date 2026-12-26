package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestElementEvidence(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><main id=first><h1>One</h1><h3>Three</h3><h1>Two</h1></main><main id=second>
<p>Search <input id=query value=PRIVATE data-secret="PRIVATE"></p>
<input id=extra><input type="password"><input id=omitted>
<textarea>PRIVATE</textarea><button id=save></button><img src="/photo?token=PRIVATE">
<a href="/dead?token=PRIVATE">Lost &amp; found</a><a href="/other" class="icon"></a>
<p>Nearby &lt;script&gt; `+strings.Repeat("界", 500)+`<button id=long aria-describedby="&lt;script&gt;"></button></p></main></html>`)
	})
	ordinaryCLI(t, "audit", "https://site.test/", "--out", "review", "--delay", "0")
	out := ordinaryCLI(t, "crawl", "issues", "--run", "1", "--url", "https://site.test/")
	raw, _ := os.ReadFile("review/report.json")
	var data struct {
		Groups []struct {
			Code     string
			Examples []struct{ Elements []string }
		} `json:"issue_groups"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	tech, _ := os.ReadFile("review/technical.html")
	plain, _ := os.ReadFile("review/stakeholder.html")
	if !strings.Contains(string(tech), "&lt;script&gt;") || !strings.Contains(string(tech), "&lt;input") || !strings.Contains(string(plain), "&lt;input") || !strings.Contains(string(plain), "&lt;h3&gt;") || strings.Contains(out+string(plain)+string(tech)+string(raw), "PRIVATE") {
		t.Error("escaping or secret")
	}
	want := map[string]string{"multiple_h1": "<h1>", "heading_level_skip": "<h3>", "multiple_main_landmarks": "<main", "unlabelled_link_element": "<a ", "broken_internal_link": "Lost & found", "missing_image_alt": "<img", "unnamed_button": "<button", "unlabelled_form_field": `<input id="query"> no name`}
	for _, g := range data.Groups {
		for _, ex := range g.Examples {
			if len(ex.Elements) > 3 {
				t.Error(g.Code)
			}
			for _, el := range ex.Elements {
				if strings.Contains(el, "Nearby") || utf8.RuneCountInString(el) > 200 || strings.Contains(el, "omitted") || !strings.Contains(out, el) {
					t.Error(el)
				}
				if w, ok := want[g.Code]; ok && strings.Contains(el, w) {
					delete(want, g.Code)
				}
			}
		}
	}
	if len(want) > 0 {
		t.Error(want)
	}
}
