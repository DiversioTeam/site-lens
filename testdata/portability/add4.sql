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

CREATE TABLE IF NOT EXISTS issue_evaluations (
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    family TEXT NOT NULL,
    scope TEXT NOT NULL,
    rule_version TEXT NOT NULL,
    evaluated_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY(run_id, family, scope)
);

UPDATE runs SET config_json='{"seed_url":"https://example.org/","normalization_version":"url-v2"}';
INSERT INTO crawl_coverage VALUES(1,'url-v2','exhausted','{"https://example.org/":"evaluated","https://example.org/guide/":"evaluated"}');
INSERT INTO attempt_history VALUES
(1, 'https://example.org/', '[{"sequence":1,"parent":0,"try":1,"request_url":"https://example.org/","status_code":200,"content_type":"text/html","termination":"success"}]'),
(2, 'https://example.org/guide/', '[{"sequence":1,"parent":0,"try":1,"request_url":"https://example.org/guide/","status_code":200,"content_type":"text/html","x_robots_tag":["nosnippet"],"termination":"success"}]');
INSERT INTO issue_evaluations VALUES(1,'extraction-issues-v','','extraction-issues-v11','2025-06-15 11:00:05');
