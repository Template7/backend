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
	cacheKeyLoginKnownIp       = "loginKnownIp"
	cacheKeySession            = "session"
	cacheKeyUserSessions       = "userSessions"
	cacheKeyRateLimit          = "rate"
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
	// RememberLoginIp records that key (a username and IP) logged in, for ttl.
	RememberLoginIp(ctx context.Context, key string, ttl time.Duration) error
	// IsKnownLoginIp reports whether key logged in within the ttl it was
	// remembered for.
	IsKnownLoginIp(ctx context.Context, key string) (bool, error)

	// CountRequest counts one request for key and returns the count in the
	// current fixed window (starting with the first request).
	CountRequest(ctx context.Context, key string, window time.Duration) (int64, error)

	// Sessions back refresh tokens. A session holds its user and the hash of its
	// current refresh token; it lasts as SessionLimits say. Each user has an
	// index of their sessions, for logging out everywhere; creating a session
	// also drops ended ones from it.
	CreateSession(ctx context.Context, sid, userId, refreshHash string, lim SessionLimits) error
	// GetSessionUser returns ErrSessionNotFound for an ended session.
	GetSessionUser(ctx context.Context, sid string) (userId string, err error)
	// RotateSession replaces the refresh token hash oldHash with newHash and
	// returns how long the session (so newHash) stays valid.
	// RetriedInGrace: oldHash was replaced by newHash less than grace ago (a retry).
	// ErrSessionNotFound: no such session, or it reached SessionLimits.Max.
	// ErrRefreshReused: oldHash is stale, so the token was replayed; the session
	// is deleted.
	RotateSession(ctx context.Context, sid, userId, oldHash, newHash string, lim SessionLimits, grace time.Duration) (RotateResult, time.Duration, error)
	SessionExists(ctx context.Context, sid string) (bool, error)
	DeleteSession(ctx context.Context, sid string) error
	// DeleteUserSessions ends every session of the user except keep (may be
	// empty) and returns how many it ended.
	DeleteUserSessions(ctx context.Context, userId string, keep string) (int, error)

	// SetUserStatus caches a user's account status for ttl.
	SetUserStatus(ctx context.Context, userId string, status int32, ttl time.Duration) error
	// GetUserStatus returns ErrMiss when nothing is cached.
	GetUserStatus(ctx context.Context, userId string) (int32, error)
	DeleteUserStatus(ctx context.Context, userId string) error

	// Ping checks the connection (readiness).
	Ping(ctx context.Context) error
}
