package db

import (
	"context"

	"github.com/Template7/backend/internal/models"
)

func (c *client) CreateDepositHistory(ctx context.Context, data models.DepositHistory) error {
	return c.db(ctx).Create(&data).Error
}

func (c *client) CreateWithdrawHistory(ctx context.Context, data models.WithdrawHistory) error {
	return c.db(ctx).Create(&data).Error
}

func (c *client) CreateTransferHistory(ctx context.Context, data models.TransferHistory) error {
	return c.db(ctx).Create(&data).Error
}

// HistoryFilter selects one page of a wallet's history.
type HistoryFilter struct {
	Currency string // empty: all currencies
	AfterId  int64  // return entries after this id (0: from the start)
	Limit    int    // at most this many entries; must be > 0
}

// historySources are the four kinds of entries in a wallet's history: the
// selected columns and the column holding the wallet id.
var historySources = []struct{ table, walletCol, columns string }{
	{"deposit_history", "wallet_id",
		"id, wallet_id, 'deposit' AS direction, currency, amount, balance_before, balance_after, note, created_at"},
	{"withdraw_history", "wallet_id",
		"id, wallet_id, 'withdraw' AS direction, currency, amount, balance_before, balance_after, note, created_at"},
	{"transfer_history", "from_wallet_id",
		"id, from_wallet_id AS wallet_id, 'transferOut' AS direction, currency, amount, sender_balance_before AS balance_before, sender_balance_after AS balance_after, note, created_at"},
	{"transfer_history", "to_wallet_id",
		"id, to_wallet_id AS wallet_id, 'transferIn' AS direction, currency, amount, receiver_balance_before AS balance_before, receiver_balance_after AS balance_after, note, created_at"},
}

// GetWalletBalanceHistory returns deposits, withdrawals and transfers of the
// wallet ordered by id. Ids are snowflake ids (time ordered and unique across
// all history tables), so this is chronological and a stable cursor.
func (c *client) GetWalletBalanceHistory(ctx context.Context, walletId string, f HistoryFilter) ([]models.WalletBalanceHistory, error) {
	parts := make([]interface{}, len(historySources))
	for i, src := range historySources {
		q := c.db(ctx).Table(src.table).Select(src.columns).
			Where(src.walletCol+" = ? AND id > ?", walletId, f.AfterId)
		if f.Currency != "" {
			q = q.Where("currency = ?", f.Currency)
		}
		parts[i] = q
	}

	union := c.db(ctx).Raw("? UNION ALL ? UNION ALL ? UNION ALL ?", parts...)
	var wbh []models.WalletBalanceHistory
	if err := c.db(ctx).Table("(?) AS u", union).Order("id").Limit(f.Limit).Scan(&wbh).Error; err != nil {
		return nil, err
	}
	return wbh, nil
}
