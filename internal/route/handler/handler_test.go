package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/backend/internal/wallet"
	"github.com/Template7/common/logger"
	userV1 "github.com/Template7/protobuf/gen/proto/template7/user"
	walletV1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
	logger.New("error", "console", "test")
	RegisterValidators()
}

// stubWallet records the last request and returns err.
type stubWallet struct {
	wallet.Service
	got   wallet.MoneyRequest
	query wallet.HistoryQuery
	err   error
}

func (s *stubWallet) Deposit(_ context.Context, r wallet.MoneyRequest) error {
	s.got = r
	return s.err
}

func (s *stubWallet) Transfer(_ context.Context, r wallet.MoneyRequest) error {
	s.got = r
	return s.err
}

func (s *stubWallet) Request(_ context.Context, _ string, r wallet.MoneyRequest) (wallet.WalletRequest, error) {
	s.got = r
	return wallet.WalletRequest{}, s.err
}

func (s *stubWallet) GetBalanceHistory(_ context.Context, _, _ string, q wallet.HistoryQuery) (wallet.HistoryPage, error) {
	s.query = q
	return wallet.HistoryPage{
		Entries:    []*walletV1.BalanceHistory{{Direction: walletV1.Direction_deposit, Currency: walletV1.Currency_usd, Amount: "1"}},
		NextCursor: "42",
	}, s.err
}

type stubUsers struct {
	user.Service
	got *userV1.CreateUserRequest
}

func (s *stubUsers) CreateUser(_ context.Context, _ string, r *userV1.CreateUserRequest) (string, string, error) {
	s.got = r
	return "u-1", "code", nil
}

// router serves h as an authenticated user "u-1".
func router(method, path string, h gin.HandlerFunc) *gin.Engine {
	r := gin.New()
	r.Handle(method, path, func(c *gin.Context) { c.Set(middleware.UserId, "u-1") }, h)
	return r
}

func call(t *testing.T, r *gin.Engine, method, path string, body string, header map[string]string) (int, types.HttpRespBase, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var base types.HttpRespBase
	_ = json.Unmarshal(w.Body.Bytes(), &base)
	return w.Code, base, w.Body.Bytes()
}

func TestDeposit_Validation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"number amount", `{"currency":"usd","amount":12.5}`, http.StatusOK},
		{"string amount", `{"currency":"usd","amount":"12.50"}`, http.StatusOK},
		{"unknown currency", `{"currency":"btc","amount":1}`, http.StatusBadRequest},
		{"missing amount", `{"currency":"usd"}`, http.StatusBadRequest},
		{"amount not a number", `{"currency":"usd","amount":"ten"}`, http.StatusBadRequest},
		{"note too long", `{"currency":"usd","amount":1,"note":"` + strings.Repeat("x", 256) + `"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubWallet{}
			r := router(http.MethodPost, "/w/:walletId/deposit", NewWalletController(svc).Deposit)
			code, _, body := call(t, r, http.MethodPost, "/w/w-1/deposit", tc.body, nil)
			if code != tc.want {
				t.Fatalf("status %d, want %d: %s", code, tc.want, body)
			}
			if code == http.StatusOK && (svc.got.UserId != "u-1" || svc.got.WalletId != "w-1" || svc.got.Currency != walletV1.Currency_usd) {
				t.Fatalf("service got %+v", svc.got)
			}
		})
	}
}

func TestDeposit_IdempotencyKeyHeader(t *testing.T) {
	svc := &stubWallet{}
	r := router(http.MethodPost, "/w/:walletId/deposit", NewWalletController(svc).Deposit)

	code, _, _ := call(t, r, http.MethodPost, "/w/w-1/deposit", `{"currency":"usd","amount":1}`, map[string]string{types.HeaderIdempotencyKey: "k-1"})
	if code != http.StatusOK || svc.got.IdempotencyKey != "k-1" {
		t.Fatalf("status %d, key %q", code, svc.got.IdempotencyKey)
	}

	code, _, _ = call(t, r, http.MethodPost, "/w/w-1/deposit", `{"currency":"usd","amount":1}`, map[string]string{types.HeaderIdempotencyKey: strings.Repeat("k", 65)})
	if code != http.StatusBadRequest {
		t.Fatalf("over-long key: status %d, want 400", code)
	}
}

// Deposit and withdraw requests don't honour Idempotency-Key, so they neither
// pass it on nor reject a long one.
func TestRequest_IgnoresIdempotencyKey(t *testing.T) {
	svc := &stubWallet{}
	r := router(http.MethodPost, "/w/:walletId/deposit-requests", NewWalletController(svc).RequestDeposit)

	code, _, body := call(t, r, http.MethodPost, "/w/w-1/deposit-requests", `{"currency":"usd","amount":1}`, map[string]string{types.HeaderIdempotencyKey: strings.Repeat("k", 65)})
	if code != http.StatusOK || svc.got.IdempotencyKey != "" {
		t.Fatalf("status %d, key %q: %s", code, svc.got.IdempotencyKey, body)
	}
}

func TestTransfer_ServiceErrorsMapToStatus(t *testing.T) {
	cases := []struct {
		err  *t7Error.Error
		want int
	}{
		{t7Error.ReceiverWalletNotFound, http.StatusNotFound},
		{t7Error.InsufficientBalance, http.StatusBadRequest},
		{t7Error.IdempotencyKeyReused, http.StatusUnprocessableEntity},
		{t7Error.DbOperationFail, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		svc := &stubWallet{err: tc.err}
		r := router(http.MethodPost, "/transfer", NewWalletController(svc).Transfer)
		code, base, _ := call(t, r, http.MethodPost, "/transfer", `{"fromWalletId":"a","toWalletId":"b","currency":"jpy","amount":"5"}`, nil)
		if code != tc.want || base.Code != int(tc.err.Code) {
			t.Errorf("%s: got %d / %d, want %d / %d", tc.err.Message, code, base.Code, tc.want, tc.err.Code)
		}
	}
}

func TestHistory_QueryAndCursor(t *testing.T) {
	svc := &stubWallet{}
	r := router(http.MethodGet, "/w/:walletId/currencies/:currency/history", NewWalletController(svc).GetWalletBalanceHistoryByCurrency)

	code, _, body := call(t, r, http.MethodGet, "/w/w-1/currencies/jpy/history?limit=10&cursor=7", "", nil)
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	if svc.query.Limit != 10 || svc.query.Cursor != "7" || svc.query.Currency == nil || *svc.query.Currency != walletV1.Currency_jpy || svc.query.Newest {
		t.Fatalf("query = %+v", svc.query)
	}
	if code, _, _ := call(t, r, http.MethodGet, "/w/w-1/currencies/jpy/history?order=desc", "", nil); code != http.StatusOK || !svc.query.Newest {
		t.Fatalf("order=desc: status %d, newest %v", code, svc.query.Newest)
	}
	var resp types.HttpGetWalletBalanceHistoryByCurrencyResp
	_ = json.Unmarshal(body, &resp)
	if resp.NextCursor != "42" || len(resp.Data) != 1 {
		t.Fatalf("resp = %+v", resp)
	}

	for _, bad := range []string{"?limit=-1", "?limit=201", "?cursor=abc", "?order=newest"} {
		if code, _, _ := call(t, r, http.MethodGet, "/w/w-1/currencies/jpy/history"+bad, "", nil); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}
	if code, _, _ := call(t, r, http.MethodGet, "/w/w-1/currencies/btc/history", "", nil); code != http.StatusBadRequest {
		t.Errorf("unknown currency: status %d, want 400", code)
	}
}

func TestCreateUser_Validation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"ok", `{"username":"alice","password":"password1","role":"user","email":"a@b.co"}`, http.StatusOK},
		{"no role", `{"username":"alice","password":"password1"}`, http.StatusOK},
		{"short password", `{"username":"alice","password":"short","role":"user"}`, http.StatusBadRequest},
		{"password over bcrypt limit", `{"username":"alice","password":"` + strings.Repeat("p", 73) + `","role":"user"}`, http.StatusBadRequest},
		{"username too long", `{"username":"` + strings.Repeat("u", 65) + `","password":"password1","role":"user"}`, http.StatusBadRequest},
		{"bad email", `{"username":"alice","password":"password1","role":"user","email":"nope"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubUsers{}
			r := router(http.MethodPost, "/user", NewUserController(svc).CreateUser)
			code, _, body := call(t, r, http.MethodPost, "/user", tc.body, nil)
			if code != tc.want {
				t.Fatalf("status %d, want %d: %s", code, tc.want, body)
			}
		})
	}
}

func TestWithoutUserIdIs401(t *testing.T) {
	r := gin.New()
	r.GET("/wallets", NewWalletController(&stubWallet{}).GetUserWallets)
	if code, _, _ := call(t, r, http.MethodGet, "/wallets", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", code)
	}
}
