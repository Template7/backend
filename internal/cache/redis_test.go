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

// hour: sessions idle out after an hour, ending a day after login at the latest
var hour = SessionLimits{Idle: time.Hour, Max: 24 * time.Hour}

func rotate(c Interface, sid, userId, oldHash, newHash string, grace time.Duration) (RotateResult, error) {
	res, _, err := c.RotateSession(ctx, sid, userId, oldHash, newHash, hour, grace)
	return res, err
}

func TestSessionMaxAge(t *testing.T) {
	c, core := newClient(t)
	lim := SessionLimits{Idle: time.Hour, Max: 2 * time.Second}
	if err := c.CreateSession(ctx, "s1", "u1", "h1", lim); err != nil {
		t.Fatal(err)
	}
	// the refresh token can't outlive the session's maximum age
	_, ttl, err := c.RotateSession(ctx, "s1", "u1", "h1", "h2", lim, time.Minute)
	if err != nil || ttl <= 0 || ttl > 2*time.Second {
		t.Fatalf("ttl = %v, %v; want at most 2s", ttl, err)
	}
	// past the maximum age the session ends, though it was refreshed
	core.HSet(ctx, sessionKey("s1"), "endAt", time.Now().Add(-time.Second).UnixMilli())
	if _, _, err := c.RotateSession(ctx, "s1", "u1", "h2", "h3", lim, time.Minute); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("rotate past max age: %v, want ErrSessionNotFound", err)
	}
	if ok, _ := c.SessionExists(ctx, "s1"); ok {
		t.Fatal("session past its max age must be deleted")
	}
}

func TestSessionWithoutEndAtGetsOne(t *testing.T) {
	c, core := newClient(t)
	// a session created before endAt was stored
	core.HSet(ctx, sessionKey("old"), "userId", "u1", "current", "h1")
	core.Expire(ctx, sessionKey("old"), time.Hour)
	if _, err := rotate(c, "old", "u1", "h1", "h2", time.Minute); err != nil {
		t.Fatal(err)
	}
	if core.HGet(ctx, sessionKey("old"), "endAt").Val() == "" {
		t.Fatal("rotation must give an old session its end time")
	}
}

func TestCreateSessionPrunesIndex(t *testing.T) {
	c, core := newClient(t)
	_ = c.CreateSession(ctx, "a", "u1", "h", hour)
	_ = c.CreateSession(ctx, "b", "u1", "h", hour)
	core.Del(ctx, sessionKey("a")) // expired
	_ = c.CreateSession(ctx, "c", "u1", "h", hour)
	got := core.SMembers(ctx, userSessionsKey("u1")).Val()
	if len(got) != 2 {
		t.Fatalf("index = %v, want [b c]", got)
	}
}

func TestSessionRotation(t *testing.T) {
	c, _ := newClient(t)
	if err := c.CreateSession(ctx, "s1", "u1", "h1", hour); err != nil {
		t.Fatal(err)
	}
	if u, err := c.GetSessionUser(ctx, "s1"); err != nil || u != "u1" {
		t.Fatalf("user = %q, %v", u, err)
	}

	res, err := rotate(c, "s1", "u1", "h1", "h2", time.Minute)
	if err != nil || res != Rotated {
		t.Fatalf("rotate = %v, %v", res, err)
	}
	// a retry of the same rotation within the grace window
	res, err = rotate(c, "s1", "u1", "h1", "h2", time.Minute)
	if err != nil || res != RetriedInGrace {
		t.Fatalf("retry = %v, %v", res, err)
	}
	if _, err := rotate(c, "s1", "u1", "h2", "h3", time.Minute); err != nil {
		t.Fatal(err)
	}
	// h1 is two rotations old now: replay, the session ends
	if _, err := rotate(c, "s1", "u1", "h1", "h2", time.Minute); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("replay: %v, want ErrRefreshReused", err)
	}
	if ok, _ := c.SessionExists(ctx, "s1"); ok {
		t.Fatal("session must be deleted after a replay")
	}
	if _, err := rotate(c, "s1", "u1", "h3", "h4", time.Minute); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("ended session: %v, want ErrSessionNotFound", err)
	}
	if _, err := c.GetSessionUser(ctx, "s1"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("ended session user: %v", err)
	}
}

func TestSessionGraceExpires(t *testing.T) {
	c, _ := newClient(t)
	_ = c.CreateSession(ctx, "s1", "u1", "h1", hour)
	if _, err := rotate(c, "s1", "u1", "h1", "h2", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := rotate(c, "s1", "u1", "h1", "h2", time.Millisecond); !errors.Is(err, ErrRefreshReused) {
		t.Fatalf("retry after grace: %v, want ErrRefreshReused", err)
	}
}

func TestDeleteUserSessions(t *testing.T) {
	c, _ := newClient(t)
	for _, sid := range []string{"a", "b", "c"} {
		_ = c.CreateSession(ctx, sid, "u1", "h", hour)
	}
	_ = c.CreateSession(ctx, "other", "u2", "h", hour)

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
