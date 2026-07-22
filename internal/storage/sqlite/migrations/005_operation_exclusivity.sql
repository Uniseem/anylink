-- Operation exclusivity depends on the parent operation state, not only on a
-- participant phase. A failed or already-committed participant still belongs
-- to the open global operation until that operation succeeds or rolls back.
DROP INDEX IF EXISTS idx_operation_participants_open;
CREATE INDEX IF NOT EXISTS idx_operation_participants_node
    ON operation_participants(node_id);
