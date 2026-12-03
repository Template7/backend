package wallet

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	"github.com/Template7/common/models"
	v1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var ctx = context.Background()

// alice owns wallet-alice (100 usd), bob owns wallet-bob (5 usd)
func setup(t *testing.T) (Service, *gorm.DB) {
	t.Helper()
	client, core := dbtest.New(t)
	dbtest.SeedUser(t, core, "alice", "wallet-alice", 100)
	dbtest.SeedUser(t, core, "bob", "wallet-bob", 5)
	ids, _ := idgen.New(0)
	return New(client, ids, logger.New("error", "console", "test")), core
}

func wantCode(t *testing.T, err error, want *t7Error.Error) {
	t.Helper()
	got, ok := t7Error.ToT7Error(err)
	if !ok || got.Code != want.Code {
		t.Fatalf("want %s, got %v", want.Message, err)
	}
}

func dep(user, wallet, amount string) MoneyRequest {
	return MoneyRequest{UserId: user, WalletId: wallet, Currency: v1.Currency_usd, Amount: amount}
}

func xfer(user, from, to, amount string) MoneyRequest {
	return MoneyRequest{UserId: user, WalletId: from, ToWalletId: to, Currency: v1.Currency_usd, Amount: amount}
}

func history(t *testing.T, s Service, user, wallet string) []*v1.BalanceHistory {
	t.Helper()
	page, err := s.GetBalanceHistory(ctx, user, wallet, HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return page.Entries
}

func usd(t *testing.T, core *gorm.DB, walletId string) decimal.Decimal {
	return dbtest.Balance(t, core, walletId, "usd")
}

func TestDepositWithdraw(t *testing.T) {
	s, core := setup(t)

	if err := s.Deposit(ctx, dep("alice", "wallet-alice", "50")); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, dep("alice", "wallet-alice", "30")); err != nil {
		t.Fatal(err)
	}
	if b := usd(t, core, "wallet-alice"); !b.Equal(decimal.NewFromInt(120)) {
		t.Fatalf("balance = %s, want 120", b)
	}

	h := history(t, s, "alice", "wallet-alice")
	if len(h) != 2 {
		t.Fatalf("history = %v", h)
	}
	var withdraw *v1.BalanceHistory
	for _, h := range h {
		if h.Direction == v1.Direction_withdraw {
			withdraw = h
		}
	}
	if withdraw == nil || withdraw.BalanceBefore != "150" || withdraw.BalanceAfter != "120" {
		t.Fatalf("withdraw history = %v, want before/after 150/120", withdraw)
	}
}

func TestWithdraw_InsufficientBalanceChangesNothing(t *testing.T) {
	s, core := setup(t)

	wantCode(t, s.Withdraw(ctx, dep("alice", "wallet-alice", "101")), t7Error.InsufficientBalance)
	if b := usd(t, core, "wallet-alice"); !b.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("balance changed to %s", b)
	}
	if n := dbtest.Count(t, core, &models.WithdrawHistory{}); n != 0 {
		t.Fatalf("history rows = %d, want 0", n)
	}
}

func TestTransfer(t *testing.T) {
	s, core := setup(t)

	if err := s.Transfer(ctx, xfer("alice", "wallet-alice", "wallet-bob", "40")); err != nil {
		t.Fatal(err)
	}
	if a, b := usd(t, core, "wallet-alice"), usd(t, core, "wallet-bob"); !a.Equal(decimal.NewFromInt(60)) || !b.Equal(decimal.NewFromInt(45)) {
		t.Fatalf("balances = %s / %s, want 60 / 45", a, b)
	}

	// the receiver sees it as transferIn
	h := history(t, s, "bob", "wallet-bob")
	if len(h) != 1 || h[0].Direction != v1.Direction_transferIn {
		t.Fatalf("receiver history = %v", h)
	}
}

func TestTransfer_Rejections(t *testing.T) {
	s, core := setup(t)

	cases := []struct {
		name           string
		user, from, to string
		amount         string
		want           *t7Error.Error
	}{
		{"not the owner", "alice", "wallet-bob", "wallet-alice", "1", t7Error.WalletNotFound},
		{"same wallet", "alice", "wallet-alice", "wallet-alice", "1", t7Error.InvalidBody},
		{"unknown receiver", "alice", "wallet-alice", "nope", "1", t7Error.ReceiverWalletNotFound},
		{"insufficient", "alice", "wallet-alice", "wallet-bob", "101", t7Error.InsufficientBalance},
		{"zero amount", "alice", "wallet-alice", "wallet-bob", "0", t7Error.InvalidBody},
		{"too many decimals", "alice", "wallet-alice", "wallet-bob", "0.001", t7Error.InvalidBody},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantCode(t, s.Transfer(ctx, xfer(tc.user, tc.from, tc.to, tc.amount)), tc.want)
		})
	}
	if a, b := usd(t, core, "wallet-alice"), usd(t, core, "wallet-bob"); !a.Equal(decimal.NewFromInt(100)) || !b.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("balances changed: %s / %s", a, b)
	}
}

func TestOtherUsersWalletLooksMissing(t *testing.T) {
	s, _ := setup(t)

	_, err := s.GetWallet(ctx, "alice", "wallet-bob")
	wantCode(t, err, t7Error.WalletNotFound)
	if got, _ := t7Error.ToT7Error(err); got.GetStatus() != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", got.GetStatus())
	}

	wantCode(t, s.Deposit(ctx, dep("alice", "wallet-bob", "1")), t7Error.WalletNotFound)
	wantCode(t, s.Withdraw(ctx, dep("alice", "wallet-bob", "1")), t7Error.WalletNotFound)
	_, err = s.GetBalanceHistory(ctx, "alice", "wallet-bob", HistoryQuery{})
	wantCode(t, err, t7Error.WalletNotFound)
	usdCur := v1.Currency_usd
	_, err = s.GetBalanceHistory(ctx, "alice", "wallet-bob", HistoryQuery{Currency: &usdCur})
	wantCode(t, err, t7Error.WalletNotFound)
}

func TestAmountAboveMaxInt32StaysPositive(t *testing.T) {
	s, core := setup(t)

	if err := s.Deposit(ctx, dep("alice", "wallet-alice", strconv.FormatInt(math.MaxUint32, 10))); err != nil {
		t.Fatal(err)
	}
	want := decimal.NewFromInt(100 + math.MaxUint32)
	if b := usd(t, core, "wallet-alice"); !b.Equal(want) {
		t.Fatalf("balance = %s, want %s", b, want)
	}
}

func TestGetUserWallets(t *testing.T) {
	s, _ := setup(t)

	ws, err := s.GetUserWallets(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].Id != "wallet-alice" || len(ws[0].Balances) != len(dbtest.Currencies) {
		t.Fatalf("wallets = %v", ws)
	}
}

func TestDeposit_Cents(t *testing.T) {
	s, core := setup(t)
	if err := s.Deposit(ctx, dep("alice", "wallet-alice", "0.25")); err != nil {
		t.Fatal(err)
	}
	if b := usd(t, core, "wallet-alice"); !b.Equal(decimal.RequireFromString("100.25")) {
		t.Fatalf("balance = %s, want 100.25", b)
	}
	jpy := MoneyRequest{UserId: "alice", WalletId: "wallet-alice", Currency: v1.Currency_jpy, Amount: "0.5"}
	wantCode(t, s.Deposit(ctx, jpy), t7Error.InvalidBody)
}

func TestIdempotencyKey(t *testing.T) {
	s, core := setup(t)

	req := xfer("alice", "wallet-alice", "wallet-bob", "10")
	req.IdempotencyKey = "k1"
	for i := 0; i < 3; i++ { // the retries change nothing
		if err := s.Transfer(ctx, req); err != nil {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if a := usd(t, core, "wallet-alice"); !a.Equal(decimal.NewFromInt(90)) {
		t.Fatalf("alice = %s, want 90 (moved once)", a)
	}
	if n := dbtest.Count(t, core, &models.TransferHistory{}); n != 1 {
		t.Fatalf("transfer rows = %d, want 1", n)
	}

	// same key, different request
	other := req
	other.Amount = "11"
	wantCode(t, s.Transfer(ctx, other), t7Error.IdempotencyKeyReused)

	// keys are per user
	bobReq := dep("bob", "wallet-bob", "1")
	bobReq.IdempotencyKey = "k1"
	if err := s.Deposit(ctx, bobReq); err != nil {
		t.Fatal(err)
	}

	// a failed request doesn't use up its key
	fail := dep("alice", "wallet-alice", "1000")
	fail.IdempotencyKey = "k2"
	wantCode(t, s.Withdraw(ctx, fail), t7Error.InsufficientBalance)
	fail.Amount = "1"
	if err := s.Withdraw(ctx, fail); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
}

func TestGetBalanceHistory_Pages(t *testing.T) {
	s, _ := setup(t)
	for i := 1; i <= 5; i++ {
		if err := s.Deposit(ctx, dep("alice", "wallet-alice", strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	jpy := MoneyRequest{UserId: "alice", WalletId: "wallet-alice", Currency: v1.Currency_jpy, Amount: "7"}
	if err := s.Deposit(ctx, jpy); err != nil {
		t.Fatal(err)
	}

	var amounts []string
	q := HistoryQuery{Limit: 2}
	for pages := 0; ; pages++ {
		page, err := s.GetBalanceHistory(ctx, "alice", "wallet-alice", q)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page.Entries {
			amounts = append(amounts, e.Amount)
		}
		if page.NextCursor == "" {
			break
		}
		if pages > 5 {
			t.Fatal("too many pages")
		}
		q.Cursor = page.NextCursor
	}
	if got := strings.Join(amounts, ","); got != "1,2,3,4,5,7" {
		t.Fatalf("amounts = %s, want 1,2,3,4,5,7 in order", got)
	}

	cur := v1.Currency_jpy
	page, err := s.GetBalanceHistory(ctx, "alice", "wallet-alice", HistoryQuery{Currency: &cur})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Amount != "7" || page.NextCursor != "" {
		t.Fatalf("jpy page = %+v, %v", page, err)
	}

	_, err = s.GetBalanceHistory(ctx, "alice", "wallet-alice", HistoryQuery{Cursor: "abc"})
	wantCode(t, err, t7Error.InvalidBody)
}

func TestConcurrentTransfers_NoDeadlockNoLostUpdate(t *testing.T) {
	s, core := setup(t)
	// bob starts with 5: top up so neither side can run out mid-test
	if err := s.Deposit(ctx, dep("bob", "wallet-bob", "100")); err != nil {
		t.Fatal(err)
	}
	// both directions at once: lock ordering must prevent deadlocks, row locks
	// must prevent lost updates
	const each = 20
	errs := make(chan error, 2*each)
	var wg sync.WaitGroup
	for i := 0; i < each; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- s.Transfer(ctx, xfer("alice", "wallet-alice", "wallet-bob", "1")) }()
		go func() { defer wg.Done(); errs <- s.Transfer(ctx, xfer("bob", "wallet-bob", "wallet-alice", "1")) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("transfer failed: %v", err)
		}
	}
	a, b := usd(t, core, "wallet-alice"), usd(t, core, "wallet-bob")
	if !a.Equal(decimal.NewFromInt(100)) || !b.Equal(decimal.NewFromInt(105)) {
		t.Fatalf("balances %s / %s, want 100 / 105", a, b)
	}
	if n := dbtest.Count(t, core, &models.TransferHistory{}); n != 2*each {
		t.Fatalf("history rows = %d, want %d", n, 2*each)
	}
}

func TestConcurrentWithdrawals_NeverOverdraw(t *testing.T) {
	s, core := setup(t)
	// alice has 100: of 30 concurrent withdrawals of 5, exactly 20 may succeed
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Withdraw(ctx, dep("alice", "wallet-alice", "5")) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if b := usd(t, core, "wallet-alice"); ok != 20 || !b.IsZero() {
		t.Fatalf("%d withdrawals succeeded, balance %s; want 20 and 0", ok, b)
	}
}
