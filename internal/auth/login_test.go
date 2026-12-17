package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Template7/backend/internal/cache/cachetest"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"gorm.io/gorm"
)

var ctx = context.Background()

const (
	maxPerUser    = 3
	maxPerIp      = 5
	maxPerAccount = 8
)

// newRealService builds the auth service on SQLite with real casbin, and a user
// "alice" / "right-password" with the user role.
func newRealService(t *testing.T) Auth {
	s, _ := newRealServiceWithCache(t)
	return s
}

func newRealServiceWithCore(t *testing.T) (Auth, *gorm.DB) {
	s, _, core := newRealServiceAll(t)
	return s, core
}

// aliceId is the seeded user (ids are UUIDs)
const aliceId = "0190a000-0000-7000-8000-00000000a11c"

func newRealServiceWithCache(t *testing.T) (Auth, *cachetest.Memory) {
	s, mem, _ := newRealServiceAll(t)
	return s, mem
}

func newRealServiceAll(t *testing.T) (Auth, *cachetest.Memory, *gorm.DB) {
	t.Helper()
	client, core := dbtest.New(t)
	mem := cachetest.New()

	cfg := &config.Config{}
	cfg.Auth.RbacModelPath = "../../config/rbac_model.conf"
	cfg.Auth.JwtSecret = testSecret
	cfg.Auth.Google.ClientId = testClientId
	cfg.Auth.Google.AdminEmails = []string{" Owner@Gmail.com ", "boss@example.com"}
	cfg.Auth.Login.MaxFailuresPerUser = maxPerUser
	cfg.Auth.Login.MaxFailuresPerIp = maxPerIp
	cfg.Auth.Login.MaxFailuresPerAccount = maxPerAccount

	s := New(client, core, mem, nil, testGoogle, logger.New("error", "console", "test"), cfg)

	hash, err := HashPassword("right-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Create(&models.User{Id: aliceId, Username: "alice", Password: hash, Status: authV1.AccountStatus_activated}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.AddUserRole(ctx, aliceId, authV1.Role_user); err != nil {
		t.Fatal(err)
	}
	return s, mem, core
}

func wantCode(t *testing.T, err error, want *t7Error.Error) {
	t.Helper()
	got, ok := t7Error.ToT7Error(err)
	if !ok || got.Code != want.Code {
		t.Fatalf("want %s, got %v", want.Message, err)
	}
}

func TestLogin_Success(t *testing.T) {
	s := newRealService(t)
	tk, err := s.Login(ctx, "alice", "right-password", "10.0.0.1")
	if err != nil || tk.AccessToken == "" || tk.RefreshToken == "" || tk.AccessExpiresIn != defaultAccessTokenTtl {
		t.Fatalf("login: %+v, %v", tk, err)
	}
}

func TestLogin_UsernameLockedFromOneIp(t *testing.T) {
	s := newRealService(t)

	for i := 0; i < maxPerUser; i++ {
		_, err := s.Login(ctx, "alice", "wrong", "10.0.0.1")
		wantCode(t, err, t7Error.SignInFail)
	}
	// locked from that IP now, even with the right password
	_, err := s.Login(ctx, "alice", "right-password", "10.0.0.1")
	wantCode(t, err, t7Error.TooManyAttempts)
	// another IP still gets in: one place can't lock the account
	if _, err := s.Login(ctx, "alice", "right-password", "10.0.0.2"); err != nil {
		t.Fatal(err)
	}
}

func TestLogin_AccountLockedFromNewIpsOnly(t *testing.T) {
	s := newRealService(t)
	// alice logs in from her usual IP, which makes it known
	if _, err := s.Login(ctx, "alice", "right-password", "192.168.1.5"); err != nil {
		t.Fatal(err)
	}

	// guesses spread over many IPs, each under its own limits
	for i := 0; i < maxPerAccount; i++ {
		_, err := s.Login(ctx, "alice", "wrong", fmt.Sprintf("203.0.113.%d", i))
		wantCode(t, err, t7Error.SignInFail)
	}
	// a new IP is locked out now, even with the right password
	_, err := s.Login(ctx, "alice", "right-password", "198.51.100.1")
	wantCode(t, err, t7Error.TooManyAttempts)
	// her known IP isn't
	if _, err := s.Login(ctx, "alice", "right-password", "192.168.1.5"); err != nil {
		t.Fatalf("known IP must not be locked out: %v", err)
	}
}

func TestLogin_SuccessResetsUsernameCount(t *testing.T) {
	s := newRealService(t)

	for i := 0; i < maxPerUser-1; i++ {
		_, _ = s.Login(ctx, "alice", "wrong", "10.0.0.1")
	}
	if _, err := s.Login(ctx, "alice", "right-password", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxPerUser-1; i++ {
		_, _ = s.Login(ctx, "alice", "wrong", "10.0.0.1")
	}
	if _, err := s.Login(ctx, "alice", "right-password", "10.0.0.1"); err != nil {
		t.Fatalf("count should have been reset by the earlier success: %v", err)
	}
}

func TestLogin_IpLockedAcrossUsernames(t *testing.T) {
	s := newRealService(t)

	// spraying many usernames from one IP; unknown users count too
	for i := 0; i < maxPerIp; i++ {
		_, err := s.Login(ctx, "nobody-"+string(rune('a'+i)), "x", "10.0.0.9")
		wantCode(t, err, t7Error.SignInFail)
	}
	_, err := s.Login(ctx, "alice", "right-password", "10.0.0.9")
	wantCode(t, err, t7Error.TooManyAttempts)

	// other IPs are not affected
	if _, err := s.Login(ctx, "alice", "right-password", "10.0.0.10"); err != nil {
		t.Fatal(err)
	}
}

func TestSyncRolePolicies(t *testing.T) {
	s := newRealService(t)
	user := authV1.Role_user.String()

	if err := s.SyncRolePolicies(ctx, authV1.Role_user, []Rule{
		{Path: "/api/v1/a", Method: "GET"},
		{Path: "/api/v1/items/:id", Method: "POST"},
	}); err != nil {
		t.Fatal(err)
	}
	if !s.CheckPermission(ctx, user, "/api/v1/a", "GET") || !s.CheckPermission(ctx, user, "/api/v1/items/42", "POST") {
		t.Fatal("synced rules must be allowed")
	}

	// second sync: /a removed, /b added, unchanged rule kept; running it twice is harmless
	for i := 0; i < 2; i++ {
		if err := s.SyncRolePolicies(ctx, authV1.Role_user, []Rule{
			{Path: "/api/v1/items/:id", Method: "POST"},
			{Path: "/api/v1/b", Method: "GET"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if s.CheckPermission(ctx, user, "/api/v1/a", "GET") {
		t.Fatal("stale rule must be removed")
	}
	if !s.CheckPermission(ctx, user, "/api/v1/b", "GET") || !s.CheckPermission(ctx, user, "/api/v1/items/42", "POST") {
		t.Fatal("current rules must be allowed")
	}
	if s.CheckPermission(ctx, user, "/api/v1/items/42", "GET") {
		t.Fatal("method must match")
	}
	if !s.CheckPermission(ctx, authV1.Role_admin.String(), "/anything", "DELETE") {
		t.Fatal("admin passes every check")
	}
}

func TestLogin_ParallelGuessesCantExceedLimit(t *testing.T) {
	cases := []struct {
		name  string
		ip    func(i int) string
		limit int
	}{
		{"one IP", func(int) string { return "10.0.0.1" }, maxPerUser},
		{"many IPs", func(i int) string { return fmt.Sprintf("10.0.1.%d", i) }, maxPerAccount},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newRealService(t)

			// many concurrent wrong guesses: at most limit may reach the password check
			const tries = 20
			var wg sync.WaitGroup
			var mu sync.Mutex
			checked := 0
			for i := 0; i < tries; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, err := s.Login(ctx, "alice", "wrong", tc.ip(i))
					if e, ok := t7Error.ToT7Error(err); ok && e.Code == t7Error.SignInFail.Code {
						mu.Lock()
						checked++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if checked > tc.limit {
				t.Fatalf("%d guesses were checked, limit is %d", checked, tc.limit)
			}
		})
	}
}

func TestLogin_SuccessDoesNotCountAgainstIp(t *testing.T) {
	s, mem := newRealServiceWithCache(t)
	for i := 0; i < maxPerIp+2; i++ {
		if _, err := s.Login(ctx, "alice", "right-password", "10.0.0.1"); err != nil {
			t.Fatalf("login %d: %v", i, err)
		}
	}
	if n := mem.LoginFailures("ip:10.0.0.1"); n != 0 {
		t.Fatalf("ip count = %d after successful logins, want 0", n)
	}
}

func login(t *testing.T, s Auth) (Tokens, *UserTokenClaims) {
	t.Helper()
	tk, err := s.Login(ctx, "alice", "right-password", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := s.ParseToken(ctx, tk.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	return tk, claims
}

func TestRefresh_RotatesTokens(t *testing.T) {
	s := newRealService(t)
	first, _ := login(t, s)

	second, err := s.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Fatal("refresh must return new tokens")
	}
	claims, err := s.ParseToken(ctx, second.AccessToken)
	if err != nil || claims.UserId != aliceId || claims.Role != authV1.Role_user.String() {
		t.Fatalf("refreshed claims = %+v, %v", claims, err)
	}
	if err := s.CheckSession(ctx, claims); err != nil {
		t.Fatalf("session must still be alive: %v", err)
	}
	if _, err := s.Refresh(ctx, second.RefreshToken); err != nil {
		t.Fatalf("the newest refresh token must work: %v", err)
	}
}

func TestRefresh_RetryInGraceGetsSameTokens(t *testing.T) {
	s := newRealService(t)
	first, _ := login(t, s)

	second, err := s.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	// the response was lost (or another tab refreshed): same token again
	retry, err := s.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatalf("retry within grace must succeed: %v", err)
	}
	if retry.RefreshToken != second.RefreshToken {
		t.Fatal("retry must return the same refresh token")
	}
	if _, err := s.Refresh(ctx, second.RefreshToken); err != nil {
		t.Fatalf("the session must still work: %v", err)
	}
}

func TestRefresh_ReplayEndsSession(t *testing.T) {
	s := newRealService(t)
	first, claims := login(t, s)

	second, err := s.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.Refresh(ctx, second.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	// the first token is two rotations old: a copy, not a retry
	_, err = s.Refresh(ctx, first.RefreshToken)
	wantCode(t, err, t7Error.InvalidRefreshToken)
	_, err = s.Refresh(ctx, third.RefreshToken)
	wantCode(t, err, t7Error.InvalidRefreshToken)
	wantCode(t, s.CheckSession(ctx, claims), t7Error.SessionEnded)
}

type failingUsers struct{ db.UserRepo }

func (failingUsers) GetUserById(context.Context, string) (models.User, error) {
	return models.User{}, errors.New("connection reset")
}

func TestRefresh_FailureDoesNotUseUpToken(t *testing.T) {
	s := newRealService(t)
	tk, _ := login(t, s)

	svc := s.(*service)
	realDb := svc.db
	svc.db = failingUsers{realDb}
	_, err := s.Refresh(ctx, tk.RefreshToken)
	wantCode(t, err, t7Error.DbOperationFail)

	svc.db = realDb
	if _, err := s.Refresh(ctx, tk.RefreshToken); err != nil {
		t.Fatalf("token must still work after a failed refresh: %v", err)
	}
}

func TestLogoutAll_KeepsCurrentSession(t *testing.T) {
	s := newRealService(t)
	_, a := login(t, s)
	_, b := login(t, s)
	_, c := login(t, s)

	n, err := s.LogoutAll(ctx, aliceId, a.Sid)
	if err != nil || n != 2 {
		t.Fatalf("ended %d sessions, %v; want 2", n, err)
	}
	if err := s.CheckSession(ctx, a); err != nil {
		t.Fatalf("kept session ended: %v", err)
	}
	wantCode(t, s.CheckSession(ctx, b), t7Error.SessionEnded)
	wantCode(t, s.CheckSession(ctx, c), t7Error.SessionEnded)
}

func TestRefresh_Rejects(t *testing.T) {
	s := newRealService(t)
	tk, _ := login(t, s)
	sid, _, _ := strings.Cut(tk.RefreshToken, ".")
	for _, bad := range []string{"", "no-dot", sid + ".wrong-secret", "unknown-sid.secret"} {
		_, err := s.Refresh(ctx, bad)
		wantCode(t, err, t7Error.InvalidRefreshToken)
	}
}

func TestRefresh_BlockedUserIsRefused(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	tk, _ := login(t, s)
	core.Model(&models.User{}).Where("id = ?", aliceId).Update("status", authV1.AccountStatus_blocked)
	_, err := s.Refresh(ctx, tk.RefreshToken)
	wantCode(t, err, t7Error.InvalidRefreshToken)
}

func TestLogin_BlockedUserIsRefused(t *testing.T) {
	s, core := newRealServiceWithCore(t)
	core.Model(&models.User{}).Where("id = ?", aliceId).Update("status", authV1.AccountStatus_blocked)
	_, err := s.Login(ctx, "alice", "right-password", "10.0.0.1")
	wantCode(t, err, t7Error.BlockedAccount)
	// a wrong password still gets the usual answer, so the status isn't revealed
	_, err = s.Login(ctx, "alice", "wrong-password", "10.0.0.1")
	wantCode(t, err, t7Error.SignInFail)
}

func TestLogout_EndsSession(t *testing.T) {
	s := newRealService(t)
	tk, claims := login(t, s)
	if err := s.Logout(ctx, claims); err != nil {
		t.Fatal(err)
	}
	// the access token itself still verifies (no lookup) until it expires...
	if _, err := s.ParseToken(ctx, tk.AccessToken); err != nil {
		t.Fatalf("access token signature check must still pass: %v", err)
	}
	// ...but its session is gone: sensitive routes and refresh refuse it
	wantCode(t, s.CheckSession(ctx, claims), t7Error.SessionEnded)
	_, err := s.Refresh(ctx, tk.RefreshToken)
	wantCode(t, err, t7Error.InvalidRefreshToken)
}

func TestLogin_NeedsSessionStore(t *testing.T) {
	s, mem := newRealServiceWithCache(t)
	mem.Down = true
	_, err := s.Login(ctx, "alice", "right-password", "10.0.0.1")
	wantCode(t, err, t7Error.RedisOperationFail)
}

func TestHashPassword_RejectsOverBcryptLimit(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordBytes)); err != nil {
		t.Fatalf("72 bytes must hash: %v", err)
	}
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordBytes+1)); err != ErrPasswordTooLong {
		t.Fatalf("73 bytes: got %v, want ErrPasswordTooLong", err)
	}
}
