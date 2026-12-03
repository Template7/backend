package db

import (
	"context"

	"github.com/Template7/backend/internal/models"
	"gorm.io/gorm/clause"
)

func (c *client) CreateDepositRequest(ctx context.Context, data models.DepositRequest) error {
	return c.db(ctx).Create(&data).Error
}

func (c *client) LockDepositRequest(ctx context.Context, id int64) (data models.DepositRequest, err error) {
	err = c.db(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&data).Error
	return
}

func (c *client) FinishDepositRequest(ctx context.Context, data models.DepositRequest) error {
	return checkFound(c.db(ctx).Model(&models.DepositRequest{}).
		Where("id = ? AND status = ?", data.Id, models.DepositPending).
		Updates(map[string]interface{}{
			"status":             data.Status,
			"reviewed_by":        data.ReviewedBy,
			"review_note":        data.ReviewNote,
			"reviewed_at":        data.ReviewedAt,
			"deposit_history_id": data.DepositHistoryId,
		}))
}

func (c *client) ListDepositRequests(ctx context.Context, f DepositRequestFilter) (rows []models.DepositRequest, err error) {
	q := c.db(ctx).Order("id DESC").Limit(f.Limit)
	if f.BeforeId > 0 {
		q = q.Where("id < ?", f.BeforeId)
	}
	if f.UserId != "" {
		q = q.Where("user_id = ?", f.UserId)
	}
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	err = q.Find(&rows).Error
	return
}

func (c *client) CountPendingDepositRequests(ctx context.Context, userId string) (n int64, err error) {
	err = c.db(ctx).Model(&models.DepositRequest{}).
		Where("user_id = ? AND status = ?", userId, models.DepositPending).Count(&n).Error
	return
}
