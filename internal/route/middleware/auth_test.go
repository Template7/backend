package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache/cachetest"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/route/response"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/gin-gonic/gin"
)

// fakeAuth issues tokens that always claim "activated".
type fakeAuth struct {
	auth.Auth
	allow bool
}

func (f fakeAuth) ParseToken(_ context.Context, _ string) (*auth.UserTokenClaims, error) {
	return &auth.UserTokenClaims{UserId: "user-1", Role: authV1.Role_user.String(), Status: int(authV1.AccountStatus_activated)}, nil
}

func (f fakeAuth) CheckPermission(_ context.Context, _, _, _ string) bool {
	return f.allow
}

func (f fakeAuth) GetUserRole(_ context.Context, _ string) (authV1.Role, error) {
	return authV1.Role_user, nil
}

// fakeUsers returns dbStatus as the user's current status; -1 means the user is gone.
type fakeUsers struct {
	user.Service
	dbStatus authV1.AccountStatus
}

func (f fakeUsers) GetStatus(_ context.Context, _ string) (authV1.AccountStatus, error) {
	if f.dbStatus < 0 {
		return 0, t7Error.UserNotfound
	}
	return f.dbStatus, nil
}

func newTestController(dbStatus authV1.AccountStatus) *Controller {
	return New(fakeUsers{dbStatus: dbStatus}, fakeAuth{}, cachetest.New(), &config.Config{}, logger.New("error", "console", "test"))
}

func serve(handlers ...gin.HandlerFunc) (code int, reachedHandler bool) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	handlers = append(handlers, func(c *gin.Context) {
		reachedHandler = true
		c.Status(http.StatusOK)
	})
	r.GET("/x", handlers...)

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, reachedHandler
}

func TestAuthToken_BlockedAccountIsStopped(t *testing.T) {
	// token still says "activated" but the account was blocked afterwards
	code, reached := serve(newTestController(authV1.AccountStatus_blocked).AuthToken)
	if reached {
		t.Fatal("blocked account must not reach the handler")
	}
	if code == http.StatusOK {
		t.Fatalf("want error status, got %d", code)
	}
}

func TestAuthToken_DeletedUserIsStopped(t *testing.T) {
	code, reached := serve(newTestController(-1).AuthToken)
	if reached || code != http.StatusUnauthorized {
		t.Fatalf("deleted user must get 401, code=%d reached=%v", code, reached)
	}
}

func TestAuthToken_ActiveAccountPasses(t *testing.T) {
	code, reached := serve(newTestController(authV1.AccountStatus_activated).AuthToken)
	if !reached || code != http.StatusOK {
		t.Fatalf("active account should pass, code=%d reached=%v", code, reached)
	}
}

func TestAuthToken_UsesCurrentStatusNotTokenClaim(t *testing.T) {
	// token claims "activated", DB says still "initialized": activated-only routes must refuse
	m := newTestController(authV1.AccountStatus_initialized)
	_, reached := serve(m.AuthToken, m.CheckAccountStatusActivated)
	if reached {
		t.Fatal("status from the token claim must not be trusted")
	}
}

func TestRecover_ReturnsJsonErrorForNonErrorPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	m := newTestController(authV1.AccountStatus_activated)
	r := gin.New()
	r.Use(m.RecoverMiddleware)
	r.GET("/panic", func(c *gin.Context) { panic("boom") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", w.Code)
	}
	if w.Body.Len() == 0 {
		t.Fatal("want a JSON error body")
	}
}

func TestRequest_ClientCannotSetRequestId(t *testing.T) {
	gin.SetMode(gin.TestMode)
	m := newTestController(authV1.AccountStatus_activated)
	r := gin.New()
	var got string
	r.GET("/x", m.Request, func(c *gin.Context) { got = response.RequestId(c) })

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set(response.HeaderRequestId, "client-chosen")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if got == "" || got == "client-chosen" {
		t.Fatalf("request id must be server-generated, got %q", got)
	}
	if h := w.Header().Get(response.HeaderRequestId); h != got {
		t.Fatalf("X-Request-Id response header = %q, want %q", h, got)
	}
}

func TestBearerToken(t *testing.T) {
	cases := map[string]string{
		"Bearer abc":   "abc",
		"bearer abc":   "abc",
		"BEARER  abc ": "abc",
		"abc":          "", // the scheme is required
		"":             "",
		"Bearer ":      "",
		"Basic abc":    "",
	}
	for in, want := range cases {
		if got := bearerToken(in); got != want {
			t.Errorf("bearerToken(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuthToken_UsesCurrentRoleNotTokenClaim(t *testing.T) {
	// the token claims "user"; a changed role must win
	gin.SetMode(gin.TestMode)
	m := New(fakeUsers{dbStatus: authV1.AccountStatus_activated}, roleAuth{role: authV1.Role_admin}, cachetest.New(), &config.Config{}, logger.New("error", "console", "test"))
	r := gin.New()
	var role string
	r.GET("/x", m.AuthToken, func(c *gin.Context) { role = c.GetString(Role) })
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer token")
	r.ServeHTTP(httptest.NewRecorder(), req)
	if role != authV1.Role_admin.String() {
		t.Fatalf("role = %q, want admin", role)
	}
}

type roleAuth struct {
	fakeAuth
	role authV1.Role
}

func (f roleAuth) GetUserRole(_ context.Context, _ string) (authV1.Role, error) {
	return f.role, nil
}

func TestPermission_DeniedIs403(t *testing.T) {
	m := New(fakeUsers{dbStatus: authV1.AccountStatus_activated}, fakeAuth{allow: false}, cachetest.New(), &config.Config{}, logger.New("error", "console", "test"))
	code, reached := serve(m.AuthToken, m.Permission)
	if reached || code != http.StatusForbidden {
		t.Fatalf("want 403, code=%d reached=%v", code, reached)
	}
}

func TestCheckAccountStatusActivated_NotActivatedIs403(t *testing.T) {
	m := newTestController(authV1.AccountStatus_initialized)
	code, _ := serve(m.AuthToken, m.CheckAccountStatusActivated)
	if code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", code)
	}
}

func TestBlockedAccountIs403(t *testing.T) {
	code, _ := serve(newTestController(authV1.AccountStatus_blocked).AuthToken)
	if code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", code)
	}
}

type sessionAuth struct {
	fakeAuth
	ended bool
}

func (f sessionAuth) ParseToken(_ context.Context, _ string) (*auth.UserTokenClaims, error) {
	return &auth.UserTokenClaims{UserId: "user-1", Sid: "sid-1"}, nil
}

func (f sessionAuth) CheckSession(_ context.Context, claims *auth.UserTokenClaims) error {
	if f.ended || claims.Sid == "" {
		return t7Error.SessionEnded
	}
	return nil
}

func TestActiveSession(t *testing.T) {
	for _, ended := range []bool{false, true} {
		m := New(fakeUsers{dbStatus: authV1.AccountStatus_activated}, sessionAuth{ended: ended}, cachetest.New(), &config.Config{}, logger.New("error", "console", "test"))
		code, reached := serve(m.AuthToken, m.ActiveSession)
		if ended && (reached || code != http.StatusUnauthorized) {
			t.Fatalf("ended session: code=%d reached=%v, want 401", code, reached)
		}
		if !ended && (!reached || code != http.StatusOK) {
			t.Fatalf("live session: code=%d reached=%v", code, reached)
		}
	}
}

func TestTimeout_CancelsRequestContext(t *testing.T) {
	r := gin.New()
	r.GET("/slow", Timeout(50*time.Millisecond), func(c *gin.Context) {
		select {
		case <-c.Request.Context().Done():
			c.String(http.StatusServiceUnavailable, "cancelled")
		case <-time.After(2 * time.Second):
			c.String(http.StatusOK, "finished")
		}
	})
	r.GET("/unlimited", Timeout(0), func(c *gin.Context) {
		if _, ok := c.Request.Context().Deadline(); ok {
			t.Error("Timeout(0) must not set a deadline")
		}
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d (%s), want the context cancelled", w.Code, w.Body)
	}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/unlimited", nil))
}
