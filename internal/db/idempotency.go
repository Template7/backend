package db

import (
	"context"
	"time"

	"gorm.io/gorm/clause"
)

// IdempotencyKey records a money operation that was carried out, so a retried
// request with the same key is not carried out again. The row is written in the
// operation's transaction, so it exists only if the operation committed.
type IdempotencyKey struct {
	UserId      string    `gorm:"primaryKey;type:varchar(36)"`
	Key         string    `gorm:"primaryKey;column:idem_key;type:varchar(64)"` // "key" is reserved in MySQL
	RequestHash string    `gorm:"type:char(64);not null"`
	CreatedAt   time.Time `gorm:"index;not null"`
}

func (IdempotencyKey) TableName() string {
	return "idempotency_key"
}

// ClaimIdempotencyKey records the key for the user. claimed is false if it was
// already recorded; storedHash is then the hash of the request that used it.
// Inside a transaction a concurrent claim of the same key waits for this one to
// commit or roll back.
func (c *client) ClaimIdempotencyKey(ctx context.Context, userId, key, requestHash string) (claimed bool, storedHash string, err error) {
	row := IdempotencyKey{UserId: userId, Key: key, RequestHash: requestHash, CreatedAt: time.Now()}
	res := c.db(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if res.Error != nil {
		return false, "", res.Error
	}
	if res.RowsAffected == 1 {
		return true, requestHash, nil
	}

	var existing IdempotencyKey
	if err := c.db(ctx).Where("user_id = ? AND idem_key = ?", userId, key).Take(&existing).Error; err != nil {
		return false, "", err
	}
	return false, existing.RequestHash, nil
}

// DeleteIdempotencyKeysBefore removes keys recorded before t (retention).
func (c *client) DeleteIdempotencyKeysBefore(ctx context.Context, t time.Time) (int64, error) {
	res := c.db(ctx).Where("created_at < ?", t).Delete(&IdempotencyKey{})
	return res.RowsAffected, res.Error
}
