-- The admin dashboard sums history by day: index the time column it filters on.
CREATE INDEX deposit_history_created_at  ON deposit_history (created_at);
CREATE INDEX withdraw_history_created_at ON withdraw_history (created_at);
CREATE INDEX transfer_history_created_at ON transfer_history (created_at);
CREATE INDEX user_created_at             ON "user" (created_at);
