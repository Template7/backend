package db_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/db/dbtest"
	"github.com/Template7/backend/internal/models"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/shopspring/decimal"
)

var ctx = context.Background()

// missing is a well-formed id nothing has
const missing = "0190a000-0000-7000-8000-000000000000"

func TestTransaction_RollsBackOnError(t *testing.T) {
	c, core := dbtest.New(t)
	_, w1 := dbtest.SeedUser(t, core, "u1", 100)

	boom := errors.New("boom")
	err := c.Transaction(ctx, func(tx db.Client) error {
		if err := tx.AddBalance(ctx, w1, "usd", decimal.NewFromInt(-30)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	if b := dbtest.Balance(t, core, w1, "usd"); !b.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("balance = %s, want 100 after rollback", b)
	}
}

func TestLockBalances(t *testing.T) {
	c, core := dbtest.New(t)
	_, w1 := dbtest.SeedUser(t, core, "u1", 100)
	_, w2 := dbtest.SeedUser(t, core, "u2", 5)

	var got map[string]decimal.Decimal
	err := c.Transaction(ctx, func(tx db.Client) (err error) {
		got, err = tx.LockBalances(ctx, []string{w2, w1, missing}, "usd")
		return
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[w1].Equal(decimal.NewFromInt(100)) || !got[w2].Equal(decimal.NewFromInt(5)) {
		t.Fatalf("got %v", got)
	}
}

func TestAddBalance_UnknownWalletIsNotFound(t *testing.T) {
	c, _ := dbtest.New(t)
	if err := c.AddBalance(ctx, missing, "usd", decimal.NewFromInt(1)); !db.IsNotFound(err) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestCreateWallet_CreatesZeroBalances(t *testing.T) {
	c, core := dbtest.New(t)
	userId := db.NewId()
	if err := c.CreateUser(ctx, models.User{Id: userId, Username: "u1", Password: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateWallet(ctx, models.Wallet{Id: db.NewId(), UserId: userId}, dbtest.Currencies); err != nil {
		t.Fatal(err)
	}
	if n := dbtest.Count(t, core, &models.Balance{}); n != int64(len(dbtest.Currencies)) {
		t.Fatalf("balances = %d", n)
	}
}

func TestCreateUser_DuplicateUsername(t *testing.T) {
	c, _ := dbtest.New(t)
	if err := c.CreateUser(ctx, models.User{Id: db.NewId(), Username: "same", Password: "x"}); err != nil {
		t.Fatal(err)
	}
	err := c.CreateUser(ctx, models.User{Id: db.NewId(), Username: "same", Password: "x"})
	if !db.IsDuplicate(err) {
		t.Fatalf("want duplicate, got %v", err)
	}
}

func TestDeleteUser_RemovesUserWalletAndBalances(t *testing.T) {
	c, core := dbtest.New(t)
	u1, _ := dbtest.SeedUser(t, core, "u1", 0)
	dbtest.SeedUser(t, core, "u2", 10)

	if err := c.DeleteUser(ctx, u1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := dbtest.Count(t, core, &models.User{}); n != 1 {
		t.Fatalf("users left = %d, want 1", n)
	}
	if n := dbtest.Count(t, core, &models.Wallet{}); n != 1 {
		t.Fatalf("wallets left = %d, want 1", n)
	}
	if n := dbtest.Count(t, core, &models.Balance{}); n != int64(len(dbtest.Currencies)) {
		t.Fatalf("balances left = %d", n)
	}
}

func TestDeleteUser_RefusedWhileWalletHoldsMoney(t *testing.T) {
	c, core := dbtest.New(t)
	u1, w1 := dbtest.SeedUser(t, core, "u1", 10)

	if err := c.DeleteUser(ctx, u1); !errors.Is(err, db.ErrWalletNotEmpty) {
		t.Fatalf("want ErrWalletNotEmpty, got %v", err)
	}
	if n := dbtest.Count(t, core, &models.User{}); n != 1 {
		t.Fatal("nothing may be deleted")
	}
	if b := dbtest.Balance(t, core, w1, "usd"); !b.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("balance = %s, want 10", b)
	}
}

func TestDeleteUser_WithoutWallet(t *testing.T) {
	c, core := dbtest.New(t)
	userId := db.NewId()
	if err := core.Create(&models.User{Id: userId, Username: "u1", Password: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteUser(ctx, userId); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if n := dbtest.Count(t, core, &models.User{}); n != 0 {
		t.Fatal("user without wallet must be deleted too")
	}
}

func TestDeleteUser_NotFound(t *testing.T) {
	c, _ := dbtest.New(t)
	if err := c.DeleteUser(ctx, missing); !db.IsNotFound(err) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestHasUserWithRole(t *testing.T) {
	c, core := dbtest.New(t)
	if ok, err := c.HasUserWithRole(ctx, "admin"); err != nil || ok {
		t.Fatalf("empty: %v, %v", ok, err)
	}
	core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, 'user')`, db.NewId())
	if ok, _ := c.HasUserWithRole(ctx, "admin"); ok {
		t.Fatal("only a user exists")
	}
	core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, 'admin')`, db.NewId())
	if ok, err := c.HasUserWithRole(ctx, "admin"); err != nil || !ok {
		t.Fatalf("admin: %v, %v", ok, err)
	}
}

func TestGetUserWithRole(t *testing.T) {
	c, core := dbtest.New(t)
	u, _ := dbtest.SeedUser(t, core, "u", 0)
	core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, 'user')`, u)
	if _, err := c.GetUserWithRole(ctx, "admin"); !db.IsNotFound(err) {
		t.Fatalf("no admin: want not found, got %v", err)
	}
	a, _ := dbtest.SeedUser(t, core, "a", 0)
	core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, 'admin')`, a)
	if got, err := c.GetUserWithRole(ctx, "admin"); err != nil || got.Id != a {
		t.Fatalf("admin = %+v, %v; want %s", got, err, a)
	}
}

func TestLockWalletOwnerStatus(t *testing.T) {
	c, core := dbtest.New(t)
	_, w := dbtest.SeedUser(t, core, "u", 0)
	err := c.Transaction(ctx, func(tx db.Client) error {
		st, err := tx.LockWalletOwnerStatus(ctx, w)
		if err != nil || st != authV1.AccountStatus_activated {
			t.Fatalf("status = %v, %v", st, err)
		}
		if _, err := tx.LockWalletOwnerStatus(ctx, missing); !db.IsNotFound(err) {
			t.Fatalf("want not found, got %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAuditLog_NewestFirstWithFilters(t *testing.T) {
	c, _ := dbtest.New(t)
	actorA, actorB, target := db.NewId(), db.NewId(), db.NewId()
	for _, e := range []models.AuditLog{
		{ActorId: actorA, Action: "user.status", TargetId: target, Detail: []byte(`{"status":"blocked"}`)},
		{ActorId: actorB, Action: "user.activate", TargetId: target},
		{ActorId: actorA, Action: "user.delete", TargetId: db.NewId()},
	} {
		if err := c.CreateAuditLog(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	all, err := c.ListAuditLog(ctx, db.AuditFilter{Limit: 10})
	if err != nil || len(all) != 3 || all[0].Action != "user.delete" || all[2].Action != "user.status" {
		t.Fatalf("all = %+v, %v", all, err)
	}
	if string(all[1].Detail) != "{}" || string(all[2].Detail) != `{"status": "blocked"}` || all[0].CreatedAt.IsZero() {
		t.Fatalf("detail/created_at not stored: %+v", all)
	}
	older, _ := c.ListAuditLog(ctx, db.AuditFilter{BeforeId: all[0].Id, Limit: 1})
	if len(older) != 1 || older[0].Id != all[1].Id {
		t.Fatalf("page after newest = %+v", older)
	}
	byA, _ := c.ListAuditLog(ctx, db.AuditFilter{ActorId: actorA, Limit: 10})
	aboutTarget, _ := c.ListAuditLog(ctx, db.AuditFilter{TargetId: target, Limit: 10})
	if len(byA) != 2 || len(aboutTarget) != 2 {
		t.Fatalf("by actor = %d, about target = %d; want 2, 2", len(byA), len(aboutTarget))
	}
}

func TestIsId(t *testing.T) {
	for s, want := range map[string]bool{
		db.NewId():                               true,
		missing:                                  true,
		"":                                       false,
		"wallet-1":                               false,
		"0190a0000000700080000000000000000":      false,
		"{0190a000-0000-7000-8000-000000000000}": false,
	} {
		if got := db.IsId(s); got != want {
			t.Errorf("IsId(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestNewId_IsTimeOrdered(t *testing.T) {
	a, b := db.NewId(), db.NewId()
	if a >= b {
		t.Fatalf("%s then %s: ids must sort in creation order", a, b)
	}
}

func TestMigrate_IsIdempotent(t *testing.T) {
	_, core := dbtest.New(t) // already migrated
	applied, err := db.Migrate(ctx, core)
	if err != nil || len(applied) != 0 {
		t.Fatalf("second run applied %v, %v; want nothing", applied, err)
	}
}

// TestMigrate_UuidIdsKeepData runs 0002 on a database with rows from 0001.
func TestMigrate_UuidIdsKeepData(t *testing.T) {
	core := dbtest.NewEmpty(t)
	init, err := os.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	userId, walletId := db.NewId(), db.NewId()
	for _, q := range []string{
		string(init),
		`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`,
		`INSERT INTO schema_migrations (version) VALUES ('0001_init')`,
		`INSERT INTO "user" (id, username, password) VALUES ('` + userId + `', 'u1', 'x')`,
		`INSERT INTO wallet (id, user_id) VALUES ('` + walletId + `', '` + userId + `')`,
		`INSERT INTO balance (wallet_id, currency, amount) VALUES ('` + walletId + `', 'usd', 7)`,
		`INSERT INTO deposit_history (id, wallet_id, currency, amount, balance_before, balance_after) VALUES (1, '` + walletId + `', 'usd', 7, 0, 7)`,
	} {
		if err := core.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	applied, err := db.Migrate(ctx, core)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) == 0 || applied[0] != "0002_uuid_ids" {
		t.Fatalf("applied %v", applied)
	}
	if b := dbtest.Balance(t, core, walletId, "usd"); !b.Equal(decimal.NewFromInt(7)) {
		t.Fatalf("balance = %s, want 7", b)
	}
	var colType string
	core.Raw(`SELECT data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'wallet' AND column_name = 'user_id'`).Scan(&colType)
	if colType != "uuid" {
		t.Fatalf("wallet.user_id is %q, want uuid", colType)
	}
	// the foreign keys are back
	if err := core.Exec(`INSERT INTO wallet (id, user_id) VALUES (?, ?)`, db.NewId(), missing).Error; err == nil {
		t.Fatal("wallet of a missing user was accepted")
	}
}

func TestBalanceCantGoNegative(t *testing.T) {
	c, core := dbtest.New(t)
	_, w1 := dbtest.SeedUser(t, core, "u1", 5)
	if err := c.AddBalance(ctx, w1, "usd", decimal.NewFromInt(-6)); err == nil {
		t.Fatal("balance went negative")
	}
}

func TestListUsers_PagesInCreationOrder(t *testing.T) {
	c, _ := dbtest.New(t)
	var want []string
	for _, name := range []string{"a", "b", "c"} {
		id := db.NewId()
		if err := c.CreateUser(ctx, models.User{Id: id, Username: name, Password: "x"}); err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}
	first, err := c.ListUsers(ctx, "", 2)
	if err != nil || len(first) != 2 || first[0].Id != want[0] || first[1].Id != want[1] {
		t.Fatalf("first page = %v, %v", first, err)
	}
	rest, err := c.ListUsers(ctx, first[1].Id, 2)
	if err != nil || len(rest) != 1 || rest[0].Id != want[2] {
		t.Fatalf("second page = %v, %v", rest, err)
	}
}

func TestDeleteUser_CancelsPendingWalletRequests(t *testing.T) {
	c, core := dbtest.New(t)
	u, w := dbtest.SeedUser(t, core, "u", 0)
	for i, st := range []string{models.RequestPending, models.RequestRejected} {
		if err := c.CreateWalletRequest(ctx, models.WalletRequest{
			Id: int64(i + 1), Kind: models.RequestWithdraw, UserId: u, WalletId: w, Currency: "usd", Amount: decimal.NewFromInt(1), Status: st,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.DeleteUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	rows, _ := c.ListWalletRequests(ctx, db.WalletRequestFilter{Kind: models.RequestWithdraw, UserId: u, Limit: 10})
	if len(rows) != 2 || rows[0].Status != models.RequestRejected || rows[1].Status != models.RequestCancelled || rows[1].ReviewedAt == nil {
		t.Fatalf("requests after delete = %+v", rows)
	}
}

func TestDashboardQueries(t *testing.T) {
	c, core := dbtest.New(t)
	alice, aliceWallet := dbtest.SeedUser(t, core, "alice", 100)
	_, bobWallet := dbtest.SeedUser(t, core, "bob", 0)
	admin, _ := dbtest.SeedUser(t, core, "root", 7)
	if err := core.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', ?, 'admin')`, admin).Error; err != nil {
		t.Fatal(err)
	}
	if err := c.SetUserStatus(ctx, alice, authV1.AccountStatus_blocked); err != nil {
		t.Fatal(err)
	}

	byStatus, err := c.CountUsersByStatus(ctx)
	if err != nil || byStatus[authV1.AccountStatus_activated] != 1 || byStatus[authV1.AccountStatus_blocked] != 1 || len(byStatus) != 2 {
		t.Fatalf("users by status = %v, %v (admin must not count)", byStatus, err)
	}

	bal, err := c.SumBalances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bal {
		if b.Currency == "usd" && (b.Count != 2 || !b.Amount.Equal(decimal.NewFromInt(107))) {
			t.Fatalf("usd total = %+v", b)
		}
	}

	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1)
	mustCreate := func(v interface{}) {
		if err := core.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	mustCreate(&models.DepositHistory{Id: 1, WalletId: aliceWallet, Currency: "usd", Amount: decimal.NewFromInt(10), CreatedAt: now})
	mustCreate(&models.DepositHistory{Id: 2, WalletId: aliceWallet, Currency: "usd", Amount: decimal.NewFromInt(5), CreatedAt: now})
	mustCreate(&models.WithdrawHistory{Id: 3, WalletId: aliceWallet, Currency: "jpy", Amount: decimal.NewFromInt(300), CreatedAt: yesterday})
	mustCreate(&models.TransferHistory{Id: 4, FromWalletId: aliceWallet, ToWalletId: bobWallet, Currency: "usd", Amount: decimal.NewFromInt(1), CreatedAt: now.AddDate(0, 0, -10)})
	mustCreate(&models.WalletRequest{Id: 5, Kind: models.RequestDeposit, UserId: alice, WalletId: aliceWallet, Currency: "usd", Amount: decimal.NewFromInt(9), Status: models.RequestPending})
	mustCreate(&models.WalletRequest{Id: 6, Kind: models.RequestDeposit, UserId: alice, WalletId: aliceWallet, Currency: "usd", Amount: decimal.NewFromInt(4), Status: models.RequestRejected})
	mustCreate(&models.WalletRequest{Id: 7, Kind: models.RequestWithdraw, UserId: alice, WalletId: aliceWallet, Currency: "usd", Amount: decimal.NewFromInt(2), Status: models.RequestPending})

	pending, err := c.SumPendingWalletRequests(ctx, models.RequestDeposit)
	if err != nil || len(pending) != 1 || pending[0].Count != 1 || !pending[0].Amount.Equal(decimal.NewFromInt(9)) {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	from := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.UTC)
	flows, err := c.DailyFlows(ctx, from, from.AddDate(0, 0, 2))
	if err != nil {
		t.Fatal(err)
	}
	want := []models.DailyFlow{
		{Day: yesterday.Format("2006-01-02"), Kind: "withdraw", Currency: "jpy", Count: 1, Amount: decimal.NewFromInt(300)},
		{Day: now.Format("2006-01-02"), Kind: "deposit", Currency: "usd", Count: 2, Amount: decimal.NewFromInt(15)},
	}
	if len(flows) != len(want) {
		t.Fatalf("flows = %+v (the old transfer is out of range)", flows)
	}
	for i := range want {
		if flows[i].Day != want[i].Day || flows[i].Kind != want[i].Kind || flows[i].Currency != want[i].Currency ||
			flows[i].Count != want[i].Count || !flows[i].Amount.Equal(want[i].Amount) {
			t.Fatalf("flow %d = %+v, want %+v", i, flows[i], want[i])
		}
	}

	newUsers, err := c.DailyNewUsers(ctx, from, from.AddDate(0, 0, 2))
	if err != nil || len(newUsers) != 1 || newUsers[0].Count != 2 || newUsers[0].Day != now.Format("2006-01-02") {
		t.Fatalf("new users = %+v, %v", newUsers, err)
	}
}

func TestDSN_SetsTimeouts(t *testing.T) {
	dsn := db.PostgresConfig{Host: "h", Port: 5432, User: "u", Name: "n",
		StatementTimeout: 10 * time.Second, LockTimeout: 5 * time.Second}.DSN()
	if !strings.Contains(dsn, "statement_timeout=10000") || !strings.Contains(dsn, "lock_timeout=5000") {
		t.Fatalf("dsn = %s", dsn)
	}
	if dsn := (db.PostgresConfig{Host: "h", Port: 5432}).DSN(); strings.Contains(dsn, "timeout") {
		t.Fatalf("no timeouts configured, dsn = %s", dsn)
	}
}

func TestStatementTimeout_StopsSlowQueries(t *testing.T) {
	core := dbtest.OpenEmpty(t, 1, url.Values{"statement_timeout": {"200"}})
	start := time.Now()
	err := core.Exec("SELECT pg_sleep(2)").Error
	if err == nil || !strings.Contains(err.Error(), "statement timeout") {
		t.Fatalf("err = %v, want a statement timeout", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}

// Migrations lift the timeouts while they run, then the connection gets its
// own settings back.
func TestMigrate_LiftsAndRestoresTimeouts(t *testing.T) {
	// one connection, so the one Migrate used is the one checked after
	core := dbtest.OpenEmpty(t, 1, url.Values{"statement_timeout": {"7000"}, "lock_timeout": {"3000"}})
	if _, err := db.Migrate(ctx, core); err != nil {
		t.Fatal(err)
	}
	var st, lt string
	if err := core.Raw("SHOW statement_timeout").Scan(&st).Error; err != nil {
		t.Fatal(err)
	}
	if err := core.Raw("SHOW lock_timeout").Scan(&lt).Error; err != nil {
		t.Fatal(err)
	}
	if st != "7s" || lt != "3s" {
		t.Fatalf("after migrate: statement_timeout %s, lock_timeout %s; want 7s, 3s", st, lt)
	}
}
