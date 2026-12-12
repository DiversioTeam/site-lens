package seo

import "encoding/json"

// CrawlCheckpoint binds one saved frontier to the original effective settings.
// The crawler owns the payload schema. Storage verifies the version and the
// integrity of the original bytes without interpreting scheduler internals.
type CrawlCheckpoint struct {
	Version    int             `json:"version"`
	ConfigHash string          `json:"config_sha256"`
	Payload    json.RawMessage `json:"payload"`
}
