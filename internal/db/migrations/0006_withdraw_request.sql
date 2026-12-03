-- Withdrawals need the admin's approval too: deposit requests become wallet
-- requests of either kind. The balance is checked when the admin approves.
ALTER TABLE deposit_request RENAME TO wallet_request;
ALTER TABLE wallet_request RENAME COLUMN deposit_history_id TO history_id;
ALTER TABLE wallet_request ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'deposit'
    CHECK (kind IN ('deposit', 'withdraw'));
ALTER TABLE wallet_request ALTER COLUMN kind DROP DEFAULT;
ALTER TABLE wallet_request RENAME CONSTRAINT deposit_request_pkey TO wallet_request_pkey;

DROP INDEX deposit_request_user_id_id;
DROP INDEX deposit_request_status_id;
CREATE INDEX wallet_request_user_id_kind_id ON wallet_request (user_id, kind, id);
CREATE INDEX wallet_request_kind_status_id  ON wallet_request (kind, status, id);
