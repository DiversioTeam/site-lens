CREATE TABLE IF NOT EXISTS render_observations (
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    observation_json TEXT NOT NULL CHECK(json_valid(observation_json)),
    PRIMARY KEY(run_id,url)
);

CREATE TABLE IF NOT EXISTS experience_evidence (
    id INTEGER PRIMARY KEY,
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    digest TEXT NOT NULL,
    evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json)),
    UNIQUE(run_id,digest)
);

UPDATE runs SET config_json='{"seed_url":"https://example.org/","normalization_version":"url-v3"}';
UPDATE crawl_coverage SET normalization_version='url-v3';
INSERT INTO render_observations VALUES(1,'https://example.org/','{"url":"https://example.org/","version":1,"status":"unknown","reason":"worker_unavailable"}');
INSERT INTO experience_evidence VALUES(1,1,'626540af771113bfdc1c067e88e94314d6b7814da6394af7085ecdb6b303665c','{"version":1,"collected_at":"2025-06-16T12:00:00Z","manual":[{"url":"https://example.org/","state":"initial","check":"keyboard","result":"needs_review"}]}');
