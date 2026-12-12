-- Historical baseline 9950e8d, comments removed.
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS projects (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    description TEXT,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS sites (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    base_url    TEXT NOT NULL,
    base_domain TEXT NOT NULL,
    label       TEXT,
    created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_sites_project ON sites(project_id);

CREATE TABLE IF NOT EXISTS runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id         INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    state           TEXT NOT NULL DEFAULT 'queued',

    config_json     TEXT NOT NULL,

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

    checkpoint_json TEXT,

    created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_runs_site ON runs(site_id);
CREATE INDEX IF NOT EXISTS idx_runs_state ON runs(state);

CREATE TABLE IF NOT EXISTS url_attempts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    raw_url         TEXT NOT NULL,
    normalized_url  TEXT NOT NULL,

    attempt_number  INTEGER NOT NULL DEFAULT 1,
    status_code     INTEGER,
    content_type    TEXT,
    content_length  INTEGER,

    error_type      TEXT,
    error_message   TEXT,

    response_time_ms INTEGER,
    fetched_at      TEXT NOT NULL DEFAULT (datetime('now')),

    js_rendered     INTEGER NOT NULL DEFAULT 0,

    robots_allowed  INTEGER,

    redirect_chain_json TEXT,

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_attempts_run ON url_attempts(run_id);
CREATE INDEX IF NOT EXISTS idx_attempts_norm ON url_attempts(run_id, normalized_url);

CREATE TABLE IF NOT EXISTS saved_pages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    raw_url         TEXT NOT NULL,
    normalized_url  TEXT NOT NULL,
    canonical_url   TEXT,

    status_code     INTEGER NOT NULL,
    content_type    TEXT,
    content_length  INTEGER,

    title           TEXT,
    meta_description TEXT,
    h1              TEXT,
    h2              TEXT,
    h3              TEXT,
    word_count      INTEGER,
    lang            TEXT,
    charset         TEXT,
    viewport        TEXT,
    robots_meta     TEXT,

    meta_tags_json      TEXT,
    og_tags_json        TEXT,
    twitter_tags_json   TEXT,
    json_ld_json        TEXT,
    schema_org_json     TEXT,

    analytics_json      TEXT,

    images_json         TEXT,

    hreflang_json       TEXT,

    is_internal     INTEGER NOT NULL DEFAULT 1,

    internal_links_count  INTEGER NOT NULL DEFAULT 0,
    external_links_count  INTEGER NOT NULL DEFAULT 0,

    text_hash       TEXT,
    main_text       TEXT,
    main_text_truncated INTEGER NOT NULL DEFAULT 0,

    depth           INTEGER NOT NULL DEFAULT 0,
    response_time_ms INTEGER,
    js_rendered     INTEGER NOT NULL DEFAULT 0,

    saved_at        TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_pages_run_norm ON saved_pages(run_id, normalized_url);
CREATE INDEX IF NOT EXISTS idx_pages_run ON saved_pages(run_id);
CREATE INDEX IF NOT EXISTS idx_pages_status ON saved_pages(run_id, status_code);

CREATE TABLE IF NOT EXISTS links (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    source_url      TEXT NOT NULL,
    target_url      TEXT NOT NULL,

    anchor_text     TEXT,
    is_internal     INTEGER NOT NULL,
    target_domain   TEXT,
    placement       TEXT NOT NULL DEFAULT 'body',

    target_status   INTEGER,
    target_exists   INTEGER,

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_links_dedup ON links(run_id, source_url, target_url, placement);
CREATE INDEX IF NOT EXISTS idx_links_run ON links(run_id);
CREATE INDEX IF NOT EXISTS idx_links_target ON links(run_id, target_url);

CREATE TABLE IF NOT EXISTS issues (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    page_id         INTEGER REFERENCES saved_pages(id) ON DELETE CASCADE,
    url             TEXT NOT NULL,

    severity        TEXT NOT NULL DEFAULT 'warning',

    category        TEXT NOT NULL,

    issue_code      TEXT NOT NULL,
    issue_title     TEXT NOT NULL,
    details         TEXT,
    rule_version    TEXT,

    detected_at     TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_issues_run ON issues(run_id);
CREATE INDEX IF NOT EXISTS idx_issues_page ON issues(page_id);
CREATE INDEX IF NOT EXISTS idx_issues_category ON issues(run_id, category);

CREATE TABLE IF NOT EXISTS ai_jobs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id          INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,

    state           TEXT NOT NULL DEFAULT 'queued',

    baml_function   TEXT NOT NULL,
    baml_version    TEXT NOT NULL,
    schema_version  TEXT NOT NULL,

    provider        TEXT,
    model           TEXT,

    page_selection_json TEXT,
    prompt_params_json  TEXT,

    priority        INTEGER NOT NULL DEFAULT 0,
    timeout_secs    INTEGER NOT NULL DEFAULT 300,
    retry_count     INTEGER NOT NULL DEFAULT 0,
    max_retries     INTEGER NOT NULL DEFAULT 2,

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

CREATE TABLE IF NOT EXISTS ai_results (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id          INTEGER NOT NULL REFERENCES ai_jobs(id) ON DELETE CASCADE,
    page_id         INTEGER REFERENCES saved_pages(id) ON DELETE SET NULL,

    output_json     TEXT NOT NULL,
    trust_label     TEXT NOT NULL DEFAULT 'ai_inferred',

    created_at      TEXT NOT NULL DEFAULT (datetime('now')),

    FOREIGN KEY (job_id) REFERENCES ai_jobs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_airesults_job ON ai_results(job_id);
CREATE INDEX IF NOT EXISTS idx_airesults_page ON ai_results(page_id);

CREATE TABLE IF NOT EXISTS report_packages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id      INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id          INTEGER REFERENCES runs(id) ON DELETE SET NULL,

    report_date     TEXT NOT NULL,
    report_type     TEXT NOT NULL DEFAULT 'full',

    compare_run_id  INTEGER REFERENCES runs(id) ON DELETE SET NULL,

    schema_version  TEXT NOT NULL,
    rule_version    TEXT NOT NULL,
    config_json     TEXT NOT NULL,

    package_path    TEXT NOT NULL,
    stakeholder_html TEXT,
    technical_html  TEXT,
    raw_data_json   TEXT,

    created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_reports_project ON report_packages(project_id);
CREATE INDEX IF NOT EXISTS idx_reports_date ON report_packages(project_id, report_date);
