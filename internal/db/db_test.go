package db_test

import (
	"context"
	"errors"
	"os"
	"testing"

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

func TestCountUnblockedUsers(t *testing.T) {
	c, core := dbtest.New(t)
	u1, _ := dbtest.SeedUser(t, core, "u1", 0)
	u2, _ := dbtest.SeedUser(t, core, "u2", 0)
	if err := c.SetUserStatus(ctx, u2, authV1.AccountStatus_blocked); err != nil {
		t.Fatal(err)
	}
	n, err := c.CountUnblockedUsers(ctx, []string{u1, u2, missing})
	if err != nil || n != 1 {
		t.Fatalf("count = %d, %v; want 1", n, err)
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
