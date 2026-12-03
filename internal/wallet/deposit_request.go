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

// MaxPendingDeposits is how many requests one user may have waiting at once.
const MaxPendingDeposits = 10

type DepositRequest = models.DepositRequest

// DepositRequestQuery selects one page of requests; empty fields match anything.
type DepositRequestQuery struct {
	UserId string
	Status string // pending, approved, rejected or cancelled
	Cursor string // NextCursor of the previous page; empty: newest
	Limit  int    // 0: DefaultHistoryLimit; capped at MaxHistoryLimit
}

type DepositRequestPage struct {
	Requests   []DepositRequest
	NextCursor string
}

func (s *service) RequestDeposit(ctx context.Context, req MoneyRequest) (DepositRequest, error) {
	m, err := newMoney(req.Currency, req.Amount)
	if err != nil {
		return DepositRequest{}, err
	}
	if err := s.checkOwner(ctx, req.UserId, req.WalletId); err != nil {
		return DepositRequest{}, err
	}
	// a burst of parallel requests can pass this by a few; the limit only stops
	// the admin's queue from filling up
	n, err := s.db.CountPendingDepositRequests(ctx, req.UserId)
	if err != nil {
		return DepositRequest{}, dbError(err)
	}
	if n >= MaxPendingDeposits {
		return DepositRequest{}, t7Error.TooManyPendingDeposits
	}

	now := time.Now().UTC()
	r := DepositRequest{
		Id: s.ids.Next(), UserId: req.UserId, WalletId: req.WalletId,
		Currency: m.Currency, Amount: m.Amount, Note: req.Note,
		Status: models.DepositPending, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.db.CreateDepositRequest(ctx, r); err != nil {
		return DepositRequest{}, dbError(err)
	}
	return r, nil
}

func (s *service) CancelDepositRequest(ctx context.Context, userId string, id string) (DepositRequest, error) {
	return s.finish(ctx, id, func(_ db.Client, r *DepositRequest) error {
		if r.UserId != userId {
			return t7Error.DepositRequestNotFound // someone else's looks missing
		}
		r.Status = models.DepositCancelled
		return nil
	})
}

func (s *service) ApproveDepositRequest(ctx context.Context, adminId string, id string) (DepositRequest, error) {
	return s.finish(ctx, id, func(tx db.Client, r *DepositRequest) error {
		m := models.Money{Currency: r.Currency, Amount: r.Amount}
		historyId, err := s.deposit(ctx, tx, adminId, r.WalletId, m, r.Note,
			map[string]any{"depositRequestId": id, "userId": r.UserId})
		if err != nil {
			return err
		}
		r.Status, r.ReviewedBy, r.DepositHistoryId = models.DepositApproved, &adminId, &historyId
		return nil
	})
}

func (s *service) RejectDepositRequest(ctx context.Context, adminId string, id string, reason string) (DepositRequest, error) {
	if len(reason) > models.MaxNoteLen {
		return DepositRequest{}, t7Error.InvalidBody.WithDetail("reason over 255 characters")
	}
	return s.finish(ctx, id, func(tx db.Client, r *DepositRequest) error {
		r.Status, r.ReviewedBy, r.ReviewNote = models.DepositRejected, &adminId, reason
		return tx.CreateAuditLog(ctx, audit.Entry(adminId, audit.DepositReject, r.WalletId, map[string]any{
			"depositRequestId": id, "userId": r.UserId, "currency": r.Currency,
			"amount": r.Amount.String(), "reason": reason,
		}))
	})
}

// finish locks a pending request, lets fn decide its outcome (and do the
// work), and stores it, all in one transaction: a request changes only once.
func (s *service) finish(ctx context.Context, id string, fn func(tx db.Client, r *DepositRequest) error) (DepositRequest, error) {
	reqId, err := strconv.ParseInt(id, 10, 64)
	if err != nil || reqId <= 0 {
		return DepositRequest{}, t7Error.DepositRequestNotFound
	}
	var out DepositRequest
	err = s.db.Transaction(ctx, func(tx db.Client) error {
		r, err := tx.LockDepositRequest(ctx, reqId)
		if db.IsNotFound(err) {
			return t7Error.DepositRequestNotFound
		}
		if err != nil {
			return err
		}
		if r.Status != models.DepositPending {
			return t7Error.DepositRequestNotPending
		}
		if err := fn(tx, &r); err != nil {
			return err
		}
		now := time.Now().UTC()
		r.ReviewedAt, r.UpdatedAt = &now, now
		out = r
		return tx.FinishDepositRequest(ctx, r)
	})
	if err != nil {
		return DepositRequest{}, dbError(err)
	}
	return out, nil
}

func (s *service) ListDepositRequests(ctx context.Context, q DepositRequestQuery) (DepositRequestPage, error) {
	f := db.DepositRequestFilter{UserId: q.UserId, Status: q.Status, Limit: q.Limit}
	if f.UserId != "" && !db.IsId(f.UserId) {
		return DepositRequestPage{}, t7Error.InvalidBody.WithDetail("invalid userId")
	}
	switch f.Status {
	case "", models.DepositPending, models.DepositApproved, models.DepositRejected, models.DepositCancelled:
	default:
		return DepositRequestPage{}, t7Error.InvalidBody.WithDetail("invalid status")
	}
	if q.Cursor != "" {
		before, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || before <= 0 {
			return DepositRequestPage{}, t7Error.InvalidBody.WithDetail("invalid cursor")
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
	rows, err := s.db.ListDepositRequests(ctx, f)
	if err != nil {
		return DepositRequestPage{}, dbError(err)
	}
	var page DepositRequestPage
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = strconv.FormatInt(rows[limit-1].Id, 10)
	}
	page.Requests = rows
	return page, nil
}
