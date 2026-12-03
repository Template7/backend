package wallet

import (
	"context"
	"strconv"
	"time"

	"github.com/Template7/backend/internal/audit"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
)

// MaxPendingRequests is how many requests of one kind a user may have waiting at once.
const MaxPendingRequests = 10

type WalletRequest = models.WalletRequest

// RequestQuery selects one page of one kind of request; empty fields match anything.
type RequestQuery struct {
	Kind   string // models.RequestDeposit or models.RequestWithdraw
	UserId string
	Status string // pending, approved, rejected or cancelled
	Cursor string // NextCursor of the previous page; empty: newest
	Limit  int    // 0: DefaultHistoryLimit; capped at MaxHistoryLimit
}

type RequestPage struct {
	Requests   []WalletRequest
	NextCursor string
}

func checkKind(kind string) error {
	if kind != models.RequestDeposit && kind != models.RequestWithdraw {
		return t7Error.InvalidBody.WithDetail("invalid request kind")
	}
	return nil
}

func (s *service) Request(ctx context.Context, kind string, req MoneyRequest) (WalletRequest, error) {
	if err := checkKind(kind); err != nil {
		return WalletRequest{}, err
	}
	m, err := newMoney(req.Currency, req.Amount)
	if err != nil {
		return WalletRequest{}, err
	}
	if err := s.checkOwner(ctx, req.UserId, req.WalletId); err != nil {
		return WalletRequest{}, err
	}
	if kind == models.RequestWithdraw {
		// a quick check to refuse what can't be paid now; the balance may still
		// change before approval, which checks it again
		bls, err := s.db.GetWalletBalances(ctx, req.WalletId)
		if err != nil {
			return WalletRequest{}, dbError(err)
		}
		for _, b := range bls {
			if b.Currency == m.Currency && b.Amount.LessThan(m.Amount) {
				return WalletRequest{}, t7Error.InsufficientBalance
			}
		}
	}
	// a burst of parallel requests can pass this by a few; the limit only stops
	// the admin's queue from filling up
	n, err := s.db.CountPendingWalletRequests(ctx, req.UserId, kind)
	if err != nil {
		return WalletRequest{}, dbError(err)
	}
	if n >= MaxPendingRequests {
		return WalletRequest{}, t7Error.TooManyPendingRequests
	}

	now := time.Now().UTC()
	r := WalletRequest{
		Id: s.ids.Next(), Kind: kind, UserId: req.UserId, WalletId: req.WalletId,
		Currency: m.Currency, Amount: m.Amount, Note: req.Note,
		Status: models.RequestPending, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.CreateWalletRequest(ctx, r); err != nil {
		return WalletRequest{}, dbError(err)
	}
	return r, nil
}

func (s *service) CancelRequest(ctx context.Context, kind, userId, id string) (WalletRequest, error) {
	return s.finish(ctx, kind, id, func(_ db.Client, r *WalletRequest) error {
		if r.UserId != userId {
			return t7Error.RequestNotFound // someone else's looks missing
		}
		r.Status = models.RequestCancelled
		return nil
	})
}

func (s *service) ApproveRequest(ctx context.Context, kind, adminId, id string) (WalletRequest, error) {
	return s.finish(ctx, kind, id, func(tx db.Client, r *WalletRequest) error {
		m := models.Money{Currency: r.Currency, Amount: r.Amount}
		extra := map[string]any{"requestId": id, "userId": r.UserId}
		var historyId int64
		var err error
		if r.Kind == models.RequestDeposit {
			historyId, err = s.deposit(ctx, tx, adminId, r.WalletId, m, r.Note, extra)
		} else {
			historyId, err = s.withdraw(ctx, tx, adminId, r.WalletId, m, r.Note, extra)
		}
		if err != nil {
			return err
		}
		r.Status, r.ReviewedBy, r.HistoryId = models.RequestApproved, &adminId, &historyId
		return nil
	})
}

func (s *service) RejectRequest(ctx context.Context, kind, adminId, id, reason string) (WalletRequest, error) {
	if len(reason) > models.MaxNoteLen {
		return WalletRequest{}, t7Error.InvalidBody.WithDetail("reason over 255 characters")
	}
	return s.finish(ctx, kind, id, func(tx db.Client, r *WalletRequest) error {
		r.Status, r.ReviewedBy, r.ReviewNote = models.RequestRejected, &adminId, reason
		action := audit.DepositReject
		if r.Kind == models.RequestWithdraw {
			action = audit.WithdrawReject
		}
		return tx.CreateAuditLog(ctx, audit.Entry(adminId, action, r.WalletId, map[string]any{
			"requestId": id, "userId": r.UserId, "currency": r.Currency,
			"amount": r.Amount.String(), "reason": reason,
		}))
	})
}

// finish locks a pending request of the given kind, lets fn decide its outcome
// (and do the work), and stores it, all in one transaction: a request changes
// only once.
func (s *service) finish(ctx context.Context, kind, id string, fn func(tx db.Client, r *WalletRequest) error) (WalletRequest, error) {
	if err := checkKind(kind); err != nil {
		return WalletRequest{}, err
	}
	reqId, err := strconv.ParseInt(id, 10, 64)
	if err != nil || reqId <= 0 {
		return WalletRequest{}, t7Error.RequestNotFound
	}
	var out WalletRequest
	err = s.db.Transaction(ctx, func(tx db.Client) error {
		r, err := tx.LockWalletRequest(ctx, reqId)
		if db.IsNotFound(err) || (err == nil && r.Kind != kind) {
			return t7Error.RequestNotFound
		}
		if err != nil {
			return err
		}
		if r.Status != models.RequestPending {
			return t7Error.RequestNotPending
		}
		if err := fn(tx, &r); err != nil {
			return err
		}
		now := time.Now().UTC()
		r.ReviewedAt, r.UpdatedAt = &now, now
		out = r
		return tx.FinishWalletRequest(ctx, r)
	})
	if err != nil {
		return WalletRequest{}, dbError(err)
	}
	return out, nil
}

func (s *service) ListRequests(ctx context.Context, q RequestQuery) (RequestPage, error) {
	if err := checkKind(q.Kind); err != nil {
		return RequestPage{}, err
	}
	f := db.WalletRequestFilter{Kind: q.Kind, UserId: q.UserId, Status: q.Status, Limit: q.Limit}
	if f.UserId != "" && !db.IsId(f.UserId) {
		return RequestPage{}, t7Error.InvalidBody.WithDetail("invalid userId")
	}
	switch f.Status {
	case "", models.RequestPending, models.RequestApproved, models.RequestRejected, models.RequestCancelled:
	default:
		return RequestPage{}, t7Error.InvalidBody.WithDetail("invalid status")
	}
	if q.Cursor != "" {
		before, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || before <= 0 {
			return RequestPage{}, t7Error.InvalidBody.WithDetail("invalid cursor")
		}
		f.BeforeId = before
	}
	switch {
	case f.Limit <= 0:
		f.Limit = DefaultHistoryLimit
	case f.Limit > MaxHistoryLimit:
		f.Limit = MaxHistoryLimit
	}

	limit := f.Limit
	f.Limit++
	rows, err := s.db.ListWalletRequests(ctx, f)
	if err != nil {
		return RequestPage{}, dbError(err)
	}
	var page RequestPage
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = strconv.FormatInt(rows[limit-1].Id, 10)
	}
	page.Requests = rows
	return page, nil
}
