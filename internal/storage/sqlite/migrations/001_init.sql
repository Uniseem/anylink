-- WireMesh schema v1 (baseline §19)

PRAGMA foreign_keys = ON;

CREATE TABLE nodes (
    id                      TEXT PRIMARY KEY,
    name                    TEXT NOT NULL,
    transport_ip            TEXT NOT NULL UNIQUE,
    wg_public_key           TEXT NOT NULL UNIQUE,
    wg_listen_port          INTEGER NOT NULL CHECK(wg_listen_port BETWEEN 1 AND 65535),
    state                   TEXT NOT NULL,
    desired_config_version  INTEGER NOT NULL DEFAULT 0,
    applied_config_version  INTEGER NOT NULL DEFAULT 0,
    created_at              TEXT NOT NULL,
    deleted_at              TEXT
);

CREATE TABLE physical_links (
    id                      TEXT PRIMARY KEY,
    name                    TEXT,
    initiator_node_id       TEXT NOT NULL REFERENCES nodes(id),
    listener_node_id        TEXT NOT NULL REFERENCES nodes(id),
    endpoint_host           TEXT NOT NULL,
    endpoint_port           INTEGER NOT NULL CHECK(endpoint_port BETWEEN 1 AND 65535),
    persistent_keepalive    INTEGER NOT NULL DEFAULT 25,
    mtu                     INTEGER,
    state                   TEXT NOT NULL,
    last_handshake          TEXT,
    created_at              TEXT NOT NULL,
    deleted_at              TEXT,
    CHECK(initiator_node_id <> listener_node_id)
);

CREATE TABLE logical_networks (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,
    cidr            TEXT NOT NULL UNIQUE,
    display_color   TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL,
    revision        INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL,
    deleted_at      TEXT
);

CREATE TABLE logical_network_members (
    logical_network_id  TEXT NOT NULL REFERENCES logical_networks(id),
    node_id             TEXT NOT NULL REFERENCES nodes(id),
    overlay_ip          TEXT NOT NULL,
    joined_at           TEXT NOT NULL,
    removed_at          TEXT,
    PRIMARY KEY(logical_network_id, node_id)
);

CREATE TABLE logical_network_edges (
    logical_network_id  TEXT NOT NULL REFERENCES logical_networks(id),
    physical_link_id    TEXT NOT NULL REFERENCES physical_links(id),
    added_at            TEXT NOT NULL,
    removed_at          TEXT,
    PRIMARY KEY(logical_network_id, physical_link_id)
);

CREATE TABLE node_configs (
    node_id         TEXT NOT NULL REFERENCES nodes(id),
    version         INTEGER NOT NULL,
    config_json     TEXT NOT NULL,
    config_hash     TEXT NOT NULL,
    state           TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    PRIMARY KEY(node_id, version)
);

CREATE TABLE controller_endpoints (
    id              TEXT PRIMARY KEY,
    scheme          TEXT NOT NULL,
    host            TEXT NOT NULL,
    port            INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
    priority        INTEGER NOT NULL,
    state           TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    validated_at    TEXT
);

CREATE TABLE operations (
    id              TEXT PRIMARY KEY,
    type            TEXT NOT NULL,
    state           TEXT NOT NULL,
    request_json    TEXT NOT NULL,
    result_json     TEXT,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);

CREATE TABLE operation_participants (
    operation_id    TEXT NOT NULL REFERENCES operations(id),
    node_id         TEXT NOT NULL REFERENCES nodes(id),
    phase           TEXT NOT NULL,
    error_code      TEXT,
    updated_at      TEXT NOT NULL,
    PRIMARY KEY(operation_id, node_id)
);

CREATE TABLE audit_events (
    id              TEXT PRIMARY KEY,
    actor           TEXT NOT NULL,
    action          TEXT NOT NULL,
    target_type     TEXT NOT NULL,
    target_id       TEXT,
    payload_json    TEXT NOT NULL,
    created_at      TEXT NOT NULL
);

CREATE UNIQUE INDEX idx_physical_links_live_pair ON physical_links (
    CASE WHEN initiator_node_id < listener_node_id
        THEN initiator_node_id || '|' || listener_node_id
        ELSE listener_node_id || '|' || initiator_node_id
    END
) WHERE deleted_at IS NULL;

CREATE UNIQUE INDEX idx_members_live_overlay ON logical_network_members (
    logical_network_id,
    overlay_ip
) WHERE removed_at IS NULL;

CREATE UNIQUE INDEX idx_operation_participants_open ON operation_participants (
    node_id
) WHERE phase NOT IN ('committed', 'rolled_back', 'failed');
