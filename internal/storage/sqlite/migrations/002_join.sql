-- T03: controller identity, join tokens, transport pool settings

CREATE TABLE controller_settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE join_tokens (
    id               TEXT PRIMARY KEY,
    token_hash       TEXT NOT NULL UNIQUE,
    nonce            TEXT NOT NULL,
    expires_at       TEXT NOT NULL,
    state            TEXT NOT NULL,
    claimed_node_id  TEXT REFERENCES nodes(id),
    claimed_at       TEXT,
    created_at       TEXT NOT NULL
);

CREATE INDEX idx_join_tokens_state ON join_tokens(state);
