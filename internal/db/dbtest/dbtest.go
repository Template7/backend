// Package dbtest provides a PostgreSQL database for tests.
//
// With T7_TEST_POSTGRES_DSN set (CI does), that server is used. Otherwise one
// throwaway postgres:18-alpine container is started per test binary
// (testcontainers; needs Docker) and removed when the tests end. Either way,
// every test gets its own schema, built by the real migrations.
package dbtest

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/models"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"gorm.io/gorm"
)

// EnvPostgresDsn names an existing server to test against, e.g.
// postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable
const EnvPostgresDsn = "T7_TEST_POSTGRES_DSN"

const image = "postgres:18-alpine"

// Currencies created for every seeded wallet.
var Currencies = []string{"usd", "ntd", "cny", "jpy"}

var server struct {
	once sync.Once
	dsn  string
	err  error
}

// serverDsn returns the DSN of the test server, starting a container the first
// time if no server is configured.
func serverDsn(t *testing.T) string {
	t.Helper()
	if dsn := os.Getenv(EnvPostgresDsn); dsn != "" {
		return dsn
	}
	server.once.Do(func() {
		// not tied to t: the container serves every test of this binary and is
		// removed by testcontainers' reaper when the process exits
		ctx := context.Background()
		tclog.SetDefault(tclog.NewNoopLogger()) // its progress lines drown the test output
		c, err := postgres.Run(ctx, image,
			postgres.WithDatabase("t7"),
			postgres.WithUsername("t7"),
			postgres.WithPassword("t7"),
			postgres.BasicWaitStrategies(),
		)
		if err != nil {
			server.err = fmt.Errorf("start %s (Docker needed, or set %s): %w", image, EnvPostgresDsn, err)
			return
		}
		server.dsn, server.err = c.ConnectionString(ctx, "sslmode=disable")
	})
	if server.err != nil {
		t.Fatal(server.err)
	}
	return server.dsn
}

// New returns a db.Client on a fresh, migrated schema, plus the raw handle for
// seeding and assertions.
func New(t *testing.T) (db.Client, *gorm.DB) {
	t.Helper()
	core := newSchema(t, serverDsn(t))
	return db.New(core, logger.New("error", "console", "test")), core
}

// OpenEmpty opens a pool of maxConns on a fresh, empty schema with extra DSN
// parameters (e.g. session settings such as statement_timeout).
func OpenEmpty(t *testing.T, maxConns int, params url.Values) *gorm.DB {
	t.Helper()
	dsn := serverDsn(t)
	admin, err := db.Open(dsn, 1, 1)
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
	for k, v := range params {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	core, err := db.Open(u.String(), maxConns, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDb, err := core.DB(); err == nil {
			_ = sqlDb.Close()
		}
		_ = admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error
		if sqlDb, err := admin.DB(); err == nil {
			_ = sqlDb.Close()
		}
	})
	return core
}

// NewEmpty returns a fresh schema without migrations (for migration tests).
func NewEmpty(t *testing.T) *gorm.DB {
	t.Helper()
	return emptySchema(t, serverDsn(t))
}

// newSchema creates a schema just for this test and migrates it.
func newSchema(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	core := emptySchema(t, dsn)
	if _, err := db.Migrate(context.Background(), core); err != nil {
		t.Fatal(fmt.Errorf("migrate: %w", err))
	}
	return core
}

func emptySchema(t *testing.T, dsn string) *gorm.DB {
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
	return core
}

// SeedUser creates an activated user with one wallet holding usd (and zero in the other
// currencies) and returns their ids.
func SeedUser(t *testing.T, core *gorm.DB, username string, usd int64) (userId, walletId string) {
	t.Helper()
	userId, walletId = uuid.NewString(), uuid.NewString()
	if err := core.Create(&models.User{Id: userId, Username: username, Password: "x", Status: authV1.AccountStatus_activated}).Error; err != nil {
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
	return userId, walletId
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
