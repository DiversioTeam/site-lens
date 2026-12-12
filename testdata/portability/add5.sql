ALTER TABLE saved_pages ADD COLUMN indexing_json TEXT;
CREATE TABLE IF NOT EXISTS run_discovery (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json))
);

CREATE TABLE IF NOT EXISTS provider_policies (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json))
);

CREATE TABLE IF NOT EXISTS observation_sets (
    id INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    scope TEXT NOT NULL,
    period_end TEXT NOT NULL,
    identity TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
    UNIQUE (site_id, identity, revision)
);
CREATE INDEX IF NOT EXISTS observation_sets_site_source ON observation_sets(site_id, source, scope, period_end);

UPDATE saved_pages SET indexing_json='{"canonicals":[{"source":"html","raw":"/","url":"https://example.org/"}]}' WHERE id=1;
UPDATE saved_pages SET indexing_json='{}' WHERE id=2;
INSERT INTO run_discovery VALUES(1,'{"version":1,"inventory":[{"url":"https://example.org/guide/","family":"guides","priority":1,"visibility":"public"}]}');
