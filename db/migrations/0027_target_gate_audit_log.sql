-- Append-only audit of per-task target_gate changes (PATCH /api/tasks/{id}
-- with target_gate). The row is written in the same transaction as the tasks
-- update, so a gate change can never be visible without the row that says who
-- made it, from which address, and what the flag was before. No foreign key:
-- the history outlives the task it belongs to.
CREATE TABLE IF NOT EXISTS target_gate_audit_log (
    id          BIGSERIAL PRIMARY KEY,
    changed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    task_id     BIGINT NOT NULL,
    changed_by  TEXT NOT NULL DEFAULT '',
    remote_addr TEXT NOT NULL DEFAULT '',
    before      BOOLEAN NOT NULL,
    after       BOOLEAN NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_target_gate_audit_log_task ON target_gate_audit_log (task_id, id DESC);
