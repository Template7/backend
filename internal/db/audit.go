package db

import (
	"context"

	"github.com/Template7/backend/internal/models"
)

func (c *client) CreateAuditLog(ctx context.Context, data models.AuditLog) error {
	if len(data.Detail) == 0 {
		data.Detail = []byte("{}")
	}
	return c.db(ctx).Create(&data).Error
}

func (c *client) ListAuditLog(ctx context.Context, f AuditFilter) (rows []models.AuditLog, err error) {
	q := c.db(ctx).Order("id DESC").Limit(f.Limit)
	if f.BeforeId > 0 {
		q = q.Where("id < ?", f.BeforeId)
	}
	if f.ActorId != "" {
		q = q.Where("actor_id = ?", f.ActorId)
	}
	if f.TargetId != "" {
		q = q.Where("target_id = ?", f.TargetId)
	}
	err = q.Find(&rows).Error
	return
}

func (c *client) HasUserWithRole(ctx context.Context, role string) (bool, error) {
	// roles are casbin grouping rules: ptype 'g', v0 the user id, v1 the role name
	var n int64
	err := c.db(ctx).Table("casbin_rule").Where("ptype = 'g' AND v1 = ?", role).Count(&n).Error
	return n > 0, err
}

func (c *client) GetUserWithRole(ctx context.Context, role string) (data models.User, err error) {
	ids := c.db(ctx).Table("casbin_rule").Select("v0").Where("ptype = 'g' AND v1 = ?", role)
	err = c.db(ctx).Where("id::text IN (?)", ids).Order("id").Take(&data).Error
	return
}
