package wallet

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Template7/backend/internal/currency"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	v1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var ctx = context.Background()

// fixture: alice owns aliceW (100 usd), bob owns bobW (5 usd)
type fixture struct {
	s                        Service
	core                     *gorm.DB
	alice, aliceW, bob, bobW string
}

// nowhere is a well-formed wallet id nothing has
const nowhere = "0190a000-0000-7000-8000-000000000000"

func setup(t *testing.T) fixture {
	t.Helper()
	client, core := dbtest.New(t)
	f := fixture{core: core}
	f.alice, f.aliceW = dbtest.SeedUser(t, core, "alice", 100)
	f.bob, f.bobW = dbtest.SeedUser(t, core, "bob", 5)
	ids, _ := idgen.New(0)
	f.s = New(client, ids, logger.New("error", "console", "test"))
	return f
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
	f := setup(t)
	s, core := f.s, f.core

	if err := s.Deposit(ctx, dep(f.alice, f.aliceW, "50")); err != nil {
		t.Fatal(err)
	}
	if err := withdrawNow(s, dep(f.alice, f.aliceW, "30")); err != nil {
		t.Fatal(err)
	}
	if b := usd(t, core, f.aliceW); !b.Equal(decimal.NewFromInt(120)) {
		t.Fatalf("balance = %s, want 120", b)
	}

	h := history(t, s, f.alice, f.aliceW)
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
	f := setup(t)
	s, core := f.s, f.core

	wantCode(t, withdrawNow(s, dep(f.alice, f.aliceW, "101")), t7Error.InsufficientBalance)
	if b := usd(t, core, f.aliceW); !b.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("balance changed to %s", b)
	}
	if n := dbtest.Count(t, core, &models.WithdrawHistory{}); n != 0 {
		t.Fatalf("history rows = %d, want 0", n)
	}
}

func TestTransfer(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core

	if err := s.Transfer(ctx, xfer(f.alice, f.aliceW, f.bobW, "40")); err != nil {
		t.Fatal(err)
	}
	if a, b := usd(t, core, f.aliceW), usd(t, core, f.bobW); !a.Equal(decimal.NewFromInt(60)) || !b.Equal(decimal.NewFromInt(45)) {
		t.Fatalf("balances = %s / %s, want 60 / 45", a, b)
	}

	// the receiver sees it as transferIn
	h := history(t, s, f.bob, f.bobW)
	if len(h) != 1 || h[0].Direction != v1.Direction_transferIn {
		t.Fatalf("receiver history = %v", h)
	}
}

func TestTransfer_Rejections(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core

	cases := []struct {
		name           string
		user, from, to string
		amount         string
		want           *t7Error.Error
	}{
		{"not the owner", f.alice, f.bobW, f.aliceW, "1", t7Error.WalletNotFound},
		{"same wallet", f.alice, f.aliceW, f.aliceW, "1", t7Error.InvalidBody},
		{"unknown receiver", f.alice, f.aliceW, nowhere, "1", t7Error.ReceiverWalletNotFound},
		{"malformed receiver id", f.alice, f.aliceW, "nope", "1", t7Error.ReceiverWalletNotFound},
		{"malformed sender id", f.alice, "nope", f.bobW, "1", t7Error.WalletNotFound},
		{"insufficient", f.alice, f.aliceW, f.bobW, "101", t7Error.InsufficientBalance},
		{"zero amount", f.alice, f.aliceW, f.bobW, "0", t7Error.InvalidBody},
		{"too many decimals", f.alice, f.aliceW, f.bobW, "0.001", t7Error.InvalidBody},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantCode(t, s.Transfer(ctx, xfer(tc.user, tc.from, tc.to, tc.amount)), tc.want)
		})
	}
	if a, b := usd(t, core, f.aliceW), usd(t, core, f.bobW); !a.Equal(decimal.NewFromInt(100)) || !b.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("balances changed: %s / %s", a, b)
	}
}

func TestOtherUsersWalletLooksMissing(t *testing.T) {
	f := setup(t)
	s := f.s

	_, err := s.GetWallet(ctx, f.alice, f.bobW)
	wantCode(t, err, t7Error.WalletNotFound)
	if got, _ := t7Error.ToT7Error(err); got.GetStatus() != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", got.GetStatus())
	}

	wantCode(t, withdrawNow(s, dep(f.alice, f.bobW, "1")), t7Error.WalletNotFound)
	_, err = s.GetBalanceHistory(ctx, f.alice, f.bobW, HistoryQuery{})
	wantCode(t, err, t7Error.WalletNotFound)
	usdCur := v1.Currency_usd
	_, err = s.GetBalanceHistory(ctx, f.alice, f.bobW, HistoryQuery{Currency: &usdCur})
	wantCode(t, err, t7Error.WalletNotFound)
}

func TestAmountAboveMaxInt32StaysPositive(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core

	if err := s.Deposit(ctx, dep(f.alice, f.aliceW, strconv.FormatInt(math.MaxUint32, 10))); err != nil {
		t.Fatal(err)
	}
	want := decimal.NewFromInt(100 + math.MaxUint32)
	if b := usd(t, core, f.aliceW); !b.Equal(want) {
		t.Fatalf("balance = %s, want %s", b, want)
	}
}

func TestGetUserWallets(t *testing.T) {
	f := setup(t)
	s := f.s

	ws, err := s.GetUserWallets(ctx, f.alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].Id != f.aliceW || len(ws[0].Balances) != len(dbtest.Currencies) {
		t.Fatalf("wallets = %v", ws)
	}
}

func TestDeposit_Cents(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core
	if err := s.Deposit(ctx, dep(f.alice, f.aliceW, "0.25")); err != nil {
		t.Fatal(err)
	}
	if b := usd(t, core, f.aliceW); !b.Equal(decimal.RequireFromString("100.25")) {
		t.Fatalf("balance = %s, want 100.25", b)
	}
	jpy := MoneyRequest{UserId: f.alice, WalletId: f.aliceW, Currency: v1.Currency_jpy, Amount: "0.5"}
	wantCode(t, s.Deposit(ctx, jpy), t7Error.InvalidBody)
}

func TestIdempotencyKey(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core

	req := xfer(f.alice, f.aliceW, f.bobW, "10")
	req.IdempotencyKey = "k1"
	for i := 0; i < 3; i++ { // the retries change nothing
		if err := s.Transfer(ctx, req); err != nil {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	if a := usd(t, core, f.aliceW); !a.Equal(decimal.NewFromInt(90)) {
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
	bobReq := dep(f.bob, f.bobW, "1")
	bobReq.IdempotencyKey = "k1"
	if err := s.Deposit(ctx, bobReq); err != nil {
		t.Fatal(err)
	}

	// a failed request doesn't use up its key
	fail := xfer(f.alice, f.aliceW, f.bobW, "1000")
	fail.IdempotencyKey = "k2"
	wantCode(t, s.Transfer(ctx, fail), t7Error.InsufficientBalance)
	fail.Amount = "1"
	if err := s.Transfer(ctx, fail); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
}

func TestGetBalanceHistory_Pages(t *testing.T) {
	f := setup(t)
	s := f.s
	for i := 1; i <= 5; i++ {
		if err := s.Deposit(ctx, dep(f.alice, f.aliceW, strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	jpy := MoneyRequest{UserId: f.alice, WalletId: f.aliceW, Currency: v1.Currency_jpy, Amount: "7"}
	if err := s.Deposit(ctx, jpy); err != nil {
		t.Fatal(err)
	}

	all := func(newest bool) string {
		var amounts []string
		q := HistoryQuery{Limit: 2, Newest: newest}
		for pages := 0; ; pages++ {
			page, err := s.GetBalanceHistory(ctx, f.alice, f.aliceW, q)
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
		return strings.Join(amounts, ",")
	}
	if got := all(false); got != "1,2,3,4,5,7" {
		t.Fatalf("oldest first = %s, want 1,2,3,4,5,7", got)
	}
	if got := all(true); got != "7,5,4,3,2,1" {
		t.Fatalf("newest first = %s, want 7,5,4,3,2,1", got)
	}

	cur := v1.Currency_jpy
	page, err := s.GetBalanceHistory(ctx, f.alice, f.aliceW, HistoryQuery{Currency: &cur})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Amount != "7" || page.NextCursor != "" {
		t.Fatalf("jpy page = %+v, %v", page, err)
	}

	_, err = s.GetBalanceHistory(ctx, f.alice, f.aliceW, HistoryQuery{Cursor: "abc"})
	wantCode(t, err, t7Error.InvalidBody)
}

func TestConcurrentTransfers_NoDeadlockNoLostUpdate(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core
	// bob starts with 5: top up so neither side can run out mid-test
	if err := s.Deposit(ctx, dep(f.bob, f.bobW, "100")); err != nil {
		t.Fatal(err)
	}
	// both directions at once: lock ordering must prevent deadlocks, row locks
	// must prevent lost updates
	const each = 20
	errs := make(chan error, 2*each)
	var wg sync.WaitGroup
	for i := 0; i < each; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- s.Transfer(ctx, xfer(f.alice, f.aliceW, f.bobW, "1")) }()
		go func() { defer wg.Done(); errs <- s.Transfer(ctx, xfer(f.bob, f.bobW, f.aliceW, "1")) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("transfer failed: %v", err)
		}
	}
	a, b := usd(t, core, f.aliceW), usd(t, core, f.bobW)
	if !a.Equal(decimal.NewFromInt(100)) || !b.Equal(decimal.NewFromInt(105)) {
		t.Fatalf("balances %s / %s, want 100 / 105", a, b)
	}
	if n := dbtest.Count(t, core, &models.TransferHistory{}); n != 2*each {
		t.Fatalf("history rows = %d, want %d", n, 2*each)
	}
}

func TestConcurrentWithdrawApprovals_NeverOverdraw(t *testing.T) {
	f := setup(t)
	s, core := f.s, f.core
	// alice has 100: each request of 15 fits on its own, but of 10 approved at
	// once exactly 6 may pass; the others stay pending
	var ids []string
	for i := 0; i < MaxPendingRequests; i++ {
		r, err := s.Request(ctx, models.RequestWithdraw, dep(f.alice, f.aliceW, "15"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strconv.FormatInt(r.Id, 10))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ApproveRequest(ctx, models.RequestWithdraw, theAdmin, id)
			if err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
				return
			}
			wantCode(t, err, t7Error.InsufficientBalance)
		}()
	}
	wg.Wait()
	if b := usd(t, core, f.aliceW); ok != 6 || !b.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("%d withdrawals approved, balance %s; want 6 and 10", ok, b)
	}
	page, _ := s.ListRequests(ctx, RequestQuery{Kind: models.RequestWithdraw, Status: "pending"})
	if len(page.Requests) != 4 {
		t.Fatalf("pending after refused approvals = %d, want 4", len(page.Requests))
	}
}

func TestDeposit_AnyWalletByAdmin(t *testing.T) {
	f := setup(t)
	// deposits are admin-only (route); the admin needn't own the wallet
	admin := "0190a000-0000-7000-8000-0000000ad818"
	if err := f.s.Deposit(ctx, dep(admin, f.bobW, "10")); err != nil {
		t.Fatal(err)
	}
	if b := usd(t, f.core, f.bobW); !b.Equal(decimal.NewFromInt(15)) {
		t.Fatalf("bob = %s, want 15", b)
	}
	wantCode(t, f.s.Deposit(ctx, dep(admin, nowhere, "1")), t7Error.WalletNotFound)
	wantCode(t, f.s.Deposit(ctx, dep(admin, "nope", "1")), t7Error.WalletNotFound)
}

func TestBalanceLimit(t *testing.T) {
	f := setup(t)
	// fill alice up to just below the maximum, in steps of MaxAmount
	room := currency.MaxBalance.Sub(decimal.NewFromInt(100))
	for room.GreaterThanOrEqual(currency.MaxAmount) {
		if err := f.s.Deposit(ctx, dep(f.bob, f.aliceW, currency.MaxAmount.String())); err != nil {
			t.Fatal(err)
		}
		room = room.Sub(currency.MaxAmount)
	}
	// usd has cents: room in cents, and one cent more
	fits := room.Truncate(2)
	wantCode(t, f.s.Deposit(ctx, dep(f.bob, f.aliceW, fits.Add(decimal.New(1, -2)).String())), t7Error.BalanceLimitExceeded)
	if err := f.s.Deposit(ctx, dep(f.bob, f.aliceW, fits.String())); err != nil {
		t.Fatalf("deposit up to the maximum: %v", err)
	}
	before := usd(t, f.core, f.aliceW)
	wantCode(t, f.s.Transfer(ctx, xfer(f.bob, f.bobW, f.aliceW, "5")), t7Error.BalanceLimitExceeded)
	if b := usd(t, f.core, f.aliceW); !b.Equal(before) {
		t.Fatalf("balance changed to %s", b)
	}
	if b := usd(t, f.core, f.bobW); !b.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("bob = %s, want 5", b)
	}
}

func TestTransfer_ReceiverMustBeActivated(t *testing.T) {
	for _, status := range []authV1.AccountStatus{authV1.AccountStatus_blocked, authV1.AccountStatus_initialized} {
		f := setup(t)
		f.core.Model(&models.User{}).Where("id = ?", f.bob).Update("status", status)

		wantCode(t, f.s.Transfer(ctx, xfer(f.alice, f.aliceW, f.bobW, "10")), t7Error.ReceiverNotActive)
		if got := usd(t, f.core, f.aliceW); !got.Equal(decimal.NewFromInt(100)) {
			t.Fatalf("%v: sender balance = %s, want unchanged", status, got)
		}
	}
}

func TestDeposit_IsAudited(t *testing.T) {
	f := setup(t)
	const admin = "0190a000-0000-7000-8000-0000000ad818"
	req := dep(admin, f.bobW, "12.5")
	req.IdempotencyKey = "k1"
	if err := f.s.Deposit(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Deposit(ctx, req); err != nil { // replay: no second entry
		t.Fatal(err)
	}
	wantCode(t, f.s.Deposit(ctx, dep(admin, nowhere, "1")), t7Error.WalletNotFound)

	var rows []struct{ ActorId, Action, TargetId, Currency, Amount string }
	f.core.Raw(`SELECT actor_id, action, target_id, detail->>'currency' AS currency, detail->>'amount' AS amount FROM audit_log`).Scan(&rows)
	if len(rows) != 1 || rows[0].ActorId != admin || rows[0].Action != "wallet.deposit" ||
		rows[0].TargetId != f.bobW || rows[0].Currency != "usd" || rows[0].Amount != "12.5" {
		t.Fatalf("audit log = %+v", rows)
	}
}

const theAdmin = "0190a000-0000-7000-8000-0000000ad818"

// withdrawNow asks for a withdrawal and has the admin approve it.
func withdrawNow(s Service, req MoneyRequest) error {
	r, err := s.Request(ctx, models.RequestWithdraw, req)
	if err != nil {
		return err
	}
	_, err = s.ApproveRequest(ctx, models.RequestWithdraw, theAdmin, strconv.FormatInt(r.Id, 10))
	return err
}

func ask(user, wallet, amount string) MoneyRequest {
	return MoneyRequest{UserId: user, WalletId: wallet, Currency: v1.Currency_usd, Amount: amount, Note: "ref 1"}
}

func TestWalletRequest_DepositApproveAddsMoneyOnce(t *testing.T) {
	f := setup(t)
	r, err := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "20.5"))
	if err != nil || r.Status != "pending" || r.Id == 0 {
		t.Fatalf("request = %+v, %v", r, err)
	}
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("balance moved before approval: %s", got)
	}

	id := strconv.FormatInt(r.Id, 10)
	done, err := f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, id)
	if err != nil || done.Status != "approved" || *done.ReviewedBy != theAdmin || done.HistoryId == nil || done.ReviewedAt == nil {
		t.Fatalf("approve = %+v, %v", done, err)
	}
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.RequireFromString("25.5")) {
		t.Fatalf("balance = %s, want 25.5", got)
	}
	h := history(t, f.s, f.bob, f.bobW)
	if len(h) != 1 || h[0].Id != uint64(*done.HistoryId) || h[0].Note != "ref 1" {
		t.Fatalf("history = %+v", h)
	}

	// a request changes once: approving again, rejecting or cancelling is refused
	_, err = f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, id)
	wantCode(t, err, t7Error.RequestNotPending)
	_, err = f.s.RejectRequest(ctx, models.RequestDeposit, theAdmin, id, "")
	wantCode(t, err, t7Error.RequestNotPending)
	_, err = f.s.CancelRequest(ctx, models.RequestDeposit, f.bob, id)
	wantCode(t, err, t7Error.RequestNotPending)
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.RequireFromString("25.5")) {
		t.Fatalf("balance = %s after repeats", got)
	}

	var audits []struct{ Action, ActorId, RequestId string }
	f.core.Raw(`SELECT action, actor_id, detail->>'requestId' AS request_id FROM audit_log`).Scan(&audits)
	if len(audits) != 1 || audits[0].Action != "wallet.deposit" || audits[0].ActorId != theAdmin || audits[0].RequestId != id {
		t.Fatalf("audit = %+v", audits)
	}
}

func TestWalletRequest_DepositConcurrentApprovalsDepositOnce(t *testing.T) {
	f := setup(t)
	r, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "10"))
	id := strconv.FormatInt(r.Id, 10)

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, id)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		} else {
			wantCode(t, err, t7Error.RequestNotPending)
		}
	}
	if ok != 1 {
		t.Fatalf("%d approvals passed, want 1", ok)
	}
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.NewFromInt(15)) {
		t.Fatalf("balance = %s, want 15", got)
	}
}

func TestWalletRequest_DepositRejectAndCancel(t *testing.T) {
	f := setup(t)
	r1, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "10"))
	r2, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "11"))

	rej, err := f.s.RejectRequest(ctx, models.RequestDeposit, theAdmin, strconv.FormatInt(r1.Id, 10), "no matching transfer")
	if err != nil || rej.Status != "rejected" || rej.ReviewNote != "no matching transfer" {
		t.Fatalf("reject = %+v, %v", rej, err)
	}
	// only the owner can cancel; someone else's request looks missing
	_, err = f.s.CancelRequest(ctx, models.RequestDeposit, f.alice, strconv.FormatInt(r2.Id, 10))
	wantCode(t, err, t7Error.RequestNotFound)
	can, err := f.s.CancelRequest(ctx, models.RequestDeposit, f.bob, strconv.FormatInt(r2.Id, 10))
	if err != nil || can.Status != "cancelled" || can.ReviewedBy != nil {
		t.Fatalf("cancel = %+v, %v", can, err)
	}
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("balance = %s, want unchanged 5", got)
	}
	var actions []string
	f.core.Raw(`SELECT action FROM audit_log`).Scan(&actions)
	if len(actions) != 1 || actions[0] != "deposit.reject" {
		t.Fatalf("audit = %v", actions)
	}

	for _, id := range []string{"", "abc", "-1", "999"} {
		_, err := f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, id)
		wantCode(t, err, t7Error.RequestNotFound)
	}
	_, err = f.s.RejectRequest(ctx, models.RequestDeposit, theAdmin, strconv.FormatInt(r1.Id, 10), strings.Repeat("x", 256))
	wantCode(t, err, t7Error.InvalidBody)
}

func TestWalletRequest_DepositRules(t *testing.T) {
	f := setup(t)
	// only into your own wallet, valid amounts
	_, err := f.s.Request(ctx, models.RequestDeposit, ask(f.alice, f.bobW, "1"))
	wantCode(t, err, t7Error.WalletNotFound)
	_, err = f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "0"))
	wantCode(t, err, t7Error.InvalidBody)
	_, err = f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "1.001"))
	wantCode(t, err, t7Error.InvalidBody)

	// at most MaxPendingRequests waiting
	for i := 0; i < MaxPendingRequests; i++ {
		if _, err := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "1")); err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "1"))
	wantCode(t, err, t7Error.TooManyPendingRequests)

	// the balance cap is checked at approval
	f.core.Exec(`UPDATE balance SET amount = ? WHERE wallet_id = ? AND currency = 'usd'`, currency.MaxBalance.String(), f.aliceW)
	r, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.alice, f.aliceW, "1"))
	_, err = f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, strconv.FormatInt(r.Id, 10))
	wantCode(t, err, t7Error.BalanceLimitExceeded)
	page, _ := f.s.ListRequests(ctx, RequestQuery{Kind: models.RequestDeposit, UserId: f.alice})
	if len(page.Requests) != 1 || page.Requests[0].Status != "pending" {
		t.Fatalf("a refused approval must leave the request pending: %+v", page.Requests)
	}
}

func TestWalletRequest_DepositList(t *testing.T) {
	f := setup(t)
	var ids []int64
	for i := 0; i < 3; i++ {
		r, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "1"))
		ids = append(ids, r.Id)
	}
	a, _ := f.s.Request(ctx, models.RequestDeposit, ask(f.alice, f.aliceW, "1"))
	_, _ = f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, strconv.FormatInt(ids[0], 10))

	first, err := f.s.ListRequests(ctx, RequestQuery{Kind: models.RequestDeposit, UserId: f.bob, Limit: 2})
	if err != nil || len(first.Requests) != 2 || first.Requests[0].Id != ids[2] || first.NextCursor == "" {
		t.Fatalf("bob page 1 = %+v, %v", first, err)
	}
	rest, _ := f.s.ListRequests(ctx, RequestQuery{Kind: models.RequestDeposit, UserId: f.bob, Cursor: first.NextCursor, Limit: 2})
	if len(rest.Requests) != 1 || rest.Requests[0].Id != ids[0] || rest.NextCursor != "" {
		t.Fatalf("bob page 2 = %+v", rest)
	}
	pending, _ := f.s.ListRequests(ctx, RequestQuery{Kind: models.RequestDeposit, Status: "pending"})
	if len(pending.Requests) != 3 || pending.Requests[0].Id != a.Id {
		t.Fatalf("pending = %+v", pending.Requests)
	}
	for _, q := range []RequestQuery{{Kind: models.RequestDeposit, Status: "done"}, {Kind: models.RequestDeposit, UserId: "nope"}, {Kind: "loan"}, {Kind: models.RequestDeposit, Cursor: "x"}} {
		_, err := f.s.ListRequests(ctx, q)
		wantCode(t, err, t7Error.InvalidBody)
	}
}

func TestWalletRequest_Withdraw(t *testing.T) {
	f := setup(t)
	// more than the balance is refused at once
	_, err := f.s.Request(ctx, models.RequestWithdraw, ask(f.bob, f.bobW, "6"))
	wantCode(t, err, t7Error.InsufficientBalance)

	r, err := f.s.Request(ctx, models.RequestWithdraw, ask(f.bob, f.bobW, "4"))
	if err != nil || r.Kind != "withdraw" || r.Status != "pending" {
		t.Fatalf("request = %+v, %v", r, err)
	}
	if got := usd(t, f.core, f.bobW); !got.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("balance moved before approval: %s", got)
	}
	id := strconv.FormatInt(r.Id, 10)

	// a request is only found under its own kind
	_, err = f.s.ApproveRequest(ctx, models.RequestDeposit, theAdmin, id)
	wantCode(t, err, t7Error.RequestNotFound)

	// spent meanwhile: the approval is refused and the request stays pending
	if err := f.s.Transfer(ctx, xfer(f.bob, f.bobW, f.aliceW, "2")); err != nil {
		t.Fatal(err)
	}
	_, err = f.s.ApproveRequest(ctx, models.RequestWithdraw, theAdmin, id)
	wantCode(t, err, t7Error.InsufficientBalance)
	_, err = f.s.RejectRequest(ctx, models.RequestWithdraw, theAdmin, id, "not enough left")
	if err != nil {
		t.Fatal(err)
	}

	r, _ = f.s.Request(ctx, models.RequestWithdraw, ask(f.bob, f.bobW, "3"))
	done, err := f.s.ApproveRequest(ctx, models.RequestWithdraw, theAdmin, strconv.FormatInt(r.Id, 10))
	if err != nil || done.Status != "approved" || done.HistoryId == nil {
		t.Fatalf("approve = %+v, %v", done, err)
	}
	if got := usd(t, f.core, f.bobW); !got.IsZero() {
		t.Fatalf("balance = %s, want 0", got)
	}
	var actions []string
	f.core.Raw(`SELECT action FROM audit_log ORDER BY id`).Scan(&actions)
	if strings.Join(actions, ",") != "withdraw.reject,wallet.withdraw" {
		t.Fatalf("audit = %v", actions)
	}

	// each kind has its own pending limit
	for i := 0; i < MaxPendingRequests; i++ {
		if _, err := f.s.Request(ctx, models.RequestDeposit, ask(f.bob, f.bobW, "1")); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.Deposit(ctx, dep(theAdmin, f.bobW, "1")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Request(ctx, models.RequestWithdraw, ask(f.bob, f.bobW, "1")); err != nil {
		t.Fatalf("withdraw request with 10 deposits pending: %v", err)
	}
}
