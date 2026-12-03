// Package dbtest provides a database for tests.
//
// With T7_TEST_POSTGRES_DSN set (CI does), every test gets a fresh schema in that
// PostgreSQL database, built by the real migrations. Without it, tests fall back
// to in-memory SQLite, which is quick but doesn't check Postgres behaviour
// (row locks, ON CONFLICT, the migrations themselves).
package dbtest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/common/logger"
	"github.com/Template7/common/models"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

// EnvPostgresDsn selects PostgreSQL for tests, e.g.
// postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable
const EnvPostgresDsn = "T7_TEST_POSTGRES_DSN"

// Currencies created for every seeded wallet.
var Currencies = []string{"usd", "ntd", "cny", "jpy"}

// IsPostgres reports whether tests run against PostgreSQL.
func IsPostgres() bool {
	return os.Getenv(EnvPostgresDsn) != ""
}

// New returns a db.Client on a fresh database, plus the raw handle for seeding
// and assertions.
func New(t *testing.T) (db.Client, *gorm.DB) {
	t.Helper()
	log := logger.New("error", "console", "test")
	var core *gorm.DB
	if dsn := os.Getenv(EnvPostgresDsn); dsn != "" {
		core = newPostgres(t, dsn)
	} else {
		core = newSqlite(t)
	}
	return db.New(core, log), core
}

// newPostgres creates a schema just for this test and migrates it.
func newPostgres(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	admin, err := db.Open(dsn, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	schema := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	core, err := db.Open(u.String(), 8, 2)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if sqlDb, err := core.DB(); err == nil {
			_ = sqlDb.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if sqlDb, err := admin.DB(); err == nil {
			_ = sqlDb.Close()
		}
	})

	if _, err := db.Migrate(context.Background(), core); err != nil {
		t.Fatal(fmt.Errorf("migrate: %w", err))
	}
	return core
}

// newSqlite builds the same tables in memory. One connection only: a write made
// outside an open transaction blocks, so tests catch it.
func newSqlite(t *testing.T) *gorm.DB {
	t.Helper()
	core, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormLogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDb, err := core.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDb.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDb.Close() })

	if err := core.AutoMigrate(&models.User{}, &models.Wallet{}, &models.Balance{}, &db.IdempotencyKey{}); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE TABLE deposit_history (id INTEGER PRIMARY KEY, wallet_id TEXT, currency TEXT, amount NUMERIC,
			balance_before NUMERIC, balance_after NUMERIC, note TEXT, created_at DATETIME)`,
		`CREATE TABLE withdraw_history (id INTEGER PRIMARY KEY, wallet_id TEXT, currency TEXT, amount NUMERIC,
			balance_before NUMERIC, balance_after NUMERIC, note TEXT, created_at DATETIME)`,
		`CREATE TABLE transfer_history (id INTEGER PRIMARY KEY, from_wallet_id TEXT, to_wallet_id TEXT, currency TEXT,
			amount NUMERIC, sender_balance_before NUMERIC, sender_balance_after NUMERIC,
			receiver_balance_before NUMERIC, receiver_balance_after NUMERIC, note TEXT, created_at DATETIME)`,
		`CREATE TABLE casbin_rule (id INTEGER PRIMARY KEY AUTOINCREMENT, ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)`,
		`CREATE UNIQUE INDEX idx_casbin_rule ON casbin_rule (ptype, v0, v1, v2, v3, v4, v5)`,
	} {
		if err := core.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	return core
}

// SeedUser creates a user with one wallet holding usd (and zero in the other currencies).
func SeedUser(t *testing.T, core *gorm.DB, userId, walletId string, usd int64) {
	t.Helper()
	if err := core.Create(&models.User{Id: userId, Username: userId, Password: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := core.Create(&models.Wallet{Id: walletId, UserId: userId}).Error; err != nil {
		t.Fatal(err)
	}
	for _, cur := range Currencies {
		amount := decimal.Zero
		if cur == "usd" {
			amount = decimal.NewFromInt(usd)
		}
		b := models.Balance{WalletId: walletId, Money: models.Money{Currency: cur, Amount: amount}}
		if err := core.Create(&b).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// Balance returns the current balance of one wallet in one currency.
func Balance(t *testing.T, core *gorm.DB, walletId, currency string) decimal.Decimal {
	t.Helper()
	var b models.Balance
	if err := core.Where("wallet_id = ? AND currency = ?", walletId, currency).Take(&b).Error; err != nil {
		t.Fatal(err)
	}
	return b.Amount
}

// Count returns the number of rows of model.
func Count(t *testing.T, core *gorm.DB, model interface{}) int64 {
	t.Helper()
	var n int64
	if err := core.Model(model).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
