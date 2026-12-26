package crawl

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/unicode"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestXMLCharacterSets(t *testing.T) {
	xml := `<urlset><url><loc>https://a.test/café</loc></url></urlset>`
	inputs := []string{`<?xml version="1.0" encoding="ISO-8859-1"?>` + strings.ReplaceAll(xml, "é", "\xe9")}
	for _, order := range []unicode.Endianness{unicode.LittleEndian, unicode.BigEndian} {
		body, err := unicode.UTF16(order, unicode.UseBOM).NewEncoder().String(`<?xml version="1.0" encoding="UTF-16"?>` + xml)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, body)
	}
	for _, body := range inputs {
		var loc string
		err := streamManifest(t.Context(), strings.NewReader(body), &seo.Manifest{}, func(e xmlEntry) error { loc = e.Loc; return nil })
		if err != nil || loc != "https://a.test/café" {
			t.Error(err, loc)
		}
	}
}
