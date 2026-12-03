// Package idgen generates snowflake ids (history rows). Ids are unique only if
// every running instance has its own node id (0-1023), so instances either get
// one from config or lease a free one from Redis.
package idgen

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/bwmarrin/snowflake"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	maxNode       = 1023
	leaseTtl      = time.Minute
	leaseRenewal  = 20 * time.Second
	leaseKeyspace = "idgen:node:"
)

// Generator hands out unique ids.
type Generator struct {
	node   *snowflake.Node
	NodeId int64

	stop context.CancelFunc // ends the lease; nil for a fixed node id
	done chan struct{}      // closed once the lease is released
}

// New uses a fixed node id (tests, or config with one id per replica).
func New(nodeId int64) (*Generator, error) {
	n, err := snowflake.NewNode(nodeId)
	if err != nil {
		return nil, err
	}
	return &Generator{node: n, NodeId: nodeId}, nil
}

// Next returns a new id: time ordered, unique while node ids are.
func (g *Generator) Next() int64 {
	return g.node.Generate().Int64()
}

// renew extends the lease if it is still ours.
var renew = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)

// Close releases a leased node id at once, so the next instance can take it
// without waiting for the lease to expire. Call it on shutdown, after the last
// Next. It does nothing for a fixed node id.
func (g *Generator) Close() {
	if g.stop == nil {
		return
	}
	g.stop()
	<-g.done
}

// Lease claims a free node id in Redis and keeps renewing it until ctx ends or
// Close is called; then it releases it. If a renewal finds the lease taken
// (Redis lost it while this instance was cut off), onLost is called: the
// instance should stop, since its ids may collide.
func Lease(ctx context.Context, core *redis.Client, onLost func(nodeId int64)) (*Generator, error) {
	owner := uuid.NewString()
	for id := int64(0); id <= maxNode; id++ {
		key := leaseKeyspace + strconv.FormatInt(id, 10)
		ok, err := core.SetNX(ctx, key, owner, leaseTtl).Result()
		if err != nil {
			return nil, fmt.Errorf("lease node id: %w", err)
		}
		if !ok {
			continue
		}
		g, err := New(id)
		if err != nil {
			core.Del(ctx, key)
			return nil, err
		}
		leaseCtx, stop := context.WithCancel(ctx)
		g.stop, g.done = stop, make(chan struct{})
		go func() {
			defer close(g.done)
			keepLease(leaseCtx, core, key, owner, id, onLost)
		}()
		return g, nil
	}
	return nil, errors.New("no free snowflake node id (1024 in use)")
}

// release deletes the lease if it is still ours.
var release = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)

func keepLease(ctx context.Context, core *redis.Client, key, owner string, id int64, onLost func(int64)) {
	t := time.NewTicker(leaseRenewal)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// release it for the next instance (only if still ours)
			c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			release.Run(c, core, []string{key}, owner)
			cancel()
			return
		case <-t.C:
			n, err := renew.Run(ctx, core, []string{key}, owner, leaseTtl.Milliseconds()).Int64()
			if err == nil && n == 0 && onLost != nil {
				onLost(id)
				return
			}
			// on a Redis error keep the id: the lease still has up to a minute, and
			// the next renewal retries
		}
	}
}
