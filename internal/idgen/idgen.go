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

// Lease claims a free node id in Redis and keeps renewing it until ctx ends.
// If a renewal finds the lease taken (Redis lost it while this instance was cut
// off), onLost is called: the instance should stop, since its ids may collide.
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
			return nil, err
		}
		go keepLease(ctx, core, key, owner, id, onLost)
		return g, nil
	}
	return nil, errors.New("no free snowflake node id (1024 in use)")
}

func keepLease(ctx context.Context, core *redis.Client, key, owner string, id int64, onLost func(int64)) {
	t := time.NewTicker(leaseRenewal)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// release it for the next instance
			c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if v, _ := core.Get(c, key).Result(); v == owner {
				core.Del(c, key)
			}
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
