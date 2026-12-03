package cache

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrSessionNotFound = errors.New("session not found")
	ErrRefreshReused   = errors.New("refresh token reused")
)

// RotateResult tells how RotateSession accepted the token.
type RotateResult int

const (
	// Rotated: oldHash was current; newHash is current now.
	Rotated RotateResult = iota + 1
	// RetriedInGrace: oldHash was rotated away within the grace window and
	// newHash is still current, so this is a retry (lost response, concurrent
	// refresh). Nothing changed; hand out the same new token again.
	RetriedInGrace
)

// rotateSession: KEYS[1] session; ARGV old hash, new hash, ttl ms, now ms, grace ms.
// Returns 1 rotated, 2 retry within grace, 0 no session, -1 replayed token
// (session deleted). One key, so it is atomic and works on Redis Cluster.
var rotateSession = redis.NewScript(`
local v = redis.call("HMGET", KEYS[1], "current", "prev", "prevUntil")
local cur, prev, prevUntil = v[1], v[2], v[3]
if not cur then
  return 0
end
if cur == ARGV[1] then
  redis.call("HSET", KEYS[1], "current", ARGV[2], "prev", ARGV[1],
    "prevUntil", tonumber(ARGV[4]) + tonumber(ARGV[5]))
  redis.call("PEXPIRE", KEYS[1], ARGV[3])
  return 1
end
if prev == ARGV[1] and cur == ARGV[2] and prevUntil and tonumber(ARGV[4]) <= tonumber(prevUntil) then
  return 2
end
redis.call("DEL", KEYS[1])
return -1
`)

func (c *client) CreateSession(ctx context.Context, sid, userId, refreshHash string, ttl time.Duration) error {
	key, index := sessionKey(sid), userSessionsKey(userId)
	_, err := c.core.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.HSet(ctx, key, "userId", userId, "current", refreshHash)
		p.PExpire(ctx, key, ttl)
		p.SAdd(ctx, index, sid)
		p.PExpire(ctx, index, ttl)
		return nil
	})
	return err
}

func (c *client) GetSessionUser(ctx context.Context, sid string) (string, error) {
	userId, err := c.core.HGet(ctx, sessionKey(sid), "userId").Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrSessionNotFound
	}
	return userId, err
}

func (c *client) RotateSession(ctx context.Context, sid, userId, oldHash, newHash string, ttl, grace time.Duration) (RotateResult, error) {
	res, err := rotateSession.Run(ctx, c.core, []string{sessionKey(sid)},
		oldHash, newHash, ttl.Milliseconds(), time.Now().UnixMilli(), grace.Milliseconds()).Int64()
	if err != nil {
		return 0, err
	}
	switch res {
	case 1:
		// keep the user's session index alive as long as the session (separate key,
		// so not in the script; losing this only delays the index's expiry)
		c.core.PExpire(ctx, userSessionsKey(userId), ttl)
		return Rotated, nil
	case 2:
		return RetriedInGrace, nil
	case -1:
		return 0, ErrRefreshReused
	default:
		return 0, ErrSessionNotFound
	}
}

func (c *client) SessionExists(ctx context.Context, sid string) (bool, error) {
	n, err := c.core.Exists(ctx, sessionKey(sid)).Result()
	return n > 0, err
}

func (c *client) DeleteSession(ctx context.Context, sid string) error {
	return c.core.Del(ctx, sessionKey(sid)).Err()
}

func (c *client) DeleteUserSessions(ctx context.Context, userId string, keep string) (int, error) {
	index := userSessionsKey(userId)
	sids, err := c.core.SMembers(ctx, index).Result()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, sid := range sids {
		if sid == keep {
			continue
		}
		// one key per call: works on Redis Cluster
		deleted, err := c.core.Del(ctx, sessionKey(sid)).Result()
		if err != nil {
			return n, err
		}
		n += int(deleted)
		c.core.SRem(ctx, index, sid)
	}
	return n, nil
}

func userSessionsKey(userId string) string {
	return cacheKeyUserSessions + ":" + userId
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
