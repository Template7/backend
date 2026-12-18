package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Template7/backend/internal/audit"
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache/cachetest"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/dashboard"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/backend/internal/route/handler"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/backend/internal/wallet"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/gin-gonic/gin"
)

// testApp wires the real router and services on in-memory SQLite, real casbin
// and an in-memory cache.
type testApp struct {
	t      *testing.T
	router http.Handler
	users  user.Service
	cache  *cachetest.Memory
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	gin.SetMode(gin.TestMode)
	log := logger.New("error", "console", "test")

	cfg := &config.Config{Env: "test"}
	cfg.Auth.RbacModelPath = "../config/rbac_model.conf"
	cfg.Auth.JwtSecret = "e2e-secret-0123456789abcdef0123456789"
	cfg.Auth.Google.ClientId = "e2e-client"
	cfg.Auth.Google.AdminEmails = []string{"owner@gmail.com"}

	client, core := dbtest.New(t)
	mem := cachetest.New()
	authSvc := auth.New(client, core, mem, nil, fakeGoogle{}, log, cfg)
	userSvc := user.New(authSvc, client, mem, log)
	ids, _ := idgen.New(0)
	walletSvc := wallet.New(client, ids, log)

	app := NewApp(
		handler.NewAuthController(authSvc),
		handler.NewUserController(userSvc),
		handler.NewWalletController(walletSvc),
		handler.NewHealthController(client, mem),
		handler.NewAuditController(audit.New(client)),
		handler.NewDashboardController(dashboard.New(client)),
		middleware.New(userSvc, authSvc, mem, cfg, log),
		authSvc, client, ids, core, nil, nil, cfg, log) // Close isn't called in tests
	return &testApp{t: t, router: app.SetupRoutes(), users: userSvc, cache: mem}
}

// fakeGoogle takes "<email>.<anything>" as a valid ID token of that Gmail account.
type fakeGoogle struct{}

func (fakeGoogle) Verify(_ context.Context, idToken string) (auth.GoogleIdentity, error) {
	email, _, ok := strings.Cut(idToken, "@gmail.com.")
	if !ok {
		return auth.GoogleIdentity{}, errors.New("bad token")
	}
	return auth.GoogleIdentity{Email: email + "@gmail.com", EmailVerified: true}, nil
}

func (a *testApp) loginAdmin() string {
	a.t.Helper()
	r := a.do(http.MethodPost, "/api/v1/login/google", "", map[string]string{"idToken": "owner@gmail.com." + rand.Text() + ".sig"})
	a.expect(r, http.StatusOK, 3000)
	var d struct{ AccessToken string }
	_ = json.Unmarshal(r.Data, &d)
	return d.AccessToken
}

type resp struct {
	status int
	Code   int             `json:"code"`
	Data   json.RawMessage `json:"data"`
}

func (a *testApp) do(method, path, token string, body interface{}) resp {
	a.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		if !strings.HasPrefix(token, "Bearer ") {
			token = "Bearer " + token
		}
		req.Header.Set("Authorization", token)
	}
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, req)

	var r resp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		a.t.Fatalf("%s %s: body is not JSON: %q", method, path, w.Body.String())
	}
	r.status = w.Code
	return r
}

func (a *testApp) expect(r resp, status int, code int) {
	a.t.Helper()
	if r.status != status || r.Code != code {
		a.t.Fatalf("got %d / code %d (%s), want %d / code %d", r.status, r.Code, r.Data, status, code)
	}
}

func (a *testApp) login(username, password string) string {
	a.t.Helper()
	r := a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": username, "password": password})
	a.expect(r, http.StatusOK, 3000)
	var d struct{ AccessToken string }
	_ = json.Unmarshal(r.Data, &d)
	return d.AccessToken
}

// createUser creates (and optionally activates) a user through the admin API.
func (a *testApp) createUser(adminToken, username string, activate bool) {
	a.t.Helper()
	r := a.do(http.MethodPost, "/admin/v1/users", adminToken, map[string]string{
		"username": username, "password": "pass-" + username, "role": "user",
	})
	a.expect(r, http.StatusOK, 3000)
	var d struct{ UserId, ActivationCode string }
	_ = json.Unmarshal(r.Data, &d)

	if activate {
		r = a.do(http.MethodPost, "/admin/v1/users/"+d.UserId+"/activate", adminToken, map[string]string{"activationCode": d.ActivationCode})
		a.expect(r, http.StatusOK, 3000)
	}
}

func (a *testApp) walletId(token string) string {
	a.t.Helper()
	r := a.do(http.MethodGet, "/api/v1/me/wallets", token, nil)
	a.expect(r, http.StatusOK, 3000)
	var ws []struct{ Id string }
	_ = json.Unmarshal(r.Data, &ws)
	if len(ws) != 1 {
		a.t.Fatalf("wallets = %s", r.Data)
	}
	return ws[0].Id
}

func (a *testApp) usd(token, walletId string) string {
	a.t.Helper()
	r := a.do(http.MethodGet, "/api/v1/wallets/"+walletId, token, nil)
	a.expect(r, http.StatusOK, 3000)
	var w struct {
		Balances []struct{ Currency, Amount string }
	}
	_ = json.Unmarshal(r.Data, &w)
	for _, b := range w.Balances {
		if b.Currency == "usd" {
			return b.Amount
		}
	}
	a.t.Fatalf("no usd balance in %s", r.Data)
	return ""
}

// withdraw asks for a withdrawal as the user and approves it as the admin.
func (a *testApp) withdraw(adminToken, token, walletId string, amount int) {
	a.t.Helper()
	r := a.do(http.MethodPost, "/api/v1/wallets/"+walletId+"/withdraw-requests", token, map[string]interface{}{"currency": "usd", "amount": amount})
	a.expect(r, http.StatusOK, 3000)
	var req struct{ Id string }
	_ = json.Unmarshal(r.Data, &req)
	a.expect(a.do(http.MethodPost, "/admin/v1/withdraw-requests/"+req.Id+"/approve", adminToken, nil), http.StatusOK, 3000)
}

func code(e *t7Error.Error) int { return int(e.Code) }

func TestEndToEnd(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()

	// the admin comes from the create-admin command
	if _, err := a.users.CreateAdmin(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	admin := a.loginAdmin()

	a.createUser(admin, "alice", true)
	a.createUser(admin, "bob", true)
	a.createUser(admin, "carol", false) // never activated

	alice := a.login("alice", "pass-alice")
	bob := a.login("bob", "pass-bob")
	carol := a.login("carol", "pass-carol")
	aliceWallet, bobWallet := a.walletId(alice), a.walletId(bob)

	t.Run("login failures look the same", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "alice", "password": "wrong"}), http.StatusUnauthorized, code(t7Error.SignInFail))
		a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "nobody", "password": "x"}), http.StatusUnauthorized, code(t7Error.SignInFail))
	})

	t.Run("no or bad token is 401", func(t *testing.T) {
		a.expect(a.do(http.MethodGet, "/api/v1/me", "", nil), http.StatusUnauthorized, code(t7Error.InvalidToken))
		a.expect(a.do(http.MethodGet, "/api/v1/me", "garbage", nil), http.StatusUnauthorized, code(t7Error.InvalidToken))
	})

	t.Run("user on admin route is 403", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/admin/v1/users", alice, map[string]string{"username": "x", "password": "y", "role": "user"}), http.StatusForbidden, code(t7Error.Forbidden))
	})

	t.Run("only admins deposit", func(t *testing.T) {
		dep := map[string]interface{}{"currency": "usd", "amount": 1}
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/deposit", alice, dep), http.StatusNotFound, code(t7Error.RouteNotFound))
		a.expect(a.do(http.MethodPost, "/admin/v1/wallets/"+aliceWallet+"/deposit", alice, dep), http.StatusForbidden, code(t7Error.Forbidden))
	})

	t.Run("money flow", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/admin/v1/wallets/"+aliceWallet+"/deposit", admin, map[string]interface{}{"currency": "usd", "amount": 100}), http.StatusOK, 3000)
		a.withdraw(admin, alice, aliceWallet, 30)
		a.expect(a.do(http.MethodPost, "/api/v1/transfer", alice, map[string]interface{}{
			"fromWalletId": aliceWallet, "toWalletId": bobWallet, "currency": "usd", "amount": 50,
		}), http.StatusOK, 3000)

		if got := a.usd(alice, aliceWallet); got != "20" {
			t.Fatalf("alice usd = %s, want 20", got)
		}
		if got := a.usd(bob, bobWallet); got != "50" {
			t.Fatalf("bob usd = %s, want 50", got)
		}

		r := a.do(http.MethodGet, "/api/v1/wallets/"+aliceWallet+"/history", alice, nil)
		a.expect(r, http.StatusOK, 3000)
		var h []struct{ Direction string }
		_ = json.Unmarshal(r.Data, &h)
		if len(h) != 3 {
			t.Fatalf("history = %s", r.Data)
		}
	})

	t.Run("insufficient balance is 400", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/withdraw-requests", alice, map[string]interface{}{"currency": "usd", "amount": 1000}),
			http.StatusBadRequest, code(t7Error.InsufficientBalance))
	})

	t.Run("someone else's wallet is 404", func(t *testing.T) {
		nf := code(t7Error.WalletNotFound)
		a.expect(a.do(http.MethodGet, "/api/v1/wallets/"+bobWallet, alice, nil), http.StatusNotFound, nf)
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+bobWallet+"/withdraw-requests", alice, map[string]interface{}{"currency": "usd", "amount": 1}), http.StatusNotFound, nf)
		a.expect(a.do(http.MethodGet, "/api/v1/wallets/"+bobWallet+"/history", alice, nil), http.StatusNotFound, nf)
		a.expect(a.do(http.MethodPost, "/api/v1/transfer", alice, map[string]interface{}{
			"fromWalletId": bobWallet, "toWalletId": aliceWallet, "currency": "usd", "amount": 1,
		}), http.StatusNotFound, nf)
		if got := a.usd(bob, bobWallet); got != "50" {
			t.Fatalf("bob usd changed to %s", got)
		}
	})

	t.Run("not activated is 403 for money routes", func(t *testing.T) {
		carolWallet := a.walletId(carol) // initialized users may read
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+carolWallet+"/withdraw-requests", carol, map[string]interface{}{"currency": "usd", "amount": 1}),
			http.StatusForbidden, code(t7Error.AccountNotActivated))
	})

	t.Run("no transfers to accounts that aren't activated", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/api/v1/transfer", alice, map[string]interface{}{
			"fromWalletId": aliceWallet, "toWalletId": a.walletId(carol), "currency": "usd", "amount": 1,
		}), http.StatusConflict, code(t7Error.ReceiverNotActive))
	})

	t.Run("repeated failed logins are locked out with 429", func(t *testing.T) {
		// default limit: 5 failures per username from one IP
		for i := 0; i < 5; i++ {
			a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "carol", "password": "wrong"}),
				http.StatusUnauthorized, code(t7Error.SignInFail))
		}
		a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "carol", "password": "pass-carol"}),
			http.StatusTooManyRequests, code(t7Error.TooManyAttempts))
	})

	t.Run("user role may call every user route", func(t *testing.T) {
		// policies are generated from the route table; spot-check a few
		a.expect(a.do(http.MethodGet, "/api/v1/wallets/"+aliceWallet+"/currencies/usd/history", alice, nil), http.StatusOK, 3000)
		a.expect(a.do(http.MethodPut, "/api/v1/me", alice, map[string]string{"nickname": "Ali"}), http.StatusOK, 3000)
	})

	t.Run("deleted user's token stops working", func(t *testing.T) {
		r := a.do(http.MethodGet, "/api/v1/me", bob, nil)
		a.expect(r, http.StatusOK, 3000)
		var info struct{ UserId string }
		_ = json.Unmarshal(r.Data, &info)

		// not while the wallet holds money
		a.expect(a.do(http.MethodDelete, "/admin/v1/users/"+info.UserId, admin, nil), http.StatusConflict, code(t7Error.WalletNotEmpty))
		a.withdraw(admin, bob, bobWallet, 50)

		a.expect(a.do(http.MethodDelete, "/admin/v1/users/"+info.UserId, admin, nil), http.StatusOK, 3000)
		a.expect(a.do(http.MethodGet, "/api/v1/me", bob, nil), http.StatusUnauthorized, code(t7Error.InvalidToken))
		a.expect(a.do(http.MethodDelete, "/admin/v1/users/"+info.UserId, admin, nil), http.StatusNotFound, code(t7Error.UserNotfound))
	})
}

type loginData struct {
	AccessToken, RefreshToken, TokenType string
	ExpiresIn, RefreshExpiresIn          int64
}

func (a *testApp) loginTokens(username, password string) loginData {
	a.t.Helper()
	r := a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": username, "password": password})
	a.expect(r, http.StatusOK, 3000)
	var d loginData
	_ = json.Unmarshal(r.Data, &d)
	return d
}

func (a *testApp) bootstrapAdmin() string {
	a.t.Helper()
	ctx := context.Background()
	if _, err := a.users.CreateAdmin(ctx, "admin"); err != nil {
		a.t.Fatal(err)
	}
	return a.loginAdmin()
}

func (a *testApp) raw(method, path string, header map[string]string, body interface{}) *httptest.ResponseRecorder {
	a.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, req)
	return w
}

func TestEndToEnd_Refinements(t *testing.T) {
	a := newTestApp(t)
	admin := a.bootstrapAdmin()
	a.createUser(admin, "alice", true)
	a.createUser(admin, "bob", true)
	alice := a.login("alice", "pass-alice")
	aliceWallet, bobWallet := a.walletId(alice), a.walletId(a.login("bob", "pass-bob"))

	t.Run("Bearer prefix is accepted", func(t *testing.T) {
		a.expect(a.do(http.MethodGet, "/api/v1/me", "Bearer "+alice, nil), http.StatusOK, 3000)
	})

	t.Run("request id comes back as a header", func(t *testing.T) {
		w := a.raw(http.MethodGet, "/api/v1/me", map[string]string{"Authorization": "Bearer " + alice}, nil)
		var body struct{ RequestId string }
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if h := w.Header().Get("X-Request-Id"); h == "" || h != body.RequestId {
			t.Fatalf("header %q, body %q", h, body.RequestId)
		}
	})

	t.Run("health endpoints", func(t *testing.T) {
		a.expect(a.do(http.MethodGet, "/healthz", "", nil), http.StatusOK, 3000)
		a.expect(a.do(http.MethodGet, "/readyz", "", nil), http.StatusOK, 3000)
		a.cache.Down = true
		a.expect(a.do(http.MethodGet, "/readyz", "", nil), http.StatusServiceUnavailable, code(t7Error.NotReady))
		a.cache.Down = false
		// metrics live on their own port, not the API router
		a.expect(a.do(http.MethodGet, "/metrics", "", nil), http.StatusNotFound, code(t7Error.RouteNotFound))
		w := httptest.NewRecorder()
		MetricsHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("http_request_duration_seconds")) {
			t.Fatalf("metrics: %d", w.Code)
		}
	})

	t.Run("users created through the API are never admins", func(t *testing.T) {
		r := a.do(http.MethodPost, "/admin/v1/users", admin, map[string]string{"username": "eve", "password": "password1", "role": "admin"})
		a.expect(r, http.StatusOK, 3000)
		var d struct{ UserId string }
		_ = json.Unmarshal(r.Data, &d)
		info, err := a.users.GetInfo(context.Background(), d.UserId)
		if err != nil || info.Role != authV1.Role_user {
			t.Fatalf("role = %v, %v; want user", info.GetRole(), err)
		}
		a.expect(a.do(http.MethodPut, "/admin/v1/users/"+d.UserId+"/role", admin, map[string]string{"role": "admin"}), http.StatusNotFound, code(t7Error.RouteNotFound))
		if _, err := a.users.CreateAdmin(context.Background(), "admin2"); !errors.Is(err, user.ErrAdminExists) {
			t.Fatalf("second admin: %v", err)
		}
	})

	t.Run("activation code can be reissued", func(t *testing.T) {
		r := a.do(http.MethodPost, "/admin/v1/users", admin, map[string]string{"username": "carol", "password": "pass-carol", "role": "user"})
		a.expect(r, http.StatusOK, 3000)
		var d struct{ UserId string }
		_ = json.Unmarshal(r.Data, &d)

		r = a.do(http.MethodPost, "/admin/v1/users/"+d.UserId+"/activation-code", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var c struct{ ActivationCode string }
		_ = json.Unmarshal(r.Data, &c)
		a.expect(a.do(http.MethodPost, "/admin/v1/users/"+d.UserId+"/activate", admin, map[string]string{"activationCode": c.ActivationCode}), http.StatusOK, 3000)
	})

	t.Run("cents and idempotent retries", func(t *testing.T) {
		key := map[string]string{"Authorization": "Bearer " + admin, "Idempotency-Key": "dep-1"}
		for i := 0; i < 2; i++ {
			if w := a.raw(http.MethodPost, "/admin/v1/wallets/"+aliceWallet+"/deposit", key, map[string]interface{}{"currency": "usd", "amount": "10.25"}); w.Code != http.StatusOK {
				t.Fatalf("deposit %d: %d %s", i, w.Code, w.Body)
			}
		}
		if got := a.usd(alice, aliceWallet); got != "10.25" {
			t.Fatalf("usd = %s, want 10.25 (deposited once)", got)
		}
		if w := a.raw(http.MethodPost, "/admin/v1/wallets/"+aliceWallet+"/deposit", key, map[string]interface{}{"currency": "usd", "amount": "1"}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("reused key: %d", w.Code)
		}
	})

	t.Run("receiver not found has its own code", func(t *testing.T) {
		a.expect(a.do(http.MethodPost, "/api/v1/transfer", alice, map[string]interface{}{
			"fromWalletId": aliceWallet, "toWalletId": "nope", "currency": "usd", "amount": 1,
		}), http.StatusNotFound, code(t7Error.ReceiverWalletNotFound))
		a.expect(a.do(http.MethodPost, "/api/v1/transfer", alice, map[string]interface{}{
			"fromWalletId": aliceWallet, "toWalletId": bobWallet, "currency": "usd", "amount": 1,
		}), http.StatusOK, 3000)
	})

	t.Run("history pages", func(t *testing.T) {
		r := a.do(http.MethodGet, "/api/v1/wallets/"+aliceWallet+"/history?limit=1", alice, nil)
		a.expect(r, http.StatusOK, 3000)
		var page struct{ NextCursor string }
		w := a.raw(http.MethodGet, "/api/v1/wallets/"+aliceWallet+"/history?limit=1", map[string]string{"Authorization": "Bearer " + alice}, nil)
		_ = json.Unmarshal(w.Body.Bytes(), &page)
		if page.NextCursor == "" {
			t.Fatal("want a next cursor with 2 entries and limit 1")
		}
		w = a.raw(http.MethodGet, "/api/v1/wallets/"+aliceWallet+"/history?limit=1&cursor="+page.NextCursor, map[string]string{"Authorization": "Bearer " + alice}, nil)
		var last struct {
			Data       []struct{ Direction string }
			NextCursor string
		}
		_ = json.Unmarshal(w.Body.Bytes(), &last)
		if len(last.Data) != 1 || last.Data[0].Direction != "transferOut" || last.NextCursor != "" {
			t.Fatalf("last page = %s", w.Body)
		}
	})

	t.Run("logout ends the session", func(t *testing.T) {
		tk := a.loginTokens("alice", "pass-alice")
		a.expect(a.do(http.MethodPost, "/api/v1/logout", "Bearer "+tk.AccessToken, nil), http.StatusOK, 3000)

		// sensitive routes check the session at once
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/withdraw-requests", tk.AccessToken, map[string]interface{}{"currency": "usd", "amount": 1}),
			http.StatusUnauthorized, code(t7Error.SessionEnded))
		// reads only verify the token, so it works until it expires (10 min)
		a.expect(a.do(http.MethodGet, "/api/v1/me", tk.AccessToken, nil), http.StatusOK, 3000)
		// and the refresh token is dead
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken}),
			http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		// other sessions are unaffected
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/withdraw-requests", alice, map[string]interface{}{"currency": "usd", "amount": 1}), http.StatusOK, 3000)
	})

	t.Run("refresh rotates and detects replay", func(t *testing.T) {
		tk := a.loginTokens("alice", "pass-alice")
		if tk.TokenType != "Bearer" || tk.ExpiresIn != 600 || tk.RefreshExpiresIn != 30*60 {
			t.Fatalf("login data = %+v", tk)
		}

		r := a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken})
		a.expect(r, http.StatusOK, 3000)
		var next loginData
		_ = json.Unmarshal(r.Data, &next)
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/withdraw-requests", next.AccessToken, map[string]interface{}{"currency": "usd", "amount": 1}), http.StatusOK, 3000)

		// a retry of the same refresh (lost response) gets the same refresh token
		r = a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken})
		a.expect(r, http.StatusOK, 3000)
		var retry loginData
		_ = json.Unmarshal(r.Data, &retry)
		if retry.RefreshToken != next.RefreshToken {
			t.Fatal("retry within the grace period must return the same refresh token")
		}

		// rotate once more; now the first token is a stale copy: the session ends
		r = a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": next.RefreshToken})
		a.expect(r, http.StatusOK, 3000)
		var third loginData
		_ = json.Unmarshal(r.Data, &third)
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken}),
			http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": third.RefreshToken}),
			http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+aliceWallet+"/withdraw-requests", third.AccessToken, map[string]interface{}{"currency": "usd", "amount": 1}),
			http.StatusUnauthorized, code(t7Error.SessionEnded))
	})
}

func TestEndToEnd_AccountAndAdmin(t *testing.T) {
	a := newTestApp(t)
	admin := a.bootstrapAdmin()
	a.createUser(admin, "alice", true)

	t.Run("bare token is rejected", func(t *testing.T) {
		w := a.raw(http.MethodGet, "/api/v1/me", map[string]string{"Authorization": admin}, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("bare token: %d", w.Code)
		}
	})

	t.Run("password change ends other sessions", func(t *testing.T) {
		phone := a.loginTokens("alice", "pass-alice")
		laptop := a.loginTokens("alice", "pass-alice")

		a.expect(a.do(http.MethodPut, "/api/v1/me/password", laptop.AccessToken, map[string]string{"currentPassword": "wrong", "newPassword": "new-pass-alice"}),
			http.StatusBadRequest, code(t7Error.WrongPassword))
		a.expect(a.do(http.MethodPut, "/api/v1/me/password", laptop.AccessToken, map[string]string{"currentPassword": "pass-alice", "newPassword": "new-pass-alice"}),
			http.StatusOK, 3000)

		// the phone session is gone, the laptop (where it was changed) stays
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": phone.RefreshToken}),
			http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": laptop.RefreshToken}), http.StatusOK, 3000)

		a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "alice", "password": "pass-alice"}),
			http.StatusUnauthorized, code(t7Error.SignInFail))
		a.loginTokens("alice", "new-pass-alice")
	})

	t.Run("logout everywhere", func(t *testing.T) {
		one := a.loginTokens("alice", "new-pass-alice")
		two := a.loginTokens("alice", "new-pass-alice")
		r := a.do(http.MethodPost, "/api/v1/logout/all", one.AccessToken, nil)
		a.expect(r, http.StatusOK, 3000)
		for _, tk := range []loginData{one, two} {
			a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken}),
				http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		}
	})

	var aliceId string
	t.Run("admin lists users", func(t *testing.T) {
		r := a.do(http.MethodGet, "/admin/v1/users?limit=1", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		w := a.raw(http.MethodGet, "/admin/v1/users?limit=200", map[string]string{"Authorization": "Bearer " + admin}, nil)
		var page struct {
			Data []struct{ UserId, Username, Role, Status string }
		}
		_ = json.Unmarshal(w.Body.Bytes(), &page)
		for _, u := range page.Data {
			if u.Username == "alice" {
				aliceId = u.UserId
				if u.Role != "user" || u.Status != "activated" {
					t.Fatalf("alice = %+v", u)
				}
			}
		}
		if aliceId == "" || len(page.Data) != 2 {
			t.Fatalf("users = %s", w.Body)
		}
	})

	t.Run("admin reads a user's wallets and history", func(t *testing.T) {
		alice := a.login("alice", "new-pass-alice")
		wid := a.walletId(alice)
		a.expect(a.do(http.MethodPost, "/admin/v1/wallets/"+wid+"/deposit", admin, map[string]interface{}{"currency": "usd", "amount": "25"}), http.StatusOK, 3000)

		w := a.raw(http.MethodGet, "/admin/v1/users/"+aliceId+"/wallets", map[string]string{"Authorization": "Bearer " + admin}, nil)
		var wallets struct {
			Data []struct {
				Id       string
				Balances []struct{ Currency, Amount string }
			}
		}
		_ = json.Unmarshal(w.Body.Bytes(), &wallets)
		if w.Code != http.StatusOK || len(wallets.Data) != 1 || wallets.Data[0].Id != wid {
			t.Fatalf("wallets = %d %s", w.Code, w.Body)
		}

		w = a.raw(http.MethodGet, "/admin/v1/wallets/"+wid+"/history", map[string]string{"Authorization": "Bearer " + admin}, nil)
		var history struct {
			Data []struct{ Direction, Currency, Amount string }
		}
		_ = json.Unmarshal(w.Body.Bytes(), &history)
		if w.Code != http.StatusOK || len(history.Data) != 1 || history.Data[0].Direction != "deposit" || history.Data[0].Amount != "25" {
			t.Fatalf("history = %d %s", w.Code, w.Body)
		}

		a.expect(a.do(http.MethodGet, "/admin/v1/wallets/"+aliceId+"/history", admin, nil), http.StatusNotFound, code(t7Error.WalletNotFound))
		a.expect(a.do(http.MethodGet, "/admin/v1/wallets/not-an-id/history", admin, nil), http.StatusNotFound, code(t7Error.WalletNotFound))
		r := a.do(http.MethodGet, "/admin/v1/users/"+aliceId+"/wallets", admin, nil)
		a.expect(r, http.StatusOK, 3000)

		// users can't read others' (or their own) wallets through the admin routes
		a.expect(a.do(http.MethodGet, "/admin/v1/users/"+aliceId+"/wallets", alice, nil), http.StatusForbidden, code(t7Error.Forbidden))
		a.expect(a.do(http.MethodGet, "/admin/v1/wallets/"+wid+"/history", alice, nil), http.StatusForbidden, code(t7Error.Forbidden))
	})

	t.Run("blocking applies at once and ends sessions", func(t *testing.T) {
		tk := a.loginTokens("alice", "new-pass-alice")
		a.expect(a.do(http.MethodPut, "/admin/v1/users/"+aliceId+"/status", admin, map[string]string{"status": "blocked"}), http.StatusOK, 3000)
		a.expect(a.do(http.MethodGet, "/api/v1/me", tk.AccessToken, nil), http.StatusForbidden, code(t7Error.BlockedAccount))
		a.expect(a.do(http.MethodPost, "/api/v1/login/refresh", "", map[string]string{"refreshToken": tk.RefreshToken}),
			http.StatusUnauthorized, code(t7Error.InvalidRefreshToken))
		a.expect(a.do(http.MethodPost, "/api/v1/login/native", "", map[string]string{"username": "alice", "password": "new-pass-alice"}),
			http.StatusForbidden, code(t7Error.BlockedAccount))

		a.expect(a.do(http.MethodPut, "/admin/v1/users/"+aliceId+"/status", admin, map[string]string{"status": "activated"}), http.StatusOK, 3000)
		a.loginTokens("alice", "new-pass-alice")
		a.expect(a.do(http.MethodPut, "/admin/v1/users/nobody/status", admin, map[string]string{"status": "blocked"}), http.StatusNotFound, code(t7Error.UserNotfound))
	})

	t.Run("the admin account can't be changed", func(t *testing.T) {
		r := a.do(http.MethodGet, "/api/v1/me", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var me struct{ UserId string }
		_ = json.Unmarshal(r.Data, &me)
		own := code(t7Error.CannotChangeAdmin)
		a.expect(a.do(http.MethodPut, "/admin/v1/users/"+me.UserId+"/status", admin, map[string]string{"status": "blocked"}), http.StatusBadRequest, own)
		a.expect(a.do(http.MethodPut, "/admin/v1/users/"+me.UserId+"/status", admin, map[string]string{"status": "activated"}), http.StatusBadRequest, own)
		a.expect(a.do(http.MethodDelete, "/admin/v1/users/"+me.UserId, admin, nil), http.StatusBadRequest, own)
	})

	t.Run("deposit requests wait for the admin", func(t *testing.T) {
		a.createUser(admin, "frank", true)
		frank := a.login("frank", "pass-frank")
		frankWallet := a.walletId(frank)

		r := a.do(http.MethodPost, "/api/v1/wallets/"+frankWallet+"/deposit-requests", frank, map[string]interface{}{"currency": "usd", "amount": "40", "note": "ref 7"})
		a.expect(r, http.StatusOK, 3000)
		var req struct{ Id, Status string }
		_ = json.Unmarshal(r.Data, &req)
		if req.Status != "pending" || a.usd(frank, frankWallet) != "0" {
			t.Fatalf("request = %s", r.Data)
		}

		// users can't review; the admin sees it in the pending list
		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/approve", frank, nil), http.StatusForbidden, code(t7Error.Forbidden))
		r = a.do(http.MethodGet, "/admin/v1/deposit-requests?status=pending", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var pending []struct{ Id string }
		_ = json.Unmarshal(r.Data, &pending)
		if len(pending) != 1 || pending[0].Id != req.Id {
			t.Fatalf("pending = %s", r.Data)
		}

		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/approve", admin, nil), http.StatusOK, 3000)
		if got := a.usd(frank, frankWallet); got != "40" {
			t.Fatalf("balance after approval = %s", got)
		}
		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/approve", admin, nil), http.StatusConflict, code(t7Error.RequestNotPending))

		// a rejection shows its reason to the user
		r = a.do(http.MethodPost, "/api/v1/wallets/"+frankWallet+"/deposit-requests", frank, map[string]interface{}{"currency": "usd", "amount": 5})
		_ = json.Unmarshal(r.Data, &req)
		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/reject", admin, map[string]string{"reason": "no transfer found"}), http.StatusOK, 3000)
		r = a.do(http.MethodGet, "/api/v1/me/deposit-requests", frank, nil)
		a.expect(r, http.StatusOK, 3000)
		var mine []struct{ Status, ReviewNote string }
		_ = json.Unmarshal(r.Data, &mine)
		if len(mine) != 2 || mine[0].Status != "rejected" || mine[0].ReviewNote != "no transfer found" || mine[1].Status != "approved" {
			t.Fatalf("frank's requests = %s", r.Data)
		}

		// cancel, and the reject body is optional
		r = a.do(http.MethodPost, "/api/v1/wallets/"+frankWallet+"/deposit-requests", frank, map[string]interface{}{"currency": "usd", "amount": 5})
		_ = json.Unmarshal(r.Data, &req)
		a.expect(a.do(http.MethodPost, "/api/v1/me/deposit-requests/"+req.Id+"/cancel", frank, nil), http.StatusOK, 3000)
		r = a.do(http.MethodPost, "/api/v1/wallets/"+frankWallet+"/deposit-requests", frank, map[string]interface{}{"currency": "usd", "amount": 5})
		_ = json.Unmarshal(r.Data, &req)
		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/reject", admin, nil), http.StatusOK, 3000)
	})

	t.Run("withdrawals wait for the admin", func(t *testing.T) {
		a.createUser(admin, "hank", true)
		hank := a.login("hank", "pass-hank")
		hankWallet := a.walletId(hank)
		a.expect(a.do(http.MethodPost, "/admin/v1/wallets/"+hankWallet+"/deposit", admin, map[string]interface{}{"currency": "usd", "amount": 20}), http.StatusOK, 3000)

		// there is no direct withdrawal any more
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+hankWallet+"/withdraw", hank, map[string]interface{}{"currency": "usd", "amount": 1}), http.StatusNotFound, code(t7Error.RouteNotFound))
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+hankWallet+"/withdraw-requests", hank, map[string]interface{}{"currency": "usd", "amount": 21}),
			http.StatusBadRequest, code(t7Error.InsufficientBalance))

		r := a.do(http.MethodPost, "/api/v1/wallets/"+hankWallet+"/withdraw-requests", hank, map[string]interface{}{"currency": "usd", "amount": 8})
		a.expect(r, http.StatusOK, 3000)
		var req struct{ Id, Kind, Status string }
		_ = json.Unmarshal(r.Data, &req)
		if req.Kind != "withdraw" || req.Status != "pending" || a.usd(hank, hankWallet) != "20" {
			t.Fatalf("request = %s", r.Data)
		}
		a.expect(a.do(http.MethodPost, "/admin/v1/withdraw-requests/"+req.Id+"/approve", hank, nil), http.StatusForbidden, code(t7Error.Forbidden))
		// a withdraw request isn't a deposit request
		a.expect(a.do(http.MethodPost, "/admin/v1/deposit-requests/"+req.Id+"/approve", admin, nil), http.StatusNotFound, code(t7Error.RequestNotFound))
		a.expect(a.do(http.MethodPost, "/admin/v1/withdraw-requests/"+req.Id+"/approve", admin, nil), http.StatusOK, 3000)
		if got := a.usd(hank, hankWallet); got != "12" {
			t.Fatalf("balance after approval = %s", got)
		}

		r = a.do(http.MethodPost, "/api/v1/wallets/"+hankWallet+"/withdraw-requests", hank, map[string]interface{}{"currency": "usd", "amount": 2})
		_ = json.Unmarshal(r.Data, &req)
		a.expect(a.do(http.MethodPost, "/api/v1/me/withdraw-requests/"+req.Id+"/cancel", hank, nil), http.StatusOK, 3000)
		r = a.do(http.MethodGet, "/api/v1/me/withdraw-requests", hank, nil)
		a.expect(r, http.StatusOK, 3000)
		var mine []struct{ Status, HistoryId string }
		_ = json.Unmarshal(r.Data, &mine)
		if len(mine) != 2 || mine[0].Status != "cancelled" || mine[1].Status != "approved" || mine[1].HistoryId == "" {
			t.Fatalf("hank's withdraw requests = %s", r.Data)
		}
		r = a.do(http.MethodGet, "/admin/v1/withdraw-requests?userId=", admin, nil)
		a.expect(r, http.StatusOK, 3000)
	})

	t.Run("dashboard is admin only", func(t *testing.T) {
		a.createUser(admin, "gina", true)
		gina := a.login("gina", "pass-gina")
		a.expect(a.do(http.MethodGet, "/admin/v1/dashboard/summary", gina, nil), http.StatusForbidden, code(t7Error.Forbidden))
		a.expect(a.do(http.MethodPost, "/api/v1/wallets/"+a.walletId(gina)+"/deposit-requests", gina, map[string]interface{}{"currency": "usd", "amount": 3}), http.StatusOK, 3000)

		r := a.do(http.MethodGet, "/admin/v1/dashboard/summary", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var s struct {
			Users           struct{ Total, Activated int64 }
			PendingDeposits []struct{ Currency, Amount string }
			Today           struct {
				Date     string
				Deposits []struct{ Currency, Amount string }
			}
		}
		_ = json.Unmarshal(r.Data, &s)
		if s.Users.Total < 1 || s.Users.Activated < 1 || len(s.PendingDeposits) != 1 || s.PendingDeposits[0].Amount != "3" ||
			s.Today.Date != time.Now().UTC().Format("2006-01-02") || len(s.Today.Deposits) != 1 {
			t.Fatalf("summary = %s", r.Data)
		}

		r = a.do(http.MethodGet, "/admin/v1/dashboard/activity?days=3", admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var days []struct{ Date string }
		_ = json.Unmarshal(r.Data, &days)
		if len(days) != 3 || days[2].Date != s.Today.Date {
			t.Fatalf("activity = %s", r.Data)
		}
		a.expect(a.do(http.MethodGet, "/admin/v1/dashboard/activity?days=91", admin, nil), http.StatusBadRequest, code(t7Error.InvalidBody))
	})

	t.Run("admin actions are in the audit log", func(t *testing.T) {
		a.createUser(admin, "dave", true)
		dave := a.login("dave", "pass-dave")
		daveWallet := a.walletId(dave)
		a.expect(a.do(http.MethodPost, "/admin/v1/wallets/"+daveWallet+"/deposit", admin, map[string]interface{}{"currency": "usd", "amount": 3}), http.StatusOK, 3000)

		a.expect(a.do(http.MethodGet, "/admin/v1/audit-log", dave, nil), http.StatusForbidden, code(t7Error.Forbidden))
		a.expect(a.do(http.MethodGet, "/admin/v1/audit-log?actorId=nope", admin, nil), http.StatusBadRequest, code(t7Error.InvalidBody))

		r := a.do(http.MethodGet, "/admin/v1/audit-log?targetId="+daveWallet, admin, nil)
		a.expect(r, http.StatusOK, 3000)
		var deposits []struct {
			Action string
			Detail struct{ Currency, Amount string }
		}
		_ = json.Unmarshal(r.Data, &deposits)
		if len(deposits) != 1 || deposits[0].Action != "wallet.deposit" || deposits[0].Detail.Amount != "3" {
			t.Fatalf("dave's wallet audit = %s", r.Data)
		}

		var page struct {
			Data       []struct{ Id int64 }
			NextCursor string
		}
		r2 := a.raw(http.MethodGet, "/admin/v1/audit-log?limit=1", map[string]string{"Authorization": "Bearer " + admin}, nil)
		_ = json.Unmarshal(r2.Body.Bytes(), &page)
		if len(page.Data) != 1 || page.NextCursor == "" {
			t.Fatalf("first page = %s", r2.Body.String())
		}
	})

	t.Run("body over the limit is 413", func(t *testing.T) {
		big := strings.Repeat("x", 2<<20)
		w := a.raw(http.MethodPost, "/api/v1/login/native", nil, map[string]string{"username": big, "password": "x"})
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status %d, want 413", w.Code)
		}
	})

	t.Run("money routes are rate limited", func(t *testing.T) {
		alice := a.login("alice", "new-pass-alice")
		wallet := a.walletId(alice)
		var last resp
		for i := 0; i < 61; i++ {
			// the limit is checked before the handler, so failing withdrawals count too
			last = a.do(http.MethodPost, "/api/v1/wallets/"+wallet+"/withdraw-requests", alice, map[string]interface{}{"currency": "usd", "amount": 1})
		}
		a.expect(last, http.StatusTooManyRequests, code(t7Error.TooManyRequests))
	})
}

func TestEndToEnd_AdminGoogleLogin(t *testing.T) {
	a := newTestApp(t)
	a.createUser(a.bootstrapAdmin(), "alice", true)

	post := func(idToken string) resp {
		return a.do(http.MethodPost, "/api/v1/login/google", "", map[string]string{"idToken": idToken})
	}

	t.Run("the client id is public", func(t *testing.T) {
		r := a.do(http.MethodGet, "/api/v1/login/google", "", nil)
		a.expect(r, http.StatusOK, 3000)
		if string(r.Data) != `{"clientId":"e2e-client"}` {
			t.Fatalf("config = %s", r.Data)
		}
	})

	t.Run("gives an admin session", func(t *testing.T) {
		a.expect(a.do(http.MethodGet, "/admin/v1/users", a.loginAdmin(), nil), http.StatusOK, 3000)
	})

	t.Run("refuses other accounts and bad tokens", func(t *testing.T) {
		a.expect(post("stranger@gmail.com.x.sig"), http.StatusForbidden, code(t7Error.GoogleAccountNotAllowed))
		a.expect(post("garbage"), http.StatusUnauthorized, code(t7Error.GoogleSignInFail))
		a.expect(post(""), http.StatusBadRequest, code(t7Error.InvalidBody))
	})

	t.Run("users still log in with a password", func(t *testing.T) {
		a.login("alice", "pass-alice")
	})
}
