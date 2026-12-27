package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// A script or a style rule can give a control its name. Everything else needs
// one in the page.
func TestNamesFromScriptsAndStyles(t *testing.T) {
	const style = `<style>.word::before{content:"Close"} .icon:before{content:"\f101"} .cross::after{content:"×"} .data::after{content: attr(data-label)} .arrow::after{content:"Read \2192"} .kana::after{content:"\9589\3058\308b"} .kept::before{content:"Menu"} .kept::after{content:""} .gone::before{content:"Menu"} button.gone::before{content:none} .unseen::before{content:"Help";display:none} .quiet::before{content:"x" / ""} :where(.chip)::before{content:"Tag"} button:disabled::after{content:"Off"} .image::before{content:"" url("close.png")} .glyph::before{content:"\f101" url(close.png)} .dash::before{content:"\2014 Close"} .alt::before{content:url(a.png) / "Close"} .mixed::before{content:"" attr(none) "Go"} .empty::before{content:""} .word:hover::after{content:"Now"}</style>`
	unnamed := map[string]string{}
	pages := map[string]string{}
	add := func(code, want string, bodies ...string) {
		for _, b := range bodies {
			path := "/p" + string(rune('a'+len(pages)/26)) + string(rune('a'+len(pages)%26))
			pages[path] = b
			if want == "flag" {
				unnamed[path] = code
			}
		}
	}
	add("", "ok",
		`<a href="" :aria-label="item.label"><i class="x"></i></a>`,
		`<a href="/x" x-text="cta"></a>`,
		`<a href="" [attr.aria-label]="nav"><i></i></a>`,
		`<a href="/x"><img :alt="name" src="/i.png"></a>`,
		`<div role="button" v-text="label"></div>`,
		`<button x-bind:aria-label.camel="label"></button>`,
		`<button x-bind="closer"></button>`,
		`<button ng-attr-title="{{t}}"></button>`,
		`<div role="button" data-ng-bind="t"></div>`,
		`<div role="button" data-bind="click: go, text: title"></div>`,
		`<button><span v-html="icon"></span></button>`,
		`<input type="text" :placeholder="hint">`,
		`<input type="text" :id="id">`,
		`<div role="button"><input type="submit" value="Go"></div>`,
		`<div role="button"><input type="submit"></div>`,
		`<a href=""><input type="image" src="/i.png" alt="Checkout"></a>`,
		`<div role="button" aria-labelledby="b"></div><input type="button" id="b" value="Pay">`,
		`<div role="button"><svg><foreignObject><span>Launch</span></foreignObject></svg></div>`,
		`<button class="word"></button>`,
		`<button class="arrow"></button>`,
		`<button class="kana"></button>`,
		`<button class="kept"></button>`,
		`<button v-bind="{ class: c, 'aria-label': l }"></button>`,
		`<button v-bind="{ class: c, ...rest }"></button>`,
		`<button x-bind="{ 'x-text'() { return l } }"></button>`,
		`<button x-bind="{ ':aria-label'() { return l } }"></button>`,
		`<label for="e" v-text="l"></label><input id="e">`,
		`<span id="s" class="word"></span><button aria-labelledby="s"></button>`,
		`<div role="button" [ariaLabel]="l"></div>`,
		`<button data-bind="attr: { 'aria-label': l, id: i }"></button>`,
		`<button>&#x2764;&#xfe0f;</button>`,
		`<button>می‌خواهم</button>`,
		`<a href="" class="data" data-label="Menu"></a>`,
		`<button><i class="word"></i></button>`,
		`<button class="mixed"></button>`,
		`<button class="dash"></button>`,
		`<button class="alt"></button>`,
		`<button class="data" :data-label="l"></button>`,
		`<input type="button" :value="l">`,
		`<input type="submit" value="" data-bind="value: l">`,
		`<input type="image" src="/i.png" :alt="l">`,
	)
	add("unnamed_button", "flag",
		`<button data-bind="click: go"></button>`,
		`<button @click="go" :class="c" :id="i" :value="v"></button>`,
		`<button class="icon"></button>`,
		`<button class="cross"></button>`,
		`<button class="empty"></button>`,
		`<button class="gone"></button>`,
		`<button class="unseen"></button>`,
		`<button class="quiet"></button>`,
		`<button class="other"></button>`, // Rules that we read partly must not name everything.
		`<button v-bind="{ id: i }"></button>`,
		`<button v-bind="{ name: item.id, class: { title: on } }"></button>`,
		`<button><i class="word" aria-hidden="true"></i></button>`,
		`<button><span aria-hidden="true" v-html="svg"></span></button>`,
		`<button><svg v-bind="icon"><path/></svg></button>`,
		`<button data-bind="attr: { href: u }, css: { on: x, text: y }"></button>`,
		`<button data-v-text="x"></button>`,
		`<div role="button" :alt="x"></div>`,
		`<input type="image" src="/i.png" :value="x">`,
		`<button><span hidden>&#8203;</span></button>`,
		`<button>&#xfe0f;</button>`,
		`<button>&#x2800;</button>`,
		`<button class="data"></button>`,
		`<button class="image"></button>`,
		`<button class="glyph"></button>`,
		`<button class="data" data-label="→"></button>`,
		`<button>&#8203;</button>`,
		`<button>&#xf00d;</button>`,
		`<div role="button" aria-label="&#65279;"></div>`,
		`<input type="button" value="&#8203;">`,
		`<input type="image" src="/i.png">`,
		`<div role="button"><input type="button"></div>`,
		`<div role="button"><svg><rect>Nothing</rect></svg></div>`,
	)
	add("unlabelled_link_element", "flag", `<a href="/x">&shy;</a>`, `<a href="/x" :href="u"></a>`, `<a href=""><img src="/i.png" alt=""></a>`)
	add("unlabelled_form_field", "flag", `<input type="text" :class="c">`, `<input type="text" :value="v">`, `<textarea :value="v"></textarea>`,
		`<select :value="v" :placeholder="p"></select>`, `<input type="text" data-bind="textInput: v">`, `<input type="checkbox" data-bind="value: v">`, `<input type="text" placeholder="&#8203;">`,
		`<input v-bind="{ type: 'text' }">`, `<input v-bind="{ name: item.id }">`, `<input type="text" v-bind="{ value: v }">`)

	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if b, ok := pages[r.URL.Path]; ok {
			html(w, 200, "<head>"+style+"</head><main><h1>"+r.URL.Path+"</h1>"+b+"</main>")
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		var b strings.Builder
		for path := range pages {
			b.WriteString(`<a href="` + path + `">` + path + `</a> `)
		}
		html(w, 200, "<main><h1>Tides</h1>"+b.String()+"</main>")
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	got := map[string]string{}
	for _, code := range []string{"unnamed_button", "unlabelled_link_element", "unlabelled_form_field"} {
		var result struct {
			Issues []struct {
				URL string `json:"url"`
			} `json:"issues"`
		}
		if err := json.Unmarshal([]byte(ordinaryCLI(t, "query", "--run", "1", "--issue", code, "--format", "json")), &result); err != nil {
			t.Fatal(err)
		}
		for _, r := range result.Issues {
			got[strings.TrimPrefix(r.URL, "https://tide.test")] += code
		}
	}
	for path, body := range pages {
		if got[path] != unnamed[path] {
			t.Errorf("%s\n got %q, want %q", body, got[path], unnamed[path])
		}
	}
}

func TestExportNamesTheReadAddress(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, `<main><h1>Tides</h1><a href="http://tide.test/gone">Gone</a> <a href="https://tide.test/lost">Lost</a> <a href="http://else.test/x">Else</a></main>`)
	})
	ordinaryCLI(t, "crawl", "run", "https://tide.test/", "--delay", "0")
	export := func(name string) map[string]string {
		ordinaryCLI(t, "report", "export-links", "--run", "1", "--out", name)
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		got := map[string]string{}
		for s := bufio.NewScanner(f); s.Scan(); {
			var row struct {
				Target string `json:"target_url"`
				Read   string `json:"read_url"`
				Source string `json:"status_source"`
				Status int    `json:"target_status"`
			}
			if err := json.Unmarshal(s.Bytes(), &row); err != nil {
				t.Fatal(err)
			}
			if row.Status == 404 {
				row.Source += " 404"
			}
			got[row.Target] = row.Source + " " + row.Read
		}
		return got
	}
	got := export("new.jsonl")
	if got["http://tide.test/gone"] != "latest_attempt 404 https://tide.test/gone" || got["https://tide.test/lost"] != "latest_attempt 404 " || got["http://else.test/x"] != "unobserved " {
		t.Errorf("%q", got)
	}
	changeSQL(t, `UPDATE issues SET rule_version='extraction-issues-v26'`, `UPDATE issue_evaluations SET rule_version='extraction-issues-v26'`)
	if got := export("old.jsonl"); got["http://tide.test/gone"] != "unobserved " {
		t.Errorf("older run: %q", got)
	}
}

// A typing error in --db leaves nothing behind.
func TestWrongDatabaseName(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("empty.db", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("numbers.json", []byte(`{"source":"gsc","period_start":"2026-01-01","period_end":"2026-01-28","metrics":{"clicks":1,"impressions":2}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"crawl", "run", "http://127.0.0.1:9/", "--revalidate", "1"}, {"crawl", "resume", "--run", "1"}, {"crawl", "issues", "--run", "1"}, {"query", "--run", "1"}, {"report", "generate", "--run", "1"},
		{"compare", "--base", "1", "--target", "2"}, {"analytics", "summary", "--site", "tide.test"}, {"analytics", "import", "--site", "tide.test", "--file", "numbers.json"},
	} {
		for _, name := range []string{"wrong.db", "empty.db"} {
			if _, err := captureStdout(t, func() error { return run(append([]string{"--db", name}, args...)) }); err == nil || !strings.Contains(err.Error(), "there is no Site Lens database at "+name) {
				t.Errorf("%s %v: %v", name, args, err)
			}
		}
	}
	files, err := os.ReadDir(".")
	if err != nil || len(files) != 2 {
		t.Errorf("left behind: %v %v", files, err)
	}
	if info, err := os.Stat("empty.db"); err != nil || info.Size() != 0 {
		t.Errorf("the empty file changed: %v", err)
	}
	for _, args := range [][]string{{"project", "init", "--slug", "localhost:8080"}, {"crawl", "run", "http://127.0.0.1:9/", "--project", "localhost:8080"}} {
		if _, err := command(t, args...); err == nil || !strings.Contains(err.Error(), "project folder") {
			t.Errorf("%v: a colon is no folder name on Windows, got %v", args, err)
		}
	}
}
