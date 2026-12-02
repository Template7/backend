package cache

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	cacheKeyUserActivationCode = "activationCode"
	cacheKeyLoginFailures      = "loginFailures"
	cacheKeySession            = "session"
	cacheKeyUserStatus         = "userStatus"
	activationCodeTtl          = 24 * time.Hour
)

// ErrMiss is returned when a key doesn't exist.
var ErrMiss = redis.Nil

// IsMiss reports whether err means the key doesn't exist.
func IsMiss(err error) bool {
	return errors.Is(err, ErrMiss)
}

type Interface interface {
	SetUserActivationCode(ctx context.Context, userId string, code string) error
	// GetUserActivationCode returns ErrMiss when there is no (unexpired) code.
	GetUserActivationCode(ctx context.Context, userId string) (string, error)
	DeleteUserActivationCode(ctx context.Context, userId string) error

	// IncrLoginFailures counts one failed login for key and returns the count in the
	// current window; the window starts with the first failure. Atomic: the counter
	// always gets its expiry.
	IncrLoginFailures(ctx context.Context, key string, window time.Duration) (int64, error)
	// DecrLoginFailures takes back one count (a reserved attempt that didn't fail).
	DecrLoginFailures(ctx context.Context, key string) error
	ResetLoginFailures(ctx context.Context, key string) error

	// Sessions back refresh tokens. A session holds its user and the hash of its
	// current refresh token; it expires if not refreshed within ttl.
	CreateSession(ctx context.Context, sid, userId, refreshHash string, ttl time.Duration) error
	// RotateSession replaces the session's refresh token if oldHash is the current
	// one and returns the user id. ErrSessionNotFound: no such (or an ended)
	// session. ErrRefreshReused: oldHash was already rotated away, so the token was
	// replayed; the session is deleted.
	RotateSession(ctx context.Context, sid, oldHash, newHash string, ttl time.Duration) (userId string, err error)
	SessionExists(ctx context.Context, sid string) (bool, error)
	DeleteSession(ctx context.Context, sid string) error

	// SetUserStatus caches a user's account status for ttl.
	SetUserStatus(ctx context.Context, userId string, status int32, ttl time.Duration) error
	// GetUserStatus returns ErrMiss when nothing is cached.
	GetUserStatus(ctx context.Context, userId string) (int32, error)
	DeleteUserStatus(ctx context.Context, userId string) error

	// Ping checks the connection (readiness).
	Ping(ctx context.Context) error
}
