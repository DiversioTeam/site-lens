package extract

import "testing"

func TestActiveAnalytics(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<template>G-INERT</template><svg><metadata><link>text</link></metadata></svg><script>G-ACTIVE</script>`))
	if err != nil || len(p.Analytics) != 1 || p.Analytics[0].ID != "G-ACTIVE" {
		t.Fatal(err, p.Analytics)
	}
}
