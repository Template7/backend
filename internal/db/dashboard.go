package db

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/models"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

// notAdmin leaves out accounts with the admin role (casbin grouping rules).
const notAdmin = `NOT EXISTS (SELECT 1 FROM casbin_rule r WHERE r.ptype = 'g' AND r.v0 = u.id::text AND r.v1 = 'admin')`

// utcDay is the UTC date of created_at as YYYY-MM-DD.
const utcDay = `to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')`

func (c *client) CountUsersByStatus(ctx context.Context) (map[authV1.AccountStatus]int64, error) {
	var rows []struct {
		Status authV1.AccountStatus
		N      int64
	}
	err := c.db(ctx).Raw(`SELECT status, count(*) AS n FROM "user" u WHERE ` + notAdmin + ` GROUP BY status`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[authV1.AccountStatus]int64, len(rows))
	for _, r := range rows {
		out[r.Status] = r.N
	}
	return out, nil
}

func (c *client) SumBalances(ctx context.Context) (rows []models.CurrencyTotal, err error) {
	err = c.db(ctx).Raw(`SELECT currency, count(*) FILTER (WHERE amount > 0) AS count, sum(amount) AS amount
		FROM balance GROUP BY currency ORDER BY currency`).Scan(&rows).Error
	return
}

func (c *client) SumPendingWalletRequests(ctx context.Context, kind string) (rows []models.CurrencyTotal, err error) {
	err = c.db(ctx).Raw(`SELECT currency, count(*) AS count, sum(amount) AS amount
		FROM wallet_request WHERE kind = ? AND status = ? GROUP BY currency ORDER BY currency`, kind, models.RequestPending).Scan(&rows).Error
	return
}

func (c *client) DailyFlows(ctx context.Context, from, to time.Time) (rows []models.DailyFlow, err error) {
	err = c.db(ctx).Raw(`SELECT day, kind, currency, count(*) AS count, sum(amount) AS amount FROM (
			SELECT `+utcDay+` AS day, 'deposit' AS kind, currency, amount FROM deposit_history WHERE created_at >= @from AND created_at < @to
			UNION ALL
			SELECT `+utcDay+`, 'withdraw', currency, amount FROM withdraw_history WHERE created_at >= @from AND created_at < @to
			UNION ALL
			SELECT `+utcDay+`, 'transfer', currency, amount FROM transfer_history WHERE created_at >= @from AND created_at < @to
		) f GROUP BY day, kind, currency ORDER BY day, kind, currency`,
		map[string]any{"from": from, "to": to}).Scan(&rows).Error
	return
}

func (c *client) DailyNewUsers(ctx context.Context, from, to time.Time) (rows []models.DailyCount, err error) {
	err = c.db(ctx).Raw(`SELECT `+utcDay+` AS day, count(*) AS count FROM "user" u
		WHERE created_at >= ? AND created_at < ? AND `+notAdmin+` GROUP BY day ORDER BY day`, from, to).Scan(&rows).Error
	return
}
