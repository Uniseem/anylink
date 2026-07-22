-- T04: agent heartbeat tracking

ALTER TABLE nodes ADD COLUMN last_heartbeat_at TEXT;
ALTER TABLE nodes ADD COLUMN agent_version TEXT;
