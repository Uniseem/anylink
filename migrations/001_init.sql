-- WireMesh schema placeholder (T02 will flesh out §19 tables).
-- T00: migration runner expects this file to exist.

CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL DEFAULT (datetime('now'))
);

INSERT INTO schema_migrations(version) VALUES (1);
