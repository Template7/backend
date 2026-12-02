package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrSessionNotFound = errors.New("session not found")
	ErrRefreshReused   = errors.New("refresh token reused")
)

// rotateSession: KEYS[1] session; ARGV old hash, new hash, ttl ms.
// Returns the user id, 0 (no session) or -1 (replayed token, session deleted).
// One key, so it is atomic and works on Redis Cluster.
var rotateSession = redis.NewScript(`
local cur = redis.call("HGET", KEYS[1], "current")
if not cur then
  return 0
end
if cur ~= ARGV[1] then
  redis.call("DEL", KEYS[1])
  return -1
end
redis.call("HSET", KEYS[1], "current", ARGV[2])
redis.call("PEXPIRE", KEYS[1], ARGV[3])
return redis.call("HGET", KEYS[1], "userId")
`)

func (c *client) CreateSession(ctx context.Context, sid, userId, refreshHash string, ttl time.Duration) error {
	key := sessionKey(sid)
	_, err := c.core.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.HSet(ctx, key, "userId", userId, "current", refreshHash)
		p.PExpire(ctx, key, ttl)
		return nil
	})
	return err
}

func (c *client) RotateSession(ctx context.Context, sid, oldHash, newHash string, ttl time.Duration) (string, error) {
	res, err := rotateSession.Run(ctx, c.core, []string{sessionKey(sid)}, oldHash, newHash, ttl.Milliseconds()).Result()
	if err != nil {
		return "", err
	}
	switch v := res.(type) {
	case string:
		return v, nil
	case int64:
		if v == -1 {
			return "", ErrRefreshReused
		}
		return "", ErrSessionNotFound
	default:
		return "", fmt.Errorf("unexpected rotate result %T", res)
	}
}

func (c *client) SessionExists(ctx context.Context, sid string) (bool, error) {
	n, err := c.core.Exists(ctx, sessionKey(sid)).Result()
	return n > 0, err
}

func (c *client) DeleteSession(ctx context.Context, sid string) error {
	return c.core.Del(ctx, sessionKey(sid)).Err()
}

func sessionKey(sid string) string {
	return cacheKeySession + ":" + sid
}

func (c *client) SetUserStatus(ctx context.Context, userId string, status int32, ttl time.Duration) error {
	return c.core.Set(ctx, userStatusKey(userId), status, ttl).Err()
}

func (c *client) GetUserStatus(ctx context.Context, userId string) (int32, error) {
	n, err := c.core.Get(ctx, userStatusKey(userId)).Int()
	return int32(n), err
}

func (c *client) DeleteUserStatus(ctx context.Context, userId string) error {
	return c.core.Del(ctx, userStatusKey(userId)).Err()
}

func userStatusKey(userId string) string {
	return cacheKeyUserStatus + ":" + userId
}

func (c *client) Ping(ctx context.Context) error {
	return c.core.Ping(ctx).Err()
}
