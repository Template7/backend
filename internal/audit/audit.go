// Package audit records admin actions (and deposits, which only admins make)
// and lists them for admins. Services write entries in the same transaction as
// the change they describe, so an entry exists exactly when the change does.
package audit

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
)

// Actions. TargetId is a user id, except for the wallet actions and request
// rejections (a wallet id).
const (
	UserCreate         = "user.create"
	UserDelete         = "user.delete"
	UserStatus         = "user.status"
	UserActivate       = "user.activate"
	UserActivationCode = "user.activationCode" // a new code was issued
	WalletDeposit      = "wallet.deposit"      // detail.requestId if it approved a request
	WalletWithdraw     = "wallet.withdraw"     // an approved withdraw request (detail.requestId)
	DepositReject      = "deposit.reject"      // target: the request's wallet
	WithdrawReject     = "withdraw.reject"     // target: the request's wallet
)

// SystemActor is the actor of changes no admin made (bootstrap scripts, tests).
const SystemActor = "00000000-0000-0000-0000-000000000000"

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
)

// Entry builds an audit row; detail holds the action's parameters (never
// secrets such as passwords or activation codes).
func Entry(actorId, action, targetId string, detail map[string]any) models.AuditLog {
	raw, err := json.Marshal(detail)
	if err != nil || detail == nil {
		raw = []byte("{}")
	}
	return models.AuditLog{ActorId: actorId, Action: action, TargetId: targetId, Detail: raw}
}

// Filter selects a page of the log; empty fields match anything.
type Filter struct {
	ActorId, TargetId string
	Cursor            string // from the previous page; empty for the newest entries
	Limit             int
}

type Service interface {
	// List returns entries newest first; next is the cursor of the following
	// page, empty on the last.
	List(ctx context.Context, f Filter) (entries []models.AuditLog, next string, err error)
}

type service struct{ db db.Client }

func New(db db.Client) Service { return &service{db: db} }

func (s *service) List(ctx context.Context, f Filter) ([]models.AuditLog, string, error) {
	for _, id := range []string{f.ActorId, f.TargetId} {
		if id != "" && !db.IsId(id) {
			return nil, "", t7Error.InvalidBody.WithDetail("invalid id")
		}
	}
	var before int64
	if f.Cursor != "" {
		n, err := strconv.ParseInt(f.Cursor, 10, 64)
		if err != nil || n <= 0 {
			return nil, "", t7Error.InvalidBody.WithDetail("invalid cursor")
		}
		before = n
	}
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = DefaultListLimit
	case limit > MaxListLimit:
		limit = MaxListLimit
	}

	rows, err := s.db.ListAuditLog(ctx, db.AuditFilter{
		ActorId: f.ActorId, TargetId: f.TargetId, BeforeId: before, Limit: limit + 1,
	})
	if err != nil {
		return nil, "", t7Error.DbOperationFail.WithDetail(err.Error())
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = strconv.FormatInt(rows[limit-1].Id, 10)
	}
	return rows, next, nil
}
