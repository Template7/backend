package db

import (
	"context"

	"github.com/Template7/backend/internal/models"
	"gorm.io/gorm/clause"
)

func (c *client) CreateWalletRequest(ctx context.Context, data models.WalletRequest) error {
	return c.db(ctx).Create(&data).Error
}

func (c *client) LockWalletRequest(ctx context.Context, id int64) (data models.WalletRequest, err error) {
	err = c.db(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&data).Error
	return
}

func (c *client) FinishWalletRequest(ctx context.Context, data models.WalletRequest) error {
	return checkFound(c.db(ctx).Model(&models.WalletRequest{}).
		Where("id = ? AND status = ?", data.Id, models.RequestPending).
		Updates(map[string]interface{}{
			"status":      data.Status,
			"reviewed_by": data.ReviewedBy,
			"review_note": data.ReviewNote,
			"reviewed_at": data.ReviewedAt,
			"history_id":  data.HistoryId,
		}))
}

func (c *client) ListWalletRequests(ctx context.Context, f WalletRequestFilter) (rows []models.WalletRequest, err error) {
	q := c.db(ctx).Where("kind = ?", f.Kind).Order("id DESC").Limit(f.Limit)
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

func (c *client) CountPendingWalletRequests(ctx context.Context, userId, kind string) (n int64, err error) {
	err = c.db(ctx).Model(&models.WalletRequest{}).
		Where("user_id = ? AND kind = ? AND status = ?", userId, kind, models.RequestPending).Count(&n).Error
	return
}
