-- Additive equivalent of 2ea6b09. No distinct v2 DDL in this history.
ALTER TABLE saved_pages ADD COLUMN h1_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE saved_pages ADD COLUMN content_signals_json TEXT;
UPDATE saved_pages SET h1_count=1 WHERE h1 IS NOT NULL;
