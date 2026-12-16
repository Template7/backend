package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// incrWithWindow increments the counter and, on the first increment, sets its
// expiry in the same atomic step, so a crash or a failed EXPIRE can't leave a
// counter that never expires (a permanent lockout).
var incrWithWindow = redis.NewScript(`
local n = redis.call("INCR", KEYS[1])
if n == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
return n
`)

// decrIfPositive takes back one count without creating a key or going below zero.
var decrIfPositive = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
if n > 0 then
  return redis.call("DECR", KEYS[1])
end
return 0
`)

func (c *client) IncrLoginFailures(ctx context.Context, key string, window time.Duration) (int64, error) {
	return incrWithWindow.Run(ctx, c.core, []string{loginFailuresKey(key)}, window.Milliseconds()).Int64()
}

func (c *client) DecrLoginFailures(ctx context.Context, key string) error {
	return decrIfPositive.Run(ctx, c.core, []string{loginFailuresKey(key)}).Err()
}

func (c *client) ResetLoginFailures(ctx context.Context, key string) error {
	return c.core.Del(ctx, loginFailuresKey(key)).Err()
}

func (c *client) RememberLoginIp(ctx context.Context, key string, ttl time.Duration) error {
	return c.core.Set(ctx, cacheKeyLoginKnownIp+":"+key, 1, ttl).Err()
}

func (c *client) IsKnownLoginIp(ctx context.Context, key string) (bool, error) {
	n, err := c.core.Exists(ctx, cacheKeyLoginKnownIp+":"+key).Result()
	return n > 0, err
}

func (c *client) CountRequest(ctx context.Context, key string, window time.Duration) (int64, error) {
	return incrWithWindow.Run(ctx, c.core, []string{cacheKeyRateLimit + ":" + key}, window.Milliseconds()).Int64()
}

func loginFailuresKey(key string) string {
	return cacheKeyLoginFailures + ":" + key
}
