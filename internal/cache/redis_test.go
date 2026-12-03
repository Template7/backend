package cache

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Template7/common/logger"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

var ctx = context.Background()

// newClient runs against T7_TEST_REDIS_ADDR (a real Redis, as in CI) or an
// in-process miniredis. Either way the real client code and Lua scripts run.
func newClient(t *testing.T) (Interface, *redis.Client) {
	t.Helper()
	addr := os.Getenv("T7_TEST_REDIS_ADDR")
	if addr == "" {
		addr = miniredis.RunT(t).Addr()
	}
	core := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() {
		core.FlushDB(ctx)
		_ = core.Close()
	})
	core.FlushDB(ctx)
	return New(core, logger.New("error", "console", "test")), core
}

func TestLoginFailures(t *testing.T) {
	c, core := newClient(t)
	for want := int64(1); want <= 3; want++ {
		n, err := c.IncrLoginFailures(ctx, "user:a", time.Minute)
		if err != nil || n != want {
			t.Fatalf("incr = %d, %v; want %d", n, err, want)
		}
	}
	// the expiry is set atomically with the first increment
	if ttl := core.PTTL(ctx, loginFailuresKey("user:a")).Val(); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("ttl = %v", ttl)
	}
	if err := c.DecrLoginFailures(ctx, "user:a"); err != nil {
		t.Fatal(err)
	}
	if n, _ := core.Get(ctx, loginFailuresKey("user:a")).Int(); n != 2 {
		t.Fatalf("after decr = %d, want 2", n)
	}
	// never below zero, never creates a key
	if err := c.DecrLoginFailures(ctx, "user:none"); err != nil {
		t.Fatal(err)
	}
	if core.Exists(ctx, loginFailuresKey("user:none")).Val() != 0 {
		t.Fatal("decr created a key")
	}
	if err := c.ResetLoginFailures(ctx, "user:a"); err != nil || core.Exists(ctx, loginFailuresKey("user:a")).Val() != 0 {
		t.Fatalf("reset: %v", err)
	}
}

func TestSessionRotation(t *testing.T) {
	c, _ := newClient(t)
	if err := c.CreateSession(ctx, "s1", "u1", "h1", time.Hour); err != nil {
		t.Fatal(err)
	}
	if u, err := c.GetSessionUser(ctx, "s1"); err != nil || u != "u1" {
		t.Fatalf("user = %q, %v", u, err)
	}

	res, err := c.RotateSession(ctx, "s1", "u1", "h1", "h2", time.Hour, time.Minute)
	if err != nil || res != Rotated {
		t.Fatalf("rotate = %v, %v", res, err)
	}
	// a retry of the same rotation within the grace window
	res, err = c.RotateSession(ctx, "s1", "u1", "h1", "h2", time.Hour, time.Minute)
	if err != nil || res != RetriedInGrace {
		t.Fatalf("retry = %v, %v", res, err)
	}
	if _, err := c.RotateSession(ctx, "s1", "u1", "h2", "h3", time.Hour, time.Minute); err != nil {
		t.Fatal(err)
	}
	// h1 is two rotations old now: replay, the session ends
	if _, err := c.RotateSession(ctx, "s1", "u1", "h1", "h2", time.Hour, time.Minute); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("replay: %v, want ErrRefreshReused", err)
	}
	if ok, _ := c.SessionExists(ctx, "s1"); ok {
		t.Fatal("session must be deleted after a replay")
	}
	if _, err := c.RotateSession(ctx, "s1", "u1", "h3", "h4", time.Hour, time.Minute); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("ended session: %v, want ErrSessionNotFound", err)
	}
	if _, err := c.GetSessionUser(ctx, "s1"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("ended session user: %v", err)
	}
}

func TestSessionGraceExpires(t *testing.T) {
	c, _ := newClient(t)
	_ = c.CreateSession(ctx, "s1", "u1", "h1", time.Hour)
	if _, err := c.RotateSession(ctx, "s1", "u1", "h1", "h2", time.Hour, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := c.RotateSession(ctx, "s1", "u1", "h1", "h2", time.Hour, time.Millisecond); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("retry after grace: %v, want ErrRefreshReused", err)
	}
}

func TestDeleteUserSessions(t *testing.T) {
	c, _ := newClient(t)
	for _, sid := range []string{"a", "b", "c"} {
		_ = c.CreateSession(ctx, sid, "u1", "h", time.Hour)
	}
	_ = c.CreateSession(ctx, "other", "u2", "h", time.Hour)

	n, err := c.DeleteUserSessions(ctx, "u1", "b")
	if err != nil || n != 2 {
		t.Fatalf("deleted %d, %v; want 2", n, err)
	}
	for sid, want := range map[string]bool{"a": false, "b": true, "c": false, "other": true} {
		if ok, _ := c.SessionExists(ctx, sid); ok != want {
			t.Errorf("session %s exists = %v, want %v", sid, ok, want)
		}
	}
}

func TestUserStatusAndActivationCode(t *testing.T) {
	c, _ := newClient(t)
	if _, err := c.GetUserStatus(ctx, "u1"); !IsMiss(err) {
		t.Fatalf("missing status: %v", err)
	}
	_ = c.SetUserStatus(ctx, "u1", 2, time.Minute)
	if st, err := c.GetUserStatus(ctx, "u1"); err != nil || st != 2 {
		t.Fatalf("status = %d, %v", st, err)
	}
	_ = c.DeleteUserStatus(ctx, "u1")
	if _, err := c.GetUserStatus(ctx, "u1"); !IsMiss(err) {
		t.Fatalf("deleted status: %v", err)
	}

	if _, err := c.GetUserActivationCode(ctx, "u1"); !IsMiss(err) {
		t.Fatalf("missing code: %v", err)
	}
	_ = c.SetUserActivationCode(ctx, "u1", "code")
	if code, err := c.GetUserActivationCode(ctx, "u1"); err != nil || code != "code" {
		t.Fatalf("code = %q, %v", code, err)
	}
}
