-- Admin actions (and deposits, which only admins make): who did what to whom.
-- Rows are never updated or deleted, and outlive the users they name, so no
-- foreign keys.
CREATE TABLE audit_log (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id   UUID        NOT NULL,
    action     VARCHAR(32) NOT NULL,
    target_id  UUID        NOT NULL,
    detail     JSONB       NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_actor_id_id  ON audit_log (actor_id, id);
CREATE INDEX audit_log_target_id_id ON audit_log (target_id, id);
