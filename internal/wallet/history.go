package wallet

import (
	"context"
	"strconv"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/t7Error"
	walletV1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
)

const (
	DefaultHistoryLimit = 50
	MaxHistoryLimit     = 200
)

// HistoryQuery selects one page of history.
type HistoryQuery struct {
	Currency *walletV1.Currency // nil: all currencies
	Cursor   string             // NextCursor of the previous page; empty: first page
	Limit    int                // 0: DefaultHistoryLimit; capped at MaxHistoryLimit
	Newest   bool               // newest first; the cursor then pages back in time
}

// HistoryPage is one page of history; NextCursor is empty on the last page.
type HistoryPage struct {
	Entries    []*walletV1.BalanceHistory
	NextCursor string
}

func (s *service) GetBalanceHistory(ctx context.Context, userId string, walletId string, q HistoryQuery) (HistoryPage, error) {
	f, err := historyFilter(q)
	if err != nil {
		return HistoryPage{}, err
	}
	if err := s.checkOwner(ctx, userId, walletId); err != nil {
		return HistoryPage{}, err
	}
	return s.history(ctx, walletId, f)
}

func (s *service) GetAnyBalanceHistory(ctx context.Context, walletId string, q HistoryQuery) (HistoryPage, error) {
	f, err := historyFilter(q)
	if err != nil {
		return HistoryPage{}, err
	}
	if !db.IsId(walletId) {
		return HistoryPage{}, t7Error.WalletNotFound
	}
	if _, err := s.db.GetWallet(ctx, walletId); db.IsNotFound(err) {
		return HistoryPage{}, t7Error.WalletNotFound
	} else if err != nil {
		return HistoryPage{}, dbError(err)
	}
	return s.history(ctx, walletId, f)
}

// historyFilter checks q and fills in the defaults.
func historyFilter(q HistoryQuery) (db.HistoryFilter, error) {
	f := db.HistoryFilter{Limit: q.Limit, Desc: q.Newest}
	switch {
	case f.Limit <= 0:
		f.Limit = DefaultHistoryLimit
	case f.Limit > MaxHistoryLimit:
		f.Limit = MaxHistoryLimit
	}
	if q.Cursor != "" {
		after, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || after < 0 {
			return f, t7Error.InvalidBody.WithDetail("invalid cursor")
		}
		f.Cursor = after
	}
	if q.Currency != nil {
		f.Currency = q.Currency.String()
	}
	return f, nil
}

// history fetches one page; the caller has checked f and access to the wallet.
func (s *service) history(ctx context.Context, walletId string, f db.HistoryFilter) (HistoryPage, error) {
	// one extra row tells whether there is a next page
	limit := f.Limit
	f.Limit++
	history, err := s.db.GetWalletBalanceHistory(ctx, walletId, f)
	if err != nil {
		return HistoryPage{}, dbError(err)
	}

	var page HistoryPage
	if len(history) > limit {
		history = history[:limit]
		page.NextCursor = strconv.FormatUint(history[limit-1].Id, 10)
	}
	page.Entries = make([]*walletV1.BalanceHistory, len(history))
	for i, h := range history {
		page.Entries[i] = &walletV1.BalanceHistory{
			Id:            h.Id,
			Direction:     walletV1.Direction(walletV1.Direction_value[h.Direction]),
			Currency:      walletV1.Currency(walletV1.Currency_value[h.Currency]),
			Amount:        h.Amount.String(),
			BalanceBefore: h.BalanceBefore.String(),
			BalanceAfter:  h.BalanceAfter.String(),
			Timestamp:     h.CreatedAt.UnixMilli(),
			Note:          h.Note,
		}
	}
	return page, nil
}
