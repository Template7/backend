-- Ids become native UUIDs (16 bytes, validated by the database) and notes get
-- the same 255-character limit the API enforces.

ALTER TABLE wallet  DROP CONSTRAINT wallet_user_id_fkey;
ALTER TABLE balance DROP CONSTRAINT balance_wallet_id_fkey;

ALTER TABLE "user" ALTER COLUMN id TYPE UUID USING id::uuid;
ALTER TABLE wallet
    ALTER COLUMN id      TYPE UUID USING id::uuid,
    ALTER COLUMN user_id TYPE UUID USING user_id::uuid;
ALTER TABLE balance ALTER COLUMN wallet_id TYPE UUID USING wallet_id::uuid;

ALTER TABLE wallet  ADD CONSTRAINT wallet_user_id_fkey    FOREIGN KEY (user_id)   REFERENCES "user" (id);
ALTER TABLE balance ADD CONSTRAINT balance_wallet_id_fkey FOREIGN KEY (wallet_id) REFERENCES wallet (id);

ALTER TABLE deposit_history
    ALTER COLUMN wallet_id TYPE UUID USING wallet_id::uuid,
    ALTER COLUMN note      TYPE VARCHAR(255);
ALTER TABLE withdraw_history
    ALTER COLUMN wallet_id TYPE UUID USING wallet_id::uuid,
    ALTER COLUMN note      TYPE VARCHAR(255);
ALTER TABLE transfer_history
    ALTER COLUMN from_wallet_id TYPE UUID USING from_wallet_id::uuid,
    ALTER COLUMN to_wallet_id   TYPE UUID USING to_wallet_id::uuid,
    ALTER COLUMN note           TYPE VARCHAR(255);

ALTER TABLE idempotency_key ALTER COLUMN user_id TYPE UUID USING user_id::uuid;
