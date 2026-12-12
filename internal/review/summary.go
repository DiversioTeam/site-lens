package review

import (
	"encoding/json"
	"fmt"
	"os"
)

// Counts is an allowlist. Do not reuse the private result's map keys,
// timestamps, IDs, labels, excerpts, URL paths, owners or waiver reasons.
type Counts struct {
	Version    int  `json:"version"`
	Routes     int  `json:"routes"`
	Observed   int  `json:"observed"`
	Open       int  `json:"open"`
	Waived     int  `json:"waived"`
	Verified   int  `json:"verified"`
	Unverified int  `json:"unverified"`
	Limited    bool `json:"limited"`
}

func (d *Desk) WriteSummary(path string) error {
	c := Counts{Version: 1, Routes: d.Decision.Total, Observed: d.Decision.Observed, Open: d.Counts["open"], Waived: d.Counts["waived"], Verified: d.Counts["verified"], Unverified: d.Counts["unverified"], Limited: d.Counts["unverified"] > 0 || d.Decision.Observed < d.Decision.Total || len(d.Decision.IncompleteReasons) > 0}
	if err := os.Mkdir(path, 0700); err != nil {
		return fmt.Errorf("choose a new summary directory")
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	write := func(name string, b []byte) error {
		f, err := dir.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if e := f.Close(); err == nil {
			err = e
		}
		return err
	}
	body := fmt.Sprintf("Observed %d of %d route pairs. Open controls %d · Waived %d · Verified repairs %d · Unverified %d.", c.Observed, c.Routes, c.Open, c.Waived, c.Verified, c.Unverified)
	if c.Limited {
		body += " Evidence is limited."
	}
	if err := write("index.html", []byte(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Site Lens · Review counts</title><style>body{background:#f5f6f0;color:#163932;margin:8vh auto;padding:1rem;max-width:42rem;font:1.2em/1.6 system-ui,sans-serif}main{border-top:4px solid #006053}</style><main><h1>Review counts</h1><p>`+body+`</p><small>Aggregate counts only. Consult the private decision for release approval.</small></main></html>`)); err != nil {
		return err
	}
	if err := write("summary.md", []byte("# Review counts\n\n"+body+"\n")); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return write("summary.json", data)
}
