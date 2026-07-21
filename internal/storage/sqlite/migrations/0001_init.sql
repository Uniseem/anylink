-- Anylink controller schema migration 1.
-- Equivalent to design §17.2. Do not add undocumented tables.
-- Apply with PRAGMA foreign_keys=OFF during CREATE (circular nodes↔links FKs),
-- then PRAGMA foreign_keys=ON and validate (§17.1).

CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

CREATE TABLE nodes (
  id                     INTEGER PRIMARY KEY AUTOINCREMENT,
  name                   TEXT NOT NULL,
  name_key               TEXT NOT NULL,
  wg_pubkey              TEXT NOT NULL UNIQUE,
  sign_pubkey            TEXT NOT NULL UNIQUE,
  tls_cert               TEXT NOT NULL,
  cert_serial            TEXT NOT NULL UNIQUE,
  wg_port                INTEGER NOT NULL CHECK(wg_port BETWEEN 1 AND 65535),
  mgmt_port              INTEGER NOT NULL CHECK(mgmt_port BETWEEN 1 AND 65535),
  architecture           TEXT NOT NULL CHECK(architecture IN ('amd64','arm64')),
  control_parent_id      INTEGER REFERENCES nodes(id) DEFERRABLE INITIALLY DEFERRED,
  control_link_id        INTEGER REFERENCES links(link_id) DEFERRABLE INITIALLY DEFERRED,
  lifecycle_state        TEXT NOT NULL CHECK(lifecycle_state IN (
                           'pending','provisioning','active','removing',
                           'deleted','aborted')),
  agent_version          TEXT NOT NULL DEFAULT '',
  desired_config_version INTEGER NOT NULL DEFAULT 0,
  local_cleanup_known    INTEGER NOT NULL DEFAULT 1 CHECK(local_cleanup_known IN (0,1)),
  revoked_at             INTEGER,
  created_at             INTEGER NOT NULL,
  last_seen_at           INTEGER NOT NULL DEFAULT 0,
  deleted_at             INTEGER,
  CHECK(control_parent_id IS NULL OR id <> control_parent_id)
) STRICT;

CREATE UNIQUE INDEX nodes_unique_live_name_key
ON nodes(name_key)
WHERE lifecycle_state NOT IN ('deleted','aborted');

CREATE INDEX nodes_by_parent ON nodes(control_parent_id);
CREATE INDEX nodes_by_state ON nodes(lifecycle_state);

CREATE TABLE address_allocations (
  node_id       INTEGER PRIMARY KEY REFERENCES nodes(id),
  overlay_ip    TEXT NOT NULL UNIQUE,
  transport_ip  TEXT NOT NULL UNIQUE,
  state         TEXT NOT NULL CHECK(state IN ('allocated','burned')),
  allocated_at  INTEGER NOT NULL,
  burned_at     INTEGER
) STRICT;

CREATE TABLE links (
  link_id                     INTEGER PRIMARY KEY AUTOINCREMENT,
  listener_node_id            INTEGER NOT NULL REFERENCES nodes(id),
  initiator_node_id           INTEGER NOT NULL REFERENCES nodes(id),
  kind                        TEXT NOT NULL CHECK(kind IN ('control','secondary')),
  listener_endpoint_host      TEXT NOT NULL,
  listener_wg_endpoint_port   INTEGER NOT NULL CHECK(listener_wg_endpoint_port BETWEEN 1 AND 65535),
  listener_mgmt_endpoint_port INTEGER CHECK(listener_mgmt_endpoint_port BETWEEN 1 AND 65535),
  state                       TEXT NOT NULL CHECK(state IN (
                                'pending','prepared','active','removing',
                                'deleted','aborted')),
  created_at                  INTEGER NOT NULL,
  removed_at                  INTEGER,
  last_handshake_at           INTEGER NOT NULL DEFAULT 0,
  CHECK(listener_node_id <> initiator_node_id),
  CHECK((kind='control' AND listener_mgmt_endpoint_port IS NOT NULL)
     OR (kind='secondary' AND listener_mgmt_endpoint_port IS NULL))
) STRICT;

CREATE UNIQUE INDEX links_unique_live_pair
ON links(
  min(listener_node_id, initiator_node_id),
  max(listener_node_id, initiator_node_id)
)
WHERE state NOT IN ('deleted','aborted');

CREATE UNIQUE INDEX one_live_control_link_per_child
ON links(initiator_node_id)
WHERE kind='control' AND state NOT IN ('deleted','aborted');

CREATE INDEX links_by_listener ON links(listener_node_id, state);
CREATE INDEX links_by_initiator ON links(initiator_node_id, state);

CREATE TABLE policies (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  anchor_node_id     INTEGER NOT NULL REFERENCES nodes(id),
  source_mode        TEXT NOT NULL CHECK(source_mode IN ('exact','subtree')),
  source_node_id     INTEGER NOT NULL REFERENCES nodes(id),
  dst_prefix         TEXT NOT NULL,
  via_link_id        INTEGER NOT NULL REFERENCES links(link_id),
  state              TEXT NOT NULL CHECK(state IN ('active','deleted')),
  created_at         INTEGER NOT NULL,
  deleted_at         INTEGER
) STRICT;

CREATE INDEX policies_by_anchor ON policies(anchor_node_id, state);
CREATE INDEX policies_by_source ON policies(source_node_id, state);
CREATE INDEX policies_by_link ON policies(via_link_id, state);

CREATE TABLE epochs (
  epoch                  INTEGER PRIMARY KEY,
  state                  TEXT NOT NULL CHECK(state IN (
                           'creating','preparing','prepared','activating',
                           'rolling_back','aborted','commit_decided',
                           'finalizing','finalized')),
  base_revision          INTEGER NOT NULL,
  committed_revision     INTEGER,
  changeset_json         TEXT NOT NULL,
  old_snapshot_json      TEXT NOT NULL,
  new_snapshot_json      TEXT NOT NULL,
  activation_order_json  TEXT NOT NULL,
  rollback_order_json    TEXT NOT NULL DEFAULT '[]',
  current_index          INTEGER NOT NULL DEFAULT 0,
  created_at             INTEGER NOT NULL,
  updated_at             INTEGER NOT NULL
) STRICT;

CREATE TABLE epoch_participants (
  epoch          INTEGER NOT NULL REFERENCES epochs(epoch),
  node_id        INTEGER NOT NULL REFERENCES nodes(id),
  config_version INTEGER NOT NULL,
  semantic_hash  TEXT NOT NULL,
  artifact_hash  TEXT NOT NULL,
  state          TEXT NOT NULL CHECK(state IN (
                   'pending','prepared','activated','rolling_back',
                   'rolled_back','finalized','abandoned')),
  prepared_at    INTEGER,
  activated_at   INTEGER,
  finalized_at   INTEGER,
  closed_at      INTEGER,
  close_reason   TEXT NOT NULL DEFAULT '',
  last_error     TEXT NOT NULL DEFAULT '',
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY(epoch, node_id)
) STRICT;

CREATE UNIQUE INDEX one_open_epoch_per_node
ON epoch_participants(node_id)
WHERE closed_at IS NULL;

CREATE INDEX epoch_participants_by_state
ON epoch_participants(epoch, state);

CREATE TABLE node_configs (
  node_id       INTEGER NOT NULL REFERENCES nodes(id),
  version       INTEGER NOT NULL,
  epoch         INTEGER NOT NULL REFERENCES epochs(epoch),
  state         TEXT NOT NULL CHECK(state IN ('prepared','active','previous','aborted')),
  semantic_hash TEXT NOT NULL,
  artifact_hash TEXT NOT NULL,
  json          TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  applied_at    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(node_id, version),
  UNIQUE(node_id, artifact_hash)
) STRICT;

CREATE UNIQUE INDEX one_active_config_per_node
ON node_configs(node_id)
WHERE state='active';

CREATE INDEX node_configs_by_semantic
ON node_configs(node_id, semantic_hash);

CREATE TABLE join_tokens (
  jti                TEXT PRIMARY KEY,
  token_hash         TEXT NOT NULL UNIQUE,
  listener_id        INTEGER NOT NULL REFERENCES nodes(id),
  ticket_json        TEXT NOT NULL,
  state              TEXT NOT NULL CHECK(state IN (
                       'issued','claimed','provisioning','commit_decided',
                       'committed','aborted','expired','failed')),
  claimed_node_id    INTEGER REFERENCES nodes(id),
  claim_nonce        TEXT,
  claim_fingerprint  TEXT,
  epoch              INTEGER REFERENCES epochs(epoch),
  created_at         INTEGER NOT NULL,
  claim_before       INTEGER NOT NULL,
  claimed_at         INTEGER,
  commit_decided_at  INTEGER,
  committed_at       INTEGER,
  failure_reason     TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX join_tokens_by_listener_state
ON join_tokens(listener_id, state);

CREATE TABLE operations (
  operation_id    TEXT PRIMARY KEY,
  type            TEXT NOT NULL,
  state           TEXT NOT NULL CHECK(state IN (
                    'queued','preparing','waiting','activating','commit_decided',
                    'finalizing','succeeded','failed','cancelled')),
  outcome_code    TEXT NOT NULL DEFAULT '',
  subject_type    TEXT NOT NULL,
  subject_id      INTEGER,
  epoch           INTEGER REFERENCES epochs(epoch),
  idempotency_key TEXT,
  payload_json    TEXT NOT NULL,
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX operations_idempotency
ON operations(type, idempotency_key)
WHERE idempotency_key IS NOT NULL;

CREATE INDEX operations_by_state ON operations(state, updated_at);

CREATE TABLE provisioning_sessions (
  session_id         TEXT PRIMARY KEY,
  jti                TEXT NOT NULL UNIQUE REFERENCES join_tokens(jti),
  listener_id        INTEGER NOT NULL REFERENCES nodes(id),
  pending_node_id    INTEGER NOT NULL REFERENCES nodes(id),
  operation_id       TEXT NOT NULL REFERENCES operations(operation_id),
  state              TEXT NOT NULL CHECK(state IN (
                       'claimed','listener_preparing','ready',
                       'commit_decided','committed','aborted','failed')),
  ready_payload_hash TEXT,
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL,
  last_error         TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE commands (
  command_id       TEXT PRIMARY KEY,
  operation_id     TEXT REFERENCES operations(operation_id),
  type             TEXT NOT NULL,
  target_node_id   INTEGER NOT NULL REFERENCES nodes(id),
  epoch            INTEGER NOT NULL DEFAULT 0,
  request_hash     TEXT NOT NULL,
  envelope_bytes   BLOB NOT NULL,
  status           TEXT NOT NULL CHECK(status IN (
                   'pending','sent','acked','failed','cancelled')),
  attempt_count    INTEGER NOT NULL DEFAULT 0,
  next_attempt_at  INTEGER NOT NULL DEFAULT 0,
  last_error       TEXT NOT NULL DEFAULT '',
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL
) STRICT;

CREATE INDEX commands_retry_queue
ON commands(status, next_attempt_at);

CREATE TABLE command_results (
  command_id  TEXT PRIMARY KEY REFERENCES commands(command_id),
  node_id     INTEGER NOT NULL REFERENCES nodes(id),
  status      TEXT NOT NULL,
  result_hash TEXT NOT NULL,
  detail_json TEXT NOT NULL,
  at          INTEGER NOT NULL
) STRICT;

CREATE TABLE node_upstream_state (
  node_id         INTEGER PRIMARY KEY REFERENCES nodes(id),
  last_acked_seq  INTEGER NOT NULL DEFAULT 0,
  last_acked_hash TEXT NOT NULL DEFAULT '',
  isolated        INTEGER NOT NULL DEFAULT 0 CHECK(isolated IN (0,1)),
  updated_at      INTEGER NOT NULL
) STRICT;

CREATE TABLE releases (
  version        TEXT PRIMARY KEY,
  manifest_json  TEXT NOT NULL,
  signature      BLOB NOT NULL,
  state          TEXT NOT NULL CHECK(state IN ('cached','approved','retired')),
  created_at     INTEGER NOT NULL
) STRICT;

CREATE TABLE asset_blobs (
  sha256          TEXT PRIMARY KEY,
  size_bytes      INTEGER NOT NULL CHECK(size_bytes >= 0),
  local_state     TEXT NOT NULL CHECK(local_state IN ('missing','partial','verified')),
  verified_at     INTEGER,
  last_accessed_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE release_assets (
  version       TEXT NOT NULL REFERENCES releases(version),
  platform      TEXT NOT NULL,
  component     TEXT NOT NULL,
  sha256        TEXT NOT NULL REFERENCES asset_blobs(sha256),
  size_bytes    INTEGER NOT NULL CHECK(size_bytes >= 0),
  PRIMARY KEY(version, platform, component)
) STRICT;

CREATE INDEX release_assets_by_digest ON release_assets(sha256);
