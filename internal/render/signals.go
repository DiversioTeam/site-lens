package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Fingerprint sorted values with JSON framing, retaining multiplicity. The
// digest is for parity only. Neither the input values nor DOM are exported.
func digest(values ...string) string {
	if len(values) == 0 {
		return ""
	}
	slices.Sort(values)
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, v := range values {
		_ = enc.Encode(v)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func signals(doc seo.PageExtraction, body []byte) seo.RenderSignals {
	var canonical, robots, links, media, schemas []string
	for _, c := range doc.Indexing.Canonicals {
		if c.Error != "" {
			canonical = append(canonical, c.Error+":"+c.Raw)
		} else {
			canonical = append(canonical, c.URL)
		}
	}
	for _, directive := range extract.DirectiveSources(doc.RobotsMeta, doc.MetaTags, nil) {
		robots = append(robots, directive.Agent+":"+strings.ToLower(directive.Value))
	}
	for _, l := range doc.Links {
		key, err := normalize.Normalize(l.URL)
		if err == nil {
			links = append(links, key)
		}
	}
	for _, record := range doc.JSONLD {
		raw := record.Raw
		var compact bytes.Buffer
		if json.Compact(&compact, []byte(raw)) == nil {
			raw = compact.String()
		}
		schemas = append(schemas, raw)
	}
	// Include responsive media sources even when there is no img element.
	z := html.NewTokenizer(bytes.NewReader(body))
	mediaCount := 0
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag, more := z.TagName()
		switch name := string(tag); name {
		case "img", "video", "audio", "source", "track":
			mediaCount++
			for more {
				k, v, rest := z.TagAttr()
				more = rest
				switch string(k) {
				case "src", "srcset", "poster", "sizes", "alt":
					media = append(media, name+":"+string(k)+":"+string(v))
				}
			}
		}
	}
	meta := extract.RobotsMetaDirectives(doc.RobotsMeta, doc.MetaTags)
	return seo.RenderSignals{
		Title: digest(doc.Title), Canonical: digest(canonical...), Directives: digest(robots...),
		Text: doc.TextHash, TextBytes: len(doc.MainText), Links: digest(links...), LinkCount: len(links),
		Media: digest(media...), MediaCount: mediaCount, Structured: digest(schemas...), Blocks: len(schemas),
		NoIndex: meta.NoIndex != "", NoSnippet: meta.NoSnippet != "",
	}
}

func compare(o *seo.RenderObservation) {
	a, b := o.Before, o.After
	for _, f := range []struct{ name, raw, dom string }{
		{"title", a.Title, b.Title}, {"canonical", a.Canonical, b.Canonical}, {"meta_robots", a.Directives, b.Directives},
		{"main_text", a.Text, b.Text}, {"links", a.Links, b.Links}, {"media", a.Media, b.Media}, {"structured_data", a.Structured, b.Structured},
	} {
		if f.raw != f.dom {
			o.Changes = append(o.Changes, f.name)
		}
	}
	o.Status = "observed"
	switch {
	case slices.Contains(o.Diagnostics, "navigation_blocked"):
		o.Status, o.Reason = "unknown", "navigation_blocked"
	case slices.Contains(o.Diagnostics, "consent_overlay"):
		o.Status, o.Reason = "unknown", "consent_overlay"
	case slices.Contains(o.Diagnostics, "hydration_error"):
		o.Status, o.Reason = "unknown", "hydration_error"
	case slices.Contains(o.Diagnostics, "script_error"):
		o.Status, o.Reason = "unknown", "script_error"
	case slices.Contains(o.Diagnostics, "resource_limit"):
		o.Status, o.Reason = "unknown", "resource_limit"
	case slices.Contains(o.Diagnostics, "dependency_unavailable"):
		o.Status, o.Reason = "unknown", "dependency_unavailable"
	case b.TextBytes == 0:
		o.Reason = "empty_shell"
	case !a.NoIndex && b.NoIndex || !a.NoSnippet && b.NoSnippet || a.TextBytes > b.TextBytes || b.LinkCount < a.LinkCount || b.Blocks < a.Blocks || b.MediaCount < a.MediaCount:
		o.Reason = "possible_loss"
	case a.Title != b.Title || a.Canonical != b.Canonical || a.Directives != b.Directives:
		o.Reason = "metadata_changed"
	case b.TextBytes > a.TextBytes || b.LinkCount > a.LinkCount || b.MediaCount > a.MediaCount || b.Blocks > a.Blocks:
		o.Reason = "enhanced"
	case len(o.Changes) > 0:
		o.Reason = "changed"
	default:
		o.Reason = "unchanged"
	}
}
