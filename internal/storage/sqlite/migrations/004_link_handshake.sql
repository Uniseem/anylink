CREATE TABLE IF NOT EXISTS physical_link_handshake_acks (
  physical_link_id TEXT NOT NULL,
  node_id TEXT NOT NULL,
  acked_at TEXT NOT NULL,
  PRIMARY KEY (physical_link_id, node_id),
  FOREIGN KEY (physical_link_id) REFERENCES physical_links(id)
);
