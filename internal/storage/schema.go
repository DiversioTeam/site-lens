// Package storage provides the SQLite persistence layer for Site Lens. It owns
// all schema definitions, migrations, and query operations.
//
// Design invariants (from plan 004):
//   - Raw URL attempts are stored separately from normalized saved pages.
//   - One normalized URL per run (UNIQUE constraint on run_id + normalized_url).
//   - Run state is explicit, never inferred from page counts.
//   - All structured fields use typed storage; no silent JSON drift.
//   - Links are stored as source→target edges with per-run uniqueness.
//   - Post-crawl link-status hydration is explicit.
//   - AI jobs and results are versioned and traceable.
//   - Report packages are dated and carry provenance metadata.
package storage

// Schema version for migration tracking.
const SchemaVersion = 8

// InitSQL returns the complete DDL for the current schema version.
// Migrations will be applied incrementally in production; this
// function exists for fresh-install convenience and test fixtures.
func InitSQL() string {
	return `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

-- ────────────────────────────────────────────────────────────────
-- Projects: top-level organizational unit
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS projects (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    description TEXT,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

-- ────────────────────────────────────────────────────────────────
-- Sites: a domain/URL scope within a project
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS sites (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    base_url    TEXT NOT NULL,          -- raw URL as entered
    base_domain TEXT NOT NULL,          -- normalized domain
    label       TEXT,
    created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_sites_project ON sites(project_id);

-- ────────────────────────────────────────────────────────────────
-- Runs: a single crawl execution with explicit state
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id         INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    state           TEXT NOT NULL DEFAULT 'queued',
        -- queued | running | paused | stopping | stopped | failed | completed

    -- Configuration snapshot at start time
    config_json     TEXT NOT NULL,

    -- Explicit metrics (never inferred from child rows)
    discovered      INTEGER NOT NULL DEFAULT 0,
    scheduled        INTEGER NOT NULL DEFAULT 0,
    attempted        INTEGER NOT NULL DEFAULT 0,
    saved_pages      INTEGER NOT NULL DEFAULT 0,
    failed_attempts  INTEGER NOT NULL DEFAULT 0,
    depth_reached    INTEGER NOT NULL DEFAULT 0,

    failed_at       TEXT,
    started_at      TEXT,
    paused_at       TEXT,
    resumed_at      TEXT,
    stopped_at      TEXT,
    completed_at    TEXT,

    -- Resume checkpoint: serialized queue state
    checkpoint_json TEXT,

    created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS run_owners (
 run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
 host BLOB NOT NULL,
 pid INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_runs_site ON runs(site_id);
CREATE INDEX IF NOT EXISTS idx_runs_state ON runs(state);

-- ────────────────────────────────────────────────────────────────
-- URL Attempts: every fetch attempt, success or failure
-- One row per attempt. Multiple attempts per normalized URL
-- are allowed (retries, re-fetches).
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS url_attempts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    raw_url         TEXT NOT NULL,          -- URL as discovered
    normalized_url  TEXT NOT NULL,          -- after normalize.Normalize

    attempt_number  INTEGER NOT NULL DEFAULT 1,
    status_code     INTEGER,               -- HTTP status (NULL if no response)
    content_type    TEXT,
    content_length  INTEGER,               -- bytes

    -- Coarse error classification
    error_type      TEXT,                   -- dns_not_found | timeout | conn_refused | ssl_error | connection_error
    error_message   TEXT,

    -- Timing
    response_time_ms INTEGER,
    fetched_at      TEXT NOT NULL DEFAULT (datetime('now')),

    -- JS rendering
    js_rendered     INTEGER NOT NULL DEFAULT 0,

    -- robots.txt decision
    robots_allowed  INTEGER,               -- NULL = not checked/not applicable

    -- Redirect chain
    redirect_chain_json TEXT,

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

-- Optional companion rows allow historical databases to keep their original facts.
CREATE TABLE IF NOT EXISTS attempt_history (
    attempt_id INTEGER PRIMARY KEY REFERENCES url_attempts(id) ON DELETE CASCADE,
    final_url  TEXT NOT NULL,
    hops_json  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS crawl_coverage (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    normalization_version TEXT NOT NULL,
    completion_reason TEXT NOT NULL,
    dispositions_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS provider_policies (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    snapshot_json TEXT NOT NULL CHECK(json_valid(snapshot_json))
);

CREATE TABLE IF NOT EXISTS render_observations (
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    observation_json TEXT NOT NULL CHECK(json_valid(observation_json)),
    PRIMARY KEY(run_id,url)
);

CREATE TABLE IF NOT EXISTS run_discovery (
    run_id INTEGER PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json))
);

CREATE TABLE IF NOT EXISTS issue_evaluations (
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    family TEXT NOT NULL,
    scope TEXT NOT NULL,
    rule_version TEXT NOT NULL,
    evaluated_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY(run_id, family, scope)
);

CREATE INDEX IF NOT EXISTS idx_attempts_run ON url_attempts(run_id);
CREATE INDEX IF NOT EXISTS idx_attempts_norm ON url_attempts(run_id, normalized_url);

-- ────────────────────────────────────────────────────────────────
-- Saved Pages: one row per unique normalized URL per run.
-- Only pages that produced a usable HTTP response.
-- Error-only attempts live only in url_attempts.
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS saved_pages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    raw_url         TEXT NOT NULL,
    normalized_url  TEXT NOT NULL,
    canonical_url   TEXT,                   -- from <link rel=canonical>

    status_code     INTEGER NOT NULL,
    content_type    TEXT,
    content_length  INTEGER,

    -- Extracted metadata
    title           TEXT,
    meta_description TEXT,
    h1              TEXT,
    h1_count        INTEGER NOT NULL DEFAULT 0, -- count of non-empty H1 elements
    h2              TEXT,                   -- JSON array of H2 text values
    h3              TEXT,                   -- JSON array of H3 text values
    word_count      INTEGER,
    lang            TEXT,
    charset         TEXT,
    viewport        TEXT,
    robots_meta     TEXT,

    -- Structured data (stored as JSON text; typed by store/load layer)
    meta_tags_json      TEXT,
    og_tags_json        TEXT,
    twitter_tags_json   TEXT,
    json_ld_json        TEXT,
    schema_org_json     TEXT,

    -- Analytics markers
    analytics_json      TEXT,

    -- Image references
    images_json         TEXT,

    -- Hreflang
    hreflang_json       TEXT,

    -- Deterministic content-signal payloads
    content_signals_json TEXT,

    -- Deterministic accessibility signals
    accessibility_json  TEXT,
    indexing_json       TEXT,

    -- Classification
    is_internal     INTEGER NOT NULL DEFAULT 1,

    -- Link counts
    internal_links_count  INTEGER NOT NULL DEFAULT 0,
    external_links_count  INTEGER NOT NULL DEFAULT 0,

    -- Content signals for AI and duplicate detection
    text_hash       TEXT,                   -- hash of main text
    main_text       TEXT,                   -- extracted body text
    main_text_truncated INTEGER NOT NULL DEFAULT 0,

    depth           INTEGER NOT NULL DEFAULT 0,
    response_time_ms INTEGER,
    js_rendered     INTEGER NOT NULL DEFAULT 0,

    saved_at        TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

-- One normalized URL per run: enforces deduplication at the database level
CREATE UNIQUE INDEX IF NOT EXISTS idx_pages_run_norm ON saved_pages(run_id, normalized_url);
CREATE INDEX IF NOT EXISTS idx_pages_run ON saved_pages(run_id);
CREATE INDEX IF NOT EXISTS idx_pages_status ON saved_pages(run_id, status_code);

-- Passage evidence is loaded only for offline retrieval. Legacy rows have no
-- snapshot and remain distinguishable from evaluated pages with zero blocks.
CREATE TABLE IF NOT EXISTS page_passages (
    page_id INTEGER PRIMARY KEY REFERENCES saved_pages(id) ON DELETE CASCADE,
    payload_json TEXT NOT NULL
);

-- ────────────────────────────────────────────────────────────────
-- Links: source→target edges within a run.
-- Deduplicated by (run_id, source_url, target_url, placement).
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS links (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    source_url      TEXT NOT NULL,          -- normalized source page URL
    target_url      TEXT NOT NULL,          -- normalized target URL

    anchor_text     TEXT,
    is_internal     INTEGER NOT NULL,
    target_domain   TEXT,
    placement       TEXT NOT NULL DEFAULT 'body',
        -- navigation | footer | body | image

    -- Post-crawl hydration fields (NULL until hydrated)
    target_status   INTEGER,               -- HTTP status of target
    target_exists   INTEGER,               -- 1 = target page saved, 0 = not

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_links_dedup ON links(run_id, source_url, target_url, placement);
CREATE INDEX IF NOT EXISTS idx_links_run ON links(run_id);
CREATE INDEX IF NOT EXISTS idx_links_target ON links(run_id, target_url);

-- ────────────────────────────────────────────────────────────────
-- Issues: detected SEO issues, versioned by rule engine version
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS issues (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    page_id         INTEGER REFERENCES saved_pages(id) ON DELETE CASCADE,
    url             TEXT NOT NULL,          -- normalized URL

    severity        TEXT NOT NULL DEFAULT 'warning',
        -- error | warning | info
    category        TEXT NOT NULL,
        -- SEO | Technical | Content | Mobile | Accessibility | Social | Performance
    issue_code      TEXT NOT NULL,          -- stable identifier, e.g. 'missing_title'
    issue_title     TEXT NOT NULL,          -- human-readable title
    details         TEXT,                   -- specific measurement/context
    rule_version    TEXT,                   -- version of the rule that produced this

    detected_at     TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_issues_run ON issues(run_id);
CREATE INDEX IF NOT EXISTS idx_issues_page ON issues(page_id);
CREATE INDEX IF NOT EXISTS idx_issues_category ON issues(run_id, category);

-- ────────────────────────────────────────────────────────────────
-- AI Jobs: BAML-backed asynchronous AI analysis jobs
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS ai_jobs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    state           TEXT NOT NULL DEFAULT 'queued',
        -- queued | running | completed | failed | cancelled

    baml_function   TEXT NOT NULL,          -- fully qualified BAML function name
    baml_version    TEXT NOT NULL,          -- function version hash/tag
    schema_version  TEXT NOT NULL,          -- output schema version

    provider        TEXT,                   -- e.g. anthropic, openai, gemini
    model           TEXT,                   -- e.g. claude-sonnet-4-20250514

    page_selection_json TEXT,              -- which pages to analyze
    prompt_params_json  TEXT,              -- extra params passed to the BAML function

    -- Execution
    priority        INTEGER NOT NULL DEFAULT 0,
    timeout_secs    INTEGER NOT NULL DEFAULT 300,
    retry_count     INTEGER NOT NULL DEFAULT 0,
    max_retries     INTEGER NOT NULL DEFAULT 2,

    -- Results
    token_input     INTEGER,
    token_output    INTEGER,
    cost_usd        REAL,

    error_message   TEXT,
    fallback_used   INTEGER NOT NULL DEFAULT 0,
    fallback_trace_json TEXT,

    queued_at       TEXT NOT NULL DEFAULT (datetime('now')),
    started_at      TEXT,
    completed_at    TEXT,

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_aijobs_run ON ai_jobs(run_id);
CREATE INDEX IF NOT EXISTS idx_aijobs_state ON ai_jobs(state);

-- ────────────────────────────────────────────────────────────────
-- AI Results: structured outputs from completed AI jobs
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS ai_results (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id          INTEGER NOT NULL REFERENCES ai_jobs(id) ON DELETE CASCADE,
    page_id         INTEGER REFERENCES saved_pages(id) ON DELETE SET NULL,

    output_json     TEXT NOT NULL,          -- structured BAML output
    trust_label     TEXT NOT NULL DEFAULT 'ai_inferred',
        -- ai_inferred | ai_recommended | ai_generated

    created_at      TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (job_id) REFERENCES ai_jobs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_airesults_job ON ai_results(job_id);
CREATE INDEX IF NOT EXISTS idx_airesults_page ON ai_results(page_id);

-- ────────────────────────────────────────────────────────────────
-- Report Packages: dated, project-local, reproducible
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS report_packages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id      INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id          INTEGER REFERENCES runs(id) ON DELETE SET NULL,

    report_date     TEXT NOT NULL,          -- YYYY-MM-DD
    report_type     TEXT NOT NULL DEFAULT 'full',
        -- full | stakeholder | technical | comparison

    -- For comparisons, the second run
    compare_run_id  INTEGER REFERENCES runs(id) ON DELETE SET NULL,

    -- Provenance
    schema_version  TEXT NOT NULL,
    rule_version    TEXT NOT NULL,
    config_json     TEXT NOT NULL,

    -- Package file paths relative to project report directory
    package_path    TEXT NOT NULL,
    stakeholder_html TEXT,
    technical_html  TEXT,
    raw_data_json   TEXT,

    created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_reports_project ON report_packages(project_id);
CREATE INDEX IF NOT EXISTS idx_reports_date ON report_packages(project_id, report_date);

-- ────────────────────────────────────────────────────────────────
-- Site AI Readiness Checks: robots.txt AI crawler policies & /llms.txt
-- ────────────────────────────────────────────────────────────────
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

-- Optional response diagnostics. Legacy checks retain unknown body types.
CREATE TABLE IF NOT EXISTS site_ai_document_checks (
    check_id         INTEGER PRIMARY KEY REFERENCES site_ai_checks(id) ON DELETE CASCADE,
    robots_has_html  INTEGER NOT NULL CHECK (robots_has_html IN (0,1)),
    llms_txt_kind    TEXT NOT NULL CHECK (llms_txt_kind IN ('','text','empty','partial','html','non_text'))
);

-- ────────────────────────────────────────────────────────────────
-- Analytics Snapshots: longitudinal GSC / GA4 / AI referral windows
-- ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS analytics_snapshots (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id             INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    source              TEXT NOT NULL,          -- gsc | ga4 | ai_referrals | combined
    property_id         TEXT,
    period_start        TEXT NOT NULL,          -- YYYY-MM-DD
    period_end          TEXT NOT NULL,          -- YYYY-MM-DD
    metrics_json        TEXT NOT NULL,
    top_pages_json      TEXT,
    ai_engines_json     TEXT,
    collected_at        TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_analytics_site_period ON analytics_snapshots(site_id, period_end DESC);
CREATE INDEX IF NOT EXISTS idx_analytics_source ON analytics_snapshots(site_id, source);

-- ────────────────────────────────────────────────────────────────
-- Future: local SEO tables (deferred, schema placeholders)
-- locations, listings, citations, reviews, rank_observations
-- will be added via migrations.
-- ────────────────────────────────────────────────────────────────
` + observationSchema + experienceSchema + checkpointSchema + graphSchema + validatorSchema
}
