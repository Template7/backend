package idgen

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestLease_GivesEachInstanceItsOwnNode(t *testing.T) {
	core := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	seen := map[int64]bool{}
	for i := 0; i < 5; i++ {
		g, err := Lease(ctx, core, nil)
		if err != nil {
			t.Fatal(err)
		}
		if seen[g.NodeId] {
			t.Fatalf("node %d leased twice", g.NodeId)
		}
		seen[g.NodeId] = true
	}
}

func TestNext_IsIncreasing(t *testing.T) {
	g, err := New(1)
	if err != nil {
		t.Fatal(err)
	}
	prev := g.Next()
	for i := 0; i < 1000; i++ {
		id := g.Next()
		if id <= prev {
			t.Fatalf("id %d after %d", id, prev)
		}
		prev = id
	}
}

func TestClose_ReleasesTheLease(t *testing.T) {
	core := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	ctx := context.Background()
	g, err := Lease(ctx, core, nil)
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
	if n := core.Exists(ctx, "idgen:node:0").Val(); n != 0 {
		t.Fatal("lease must be released on Close")
	}
	// the next instance gets the same node id at once
	next, err := Lease(ctx, core, nil)
	if err != nil || next.NodeId != g.NodeId {
		t.Fatalf("next lease = %v, %v; want node %d", next, err, g.NodeId)
	}
	next.Close()

	fixed, _ := New(5)
	fixed.Close() // no-op for a fixed node id
}
