-- Additional v3 evidence from 6a9ee91 / fda8690.
ALTER TABLE saved_pages ADD COLUMN accessibility_json TEXT;
CREATE TABLE IF NOT EXISTS site_ai_checks (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id             INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    run_id              INTEGER REFERENCES runs(id) ON DELETE SET NULL,
    base_url            TEXT NOT NULL,
    robots_url          TEXT NOT NULL,
    robots_status       INTEGER NOT NULL DEFAULT 0,
    llms_txt_url        TEXT NOT NULL,
    llms_txt_status     INTEGER NOT NULL DEFAULT 0,
    llms_txt_bytes      INTEGER NOT NULL DEFAULT 0,
    crawlers_json       TEXT,
    checked_at          TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_site_ai_checks_site ON site_ai_checks(site_id);
CREATE INDEX IF NOT EXISTS idx_site_ai_checks_run ON site_ai_checks(run_id);

CREATE TABLE IF NOT EXISTS analytics_snapshots (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id             INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    source              TEXT NOT NULL,
    property_id         TEXT,
    period_start        TEXT NOT NULL,
    period_end          TEXT NOT NULL,
    metrics_json        TEXT NOT NULL,
    top_pages_json      TEXT,
    ai_engines_json     TEXT,
    collected_at        TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_analytics_site_period ON analytics_snapshots(site_id, period_end DESC);
CREATE INDEX IF NOT EXISTS idx_analytics_source ON analytics_snapshots(site_id, source);
