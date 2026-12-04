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

// SessionLimits bound a session's life: it ends after Idle without a refresh,
// and Max after login at the latest, however often it is refreshed.
type SessionLimits struct {
	Idle, Max time.Duration
}

// rotateSession: KEYS[1] session; ARGV old hash, new hash, idle ms, now ms,
// grace ms, max ms (only for sessions created before endAt was stored).
// Returns {code, ttl ms}: code 1 rotated, 2 retry within grace, 0 no session
// (or past its maximum age; then deleted), -1 replayed token (session deleted).
// One key, so it is atomic and works on Redis Cluster.
var rotateSession = redis.NewScript(`
local v = redis.call("HMGET", KEYS[1], "current", "prev", "prevUntil", "endAt")
local cur, prev, prevUntil, endAt = v[1], v[2], tonumber(v[3]), tonumber(v[4])
if not cur then
  return {0, 0}
end
local now = tonumber(ARGV[4])
if not endAt then
  endAt = now + tonumber(ARGV[6])
  redis.call("HSET", KEYS[1], "endAt", endAt)
end
local left = endAt - now
if left <= 0 then
  redis.call("DEL", KEYS[1])
  return {0, 0}
end
local ttl = math.min(tonumber(ARGV[3]), left)
if cur == ARGV[1] then
  redis.call("HSET", KEYS[1], "current", ARGV[2], "prev", ARGV[1], "prevUntil", now + tonumber(ARGV[5]))
  redis.call("PEXPIRE", KEYS[1], ttl)
  return {1, ttl}
end
if prev == ARGV[1] and cur == ARGV[2] and prevUntil and now <= prevUntil then
  return {2, redis.call("PTTL", KEYS[1])}
end
redis.call("DEL", KEYS[1])
return {-1, 0}
`)

func (c *client) CreateSession(ctx context.Context, sid, userId, refreshHash string, lim SessionLimits) error {
	key, index := sessionKey(sid), userSessionsKey(userId)
	endAt := time.Now().Add(lim.Max).UnixMilli()
	ttl := min(lim.Idle, lim.Max)
	_, err := c.core.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.HSet(ctx, key, "userId", userId, "current", refreshHash, "endAt", endAt)
		p.PExpire(ctx, key, ttl)
		p.SAdd(ctx, index, sid)
		p.PExpire(ctx, index, lim.Max)
		return nil
	})
	if err != nil {
		return err
	}
	c.pruneUserSessions(ctx, userId)
	return nil
}

// pruneUserSessions drops ended sessions from the user's index, so it doesn't
// grow for users who keep logging in. Best effort: errors only leave stale ids.
func (c *client) pruneUserSessions(ctx context.Context, userId string) {
	index := userSessionsKey(userId)
	sids, err := c.core.SMembers(ctx, index).Result()
	if err != nil || len(sids) == 0 {
		return
	}
	exists := make([]*redis.IntCmd, len(sids))
	_, _ = c.core.Pipelined(ctx, func(p redis.Pipeliner) error {
		for i, sid := range sids {
			exists[i] = p.Exists(ctx, sessionKey(sid)) // one key per command: Cluster safe
		}
		return nil
	})
	var ended []interface{}
	for i, cmd := range exists {
		if n, err := cmd.Result(); err == nil && n == 0 {
			ended = append(ended, sids[i])
		}
	}
	if len(ended) > 0 {
		c.core.SRem(ctx, index, ended...)
	}
}

func (c *client) GetSessionUser(ctx context.Context, sid string) (string, error) {
	userId, err := c.core.HGet(ctx, sessionKey(sid), "userId").Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrSessionNotFound
	}
	return userId, err
}

func (c *client) RotateSession(ctx context.Context, sid, userId, oldHash, newHash string, lim SessionLimits, grace time.Duration) (RotateResult, time.Duration, error) {
	res, err := rotateSession.Run(ctx, c.core, []string{sessionKey(sid)},
		oldHash, newHash, lim.Idle.Milliseconds(), time.Now().UnixMilli(), grace.Milliseconds(), lim.Max.Milliseconds()).Int64Slice()
	if err != nil {
		return 0, 0, err
	}
	if len(res) != 2 {
		return 0, 0, fmt.Errorf("rotate session: unexpected reply %v", res)
	}
	ttl := time.Duration(res[1]) * time.Millisecond
	switch res[0] {
	case 1:
		return Rotated, ttl, nil
	case 2:
		return RetriedInGrace, ttl, nil
	case -1:
		return 0, 0, ErrRefreshReused
	default:
		return 0, 0, ErrSessionNotFound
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
