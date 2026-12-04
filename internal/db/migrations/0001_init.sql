-- Initial schema (PostgreSQL). Column names match the gorm models in
-- github.com/Template7/common/models.

CREATE TABLE "user" (
    id         VARCHAR(36)  PRIMARY KEY,
    username   VARCHAR(64)  NOT NULL UNIQUE,
    password   VARCHAR(64)  NOT NULL,              -- bcrypt hash
    nickname   VARCHAR(64)  NOT NULL DEFAULT '',
    email      VARCHAR(128) NOT NULL DEFAULT '',
    status     SMALLINT     NOT NULL DEFAULT 0,    -- auth.AccountStatus
    created_at TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT now()
);

CREATE TABLE wallet (
    id         VARCHAR(36) PRIMARY KEY,
    user_id    VARCHAR(36) NOT NULL UNIQUE REFERENCES "user" (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE balance (
    wallet_id  VARCHAR(36)    NOT NULL REFERENCES wallet (id),
    currency   VARCHAR(4)     NOT NULL,
    amount     NUMERIC(16, 4) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ    NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ    NOT NULL DEFAULT now(),
    PRIMARY KEY (wallet_id, currency),
    -- last line of defence: the service checks before withdrawing
    CONSTRAINT balance_not_negative CHECK (amount >= 0)
);

-- History rows keep the wallet id after a wallet is deleted (audit), so no
-- foreign keys. Ids are snowflake ids: time ordered and unique across all
-- three tables, used as the pagination cursor.
CREATE TABLE deposit_history (
    id             BIGINT         PRIMARY KEY,
    wallet_id      VARCHAR(36)    NOT NULL,
    currency       VARCHAR(4)     NOT NULL,
    amount         NUMERIC(16, 4) NOT NULL,
    balance_before NUMERIC(16, 4) NOT NULL,
    balance_after  NUMERIC(16, 4) NOT NULL,
    note           TEXT           NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ    NOT NULL DEFAULT now()
);
CREATE INDEX deposit_history_wallet_id_id ON deposit_history (wallet_id, id);
CREATE INDEX deposit_history_wallet_id_currency_id ON deposit_history (wallet_id, currency, id);

CREATE TABLE withdraw_history (
    id             BIGINT         PRIMARY KEY,
    wallet_id      VARCHAR(36)    NOT NULL,
    currency       VARCHAR(4)     NOT NULL,
    amount         NUMERIC(16, 4) NOT NULL,
    balance_before NUMERIC(16, 4) NOT NULL,
    balance_after  NUMERIC(16, 4) NOT NULL,
    note           TEXT           NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ    NOT NULL DEFAULT now()
);
CREATE INDEX withdraw_history_wallet_id_id ON withdraw_history (wallet_id, id);
CREATE INDEX withdraw_history_wallet_id_currency_id ON withdraw_history (wallet_id, currency, id);

CREATE TABLE transfer_history (
    id                      BIGINT         PRIMARY KEY,
    from_wallet_id          VARCHAR(36)    NOT NULL,
    to_wallet_id            VARCHAR(36)    NOT NULL,
    currency                VARCHAR(4)     NOT NULL,
    amount                  NUMERIC(16, 4) NOT NULL,
    sender_balance_before   NUMERIC(16, 4) NOT NULL,
    sender_balance_after    NUMERIC(16, 4) NOT NULL,
    receiver_balance_before NUMERIC(16, 4) NOT NULL,
    receiver_balance_after  NUMERIC(16, 4) NOT NULL,
    note                    TEXT           NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ    NOT NULL DEFAULT now(),
    CONSTRAINT transfer_history_distinct_wallets CHECK (from_wallet_id <> to_wallet_id)
);
CREATE INDEX transfer_history_from_id ON transfer_history (from_wallet_id, id);
CREATE INDEX transfer_history_from_currency_id ON transfer_history (from_wallet_id, currency, id);
CREATE INDEX transfer_history_to_id ON transfer_history (to_wallet_id, id);
CREATE INDEX transfer_history_to_currency_id ON transfer_history (to_wallet_id, currency, id);

CREATE TABLE idempotency_key (
    user_id      VARCHAR(36) NOT NULL,
    idem_key     VARCHAR(64) NOT NULL,
    request_hash CHAR(64)    NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, idem_key)
);
CREATE INDEX idempotency_key_created_at ON idempotency_key (created_at);

-- RBAC policies (casbin gorm-adapter layout; its own auto-migration is off)
CREATE TABLE casbin_rule (
    id    BIGSERIAL PRIMARY KEY,
    ptype VARCHAR(100),
    v0    VARCHAR(100),
    v1    VARCHAR(100),
    v2    VARCHAR(100),
    v3    VARCHAR(100),
    v4    VARCHAR(100),
    v5    VARCHAR(100)
);
CREATE UNIQUE INDEX idx_casbin_rule ON casbin_rule (ptype, v0, v1, v2, v3, v4, v5);
