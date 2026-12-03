// Package dashboard gives the admin an overview: users, money held, pending
// deposit and withdraw requests, and daily activity. Days are UTC.
package dashboard

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

const (
	DefaultDays = 7
	MaxDays     = 90
	dayLayout   = "2006-01-02"
)

// Summary is the current state (admins aren't counted as users).
type Summary struct {
	Users            Users
	Balances         []models.CurrencyTotal // Count: wallets holding the currency
	PendingDeposits  []models.CurrencyTotal // Count: requests waiting
	PendingWithdraws []models.CurrencyTotal
	Today            Day // activity so far today
}

type Users struct {
	Total, Initialized, Activated, Blocked int64
}

// Day is one UTC day of activity.
type Day struct {
	Date      string // YYYY-MM-DD
	NewUsers  int64
	Deposits  []models.CurrencyTotal
	Withdraws []models.CurrencyTotal
	Transfers []models.CurrencyTotal
}

type Service interface {
	Summary(ctx context.Context) (Summary, error)
	// Activity returns the last days UTC days, oldest first, today included
	// (so far). Days without activity are included with zeros.
	Activity(ctx context.Context, days int) ([]Day, error)
}

type service struct {
	db  db.Client
	now func() time.Time
}

func New(db db.Client) Service { return &service{db: db, now: time.Now} }

func (s *service) Summary(ctx context.Context) (Summary, error) {
	var out Summary
	byStatus, err := s.db.CountUsersByStatus(ctx)
	if err != nil {
		return out, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	out.Users = Users{
		Initialized: byStatus[authV1.AccountStatus_initialized],
		Activated:   byStatus[authV1.AccountStatus_activated],
		Blocked:     byStatus[authV1.AccountStatus_blocked],
	}
	for _, n := range byStatus {
		out.Users.Total += n
	}
	if out.Balances, err = s.db.SumBalances(ctx); err != nil {
		return out, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	if out.PendingDeposits, err = s.db.SumPendingWalletRequests(ctx, models.RequestDeposit); err != nil {
		return out, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	if out.PendingWithdraws, err = s.db.SumPendingWalletRequests(ctx, models.RequestWithdraw); err != nil {
		return out, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	days, err := s.Activity(ctx, 1)
	if err != nil {
		return out, err
	}
	out.Today = days[0]
	return out, nil
}

func (s *service) Activity(ctx context.Context, days int) ([]Day, error) {
	switch {
	case days <= 0:
		days = DefaultDays
	case days > MaxDays:
		return nil, t7Error.InvalidBody.WithDetail("days must be 1-90")
	}
	now := s.now().UTC()
	from := time.Date(now.Year(), now.Month(), now.Day()-days+1, 0, 0, 0, 0, time.UTC)
	to := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)

	flows, err := s.db.DailyFlows(ctx, from, to)
	if err != nil {
		return nil, t7Error.DbOperationFail.WithDetail(err.Error())
	}
	newUsers, err := s.db.DailyNewUsers(ctx, from, to)
	if err != nil {
		return nil, t7Error.DbOperationFail.WithDetail(err.Error())
	}

	out := make([]Day, days)
	index := make(map[string]*Day, days)
	for i := range out {
		out[i] = Day{
			Date:      from.AddDate(0, 0, i).Format(dayLayout),
			Deposits:  []models.CurrencyTotal{},
			Withdraws: []models.CurrencyTotal{},
			Transfers: []models.CurrencyTotal{},
		}
		index[out[i].Date] = &out[i]
	}
	for _, n := range newUsers {
		if d := index[n.Day]; d != nil {
			d.NewUsers = n.Count
		}
	}
	for _, f := range flows {
		d := index[f.Day]
		if d == nil {
			continue
		}
		t := models.CurrencyTotal{Currency: f.Currency, Count: f.Count, Amount: f.Amount}
		switch f.Kind {
		case "deposit":
			d.Deposits = append(d.Deposits, t)
		case "withdraw":
			d.Withdraws = append(d.Withdraws, t)
		case "transfer":
			d.Transfers = append(d.Transfers, t)
		}
	}
	return out, nil
}
