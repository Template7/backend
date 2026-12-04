-- Users ask for deposits; the admin approves (the money is added then) or
-- rejects them. Rows are kept after review, and after the user is deleted, so
-- no foreign keys.
CREATE TABLE deposit_request (
    id                 BIGINT        PRIMARY KEY,           -- snowflake id
    user_id            UUID          NOT NULL,              -- who asked
    wallet_id          UUID          NOT NULL,
    currency           VARCHAR(4)    NOT NULL,
    amount             NUMERIC(16, 4) NOT NULL CHECK (amount > 0),
    note               VARCHAR(255)  NOT NULL DEFAULT '',
    status             VARCHAR(16)   NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    reviewed_by        UUID,                                -- the admin; null until reviewed
    review_note        VARCHAR(255)  NOT NULL DEFAULT '',   -- e.g. why it was rejected
    reviewed_at        TIMESTAMPTZ,                         -- approved, rejected or cancelled
    deposit_history_id BIGINT,                              -- set when approved
    created_at         TIMESTAMPTZ   NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ   NOT NULL DEFAULT now()
);
CREATE INDEX deposit_request_user_id_id ON deposit_request (user_id, id);
CREATE INDEX deposit_request_status_id  ON deposit_request (status, id);
