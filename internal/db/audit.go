package db

import (
	"context"

	"github.com/Template7/backend/internal/models"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
)

// adminLockId is the advisory lock that serialises admin changes (see LockAdminChanges).
const adminLockId = 7_000_002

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

func (c *client) LockAdminChanges(ctx context.Context) error {
	return c.db(ctx).Exec("SELECT pg_advisory_xact_lock(?)", adminLockId).Error
}

// roles are casbin grouping rules: ptype 'g', v0 the user id, v1 the role name.

func (c *client) UserHasRole(ctx context.Context, userId, role string) (bool, error) {
	var n int64
	err := c.db(ctx).Table("casbin_rule").
		Where("ptype = 'g' AND v0 = ? AND v1 = ?", userId, role).Count(&n).Error
	return n > 0, err
}

func (c *client) CountUnblockedUsersWithRole(ctx context.Context, role, exceptUserId string) (n int64, err error) {
	err = c.db(ctx).Table(`"user" u`).
		Joins("JOIN casbin_rule r ON r.ptype = 'g' AND r.v0 = u.id::text AND r.v1 = ?", role).
		Where("u.status <> ? AND u.id::text <> ?", authV1.AccountStatus_blocked, exceptUserId).
		Count(&n).Error
	return
}
