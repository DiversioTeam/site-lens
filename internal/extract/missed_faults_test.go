package extract

import (
	"strings"
	"testing"
)

func TestLinksWithoutAddressAndButtonsByRole(t *testing.T) {
	for _, tc := range []struct {
		name, body     string
		links, buttons int
		severity       string
	}{
		{"empty address", `<a href=""><i></i></a>`, 1, 0, "warning"},
		{"only spaces", `<a href=" "><svg></svg></a>`, 1, 0, "warning"},
		{"a named link home is no name", `<a href="">Home</a><a href=""><i></i></a>`, 1, 0, "warning"},
		{"named", `<a href="" aria-label="Menu"><i></i></a>`, 0, 0, ""},
		{"no address at all", `<a><i></i></a><a name="top"></a>`, 0, 0, ""},
		{"hidden", `<div hidden><a href=""></a><div role="button"></div></div>`, 0, 0, ""},
		{"button by role", `<div role="button" tabindex="0"><svg></svg></div>`, 0, 1, ""},
		{"button by role with a name", `<span role="button">Open</span><div role="BUTTON" title="Close"></div>`, 0, 0, ""},
		{"a label does not name a button by role", `<label for="x">Open</label><div id="x" role="button"></div>`, 0, 1, ""},
		{"a label names a real button", `<label for="x">Open</label><button id="x"></button>`, 0, 0, ""},
		{"labelledby names a button by role", `<label id="l">Open</label><div role="button" aria-labelledby="l"></div>`, 0, 0, ""},
		{"a link with this role stays a link", `<a role="button" href="/shop"><i></i></a>`, 1, 0, "warning"},
		{"without an address it is a button", `<a role="button"><i></i></a>`, 0, 1, ""},
		{"a script shows the hidden name", `<div role="button"><span hidden>Open menu</span><i></i></div><button><span hidden>Open menu</span><i></i></button>`, 0, 0, ""},
		{"first role counts", `<div role="tab button"></div>`, 0, 0, ""},
		{"real button once", `<button role="button"></button>`, 0, 1, ""},
		{"out of the reading order", `<div aria-hidden="true"><div role="button"></div></div>`, 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := NewHTMLExtractor().Extract(t.Context(), "https://site.test/", []byte("<html><body><main>"+tc.body+"</main></body></html>"))
			if err != nil {
				t.Fatal(err)
			}
			if got := doc.Accessibility.Controls.UnnamedButtons; got != tc.buttons {
				t.Errorf("%d buttons without a name, want %d", got, tc.buttons)
			}
			if got := doc.Accessibility.UnlabelledLinksCount; got != tc.links {
				t.Errorf("%d links without a name, want %d", got, tc.links)
			}
			page := completeIssuePage(1, "https://site.test/", "Contact information", "Description")
			page.Accessibility = doc.Accessibility
			severity := ""
			for _, iss := range NewIssueRuleEngine().AnalyzePages([]IssuePage{page}) {
				if iss.Code == IssueCodeUnlabelledLink {
					severity = string(iss.Severity)
					if strings.HasSuffix(iss.Details, "=") || strings.Contains(iss.Details, "=,") {
						t.Errorf("empty example: %q", iss.Details)
					}
				}
			}
			if severity != tc.severity {
				t.Errorf("severity %q, want %q", severity, tc.severity)
			}
		})
	}
}
