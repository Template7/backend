package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

// PostgresConfig is what Connect needs.
type PostgresConfig struct {
	Host, User, Password, Name, SslMode string
	Port, MaxConns, MinConns            int
	// SearchPath optionally sets the schema (tests use one schema per test).
	SearchPath string
	// StatementTimeout and LockTimeout cap one statement and one wait for a
	// row or table lock, so a stuck query can't hold a pool connection for
	// ever; 0 means no limit. Migrations lift both.
	StatementTimeout, LockTimeout time.Duration
}

// DSN builds the connection URL. Never log it: it contains the password.
func (c PostgresConfig) DSN() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   c.Host + ":" + strconv.Itoa(c.Port),
		Path:   "/" + c.Name,
	}
	q := url.Values{}
	sslMode := c.SslMode
	if sslMode == "" {
		sslMode = "disable"
	}
	q.Set("sslmode", sslMode)
	q.Set("TimeZone", "UTC")
	if c.SearchPath != "" {
		q.Set("search_path", c.SearchPath)
	}
	// unknown parameters are sent to the server as session settings
	if c.StatementTimeout > 0 {
		q.Set("statement_timeout", strconv.FormatInt(c.StatementTimeout.Milliseconds(), 10))
	}
	if c.LockTimeout > 0 {
		q.Set("lock_timeout", strconv.FormatInt(c.LockTimeout.Milliseconds(), 10))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Connect opens a pool to PostgreSQL and checks it answers. Errors never
// include the DSN.
func Connect(c PostgresConfig) (*gorm.DB, error) {
	return Open(c.DSN(), c.MaxConns, c.MinConns)
}

// Open connects with a DSN (Connect builds one from config).
func Open(dsn string, maxConns, minConns int) (*gorm.DB, error) {
	core, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:         gormLogger.Discard, // errors are returned and logged by callers
		TranslateError: true,               // unique violations -> gorm.ErrDuplicatedKey
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", redact(err, dsn))
	}
	sqlDb, err := core.DB()
	if err != nil {
		return nil, err
	}
	if maxConns > 0 {
		sqlDb.SetMaxOpenConns(maxConns)
	}
	if minConns > 0 {
		sqlDb.SetMaxIdleConns(minConns)
	}
	sqlDb.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDb.PingContext(ctx); err != nil {
		_ = sqlDb.Close()
		return nil, fmt.Errorf("ping postgres: %w", redact(err, dsn))
	}
	return core, nil
}

// redact removes the DSN from driver errors that echo it.
func redact(err error, dsn string) error {
	if err == nil || !strings.Contains(err.Error(), dsn) {
		return err
	}
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), dsn, "<dsn>"))
}

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLockId is the advisory lock that serialises migrations between
// replicas starting at the same time.
const migrationLockId = 7_000_001

// Migrate applies the pending migrations in migrations/, in file name order, each
// in its own transaction. Concurrent callers wait for each other. It returns the
// versions it applied.
func Migrate(ctx context.Context, core *gorm.DB) ([]string, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	var applied []string
	// one connection: session advisory locks belong to a connection
	err = core.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		// a migration may run long, and waits for other replicas' migrations:
		// no timeouts here; RESET gives the connection back its own settings
		if err := conn.Exec("SET statement_timeout = 0; SET lock_timeout = 0").Error; err != nil {
			return err
		}
		defer conn.Exec("RESET statement_timeout; RESET lock_timeout")
		if err := conn.Exec("SELECT pg_advisory_lock(?)", migrationLockId).Error; err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		defer conn.Exec("SELECT pg_advisory_unlock(?)", migrationLockId)

		if err := conn.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`).Error; err != nil {
			return err
		}
		var done []string
		if err := conn.Raw("SELECT version FROM schema_migrations").Scan(&done).Error; err != nil {
			return err
		}
		isDone := map[string]bool{}
		for _, v := range done {
			isDone[v] = true
		}

		for _, f := range files {
			version := strings.TrimSuffix(strings.TrimPrefix(f, "migrations/"), ".sql")
			if isDone[version] {
				continue
			}
			sql, err := migrations.ReadFile(f)
			if err != nil {
				return err
			}
			if err := conn.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec(string(sql)).Error; err != nil {
					return err
				}
				return tx.Exec("INSERT INTO schema_migrations (version) VALUES (?)", version).Error
			}); err != nil {
				return fmt.Errorf("migration %s: %w", version, err)
			}
			applied = append(applied, version)
		}
		return nil
	})
	return applied, err
}
