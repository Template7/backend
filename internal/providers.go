package internal

import (
	"context"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/config"
	backendDb "github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/common/cache"
	"github.com/Template7/common/logger"
	"github.com/casbin/casbin/v3/persist"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

var CommitHash string

// ProvideSqlCore connects to PostgreSQL and, if configured, applies pending
// migrations (replicas starting together wait for each other).
func ProvideSqlCore(cfg *config.Config, log *logger.Logger) *gorm.DB {
	pg := cfg.Db.Postgres
	core, err := backendDb.Connect(backendDb.PostgresConfig{
		Host: pg.Host, Port: pg.Port, User: pg.User, Password: pg.Password, Name: pg.Name,
		SslMode: pg.SslMode, MaxConns: pg.MaxConns, MinConns: pg.MinConns,
		StatementTimeout: seconds(pg.StatementTimeoutSeconds, 10),
		LockTimeout:      seconds(pg.LockTimeoutSeconds, 5),
	})
	if err != nil {
		log.WithError(err).With("host", pg.Host).With("db", pg.Name).Panic("fail to connect to postgres")
	}
	if pg.MigrateOnStart {
		applied, err := backendDb.Migrate(context.Background(), core)
		if err != nil {
			log.WithError(err).Panic("fail to migrate")
		}
		log.With("applied", applied).Info("migrations up to date")
	}
	return core
}

func ProvideCacheCore(cfg *config.Config, log *logger.Logger) *redis.Client {
	return cache.New(cfg.Cache.Host, cfg.Cache.Password, cfg.Cache.ReadTimeout, cfg.Cache.WriteTimeout, log)
}

// ProvideIdGenerator gives this instance a unique snowflake node id: from config
// (service.nodeId >= 0), or leased from Redis (-1) for as long as it runs.
func ProvideIdGenerator(cfg *config.Config, core *redis.Client, log *logger.Logger) *idgen.Generator {
	if id := cfg.Service.NodeId; id >= 0 {
		g, err := idgen.New(int64(id))
		if err != nil {
			log.WithError(err).Panic("invalid service.nodeId")
		}
		return g
	}
	g, err := idgen.Lease(context.Background(), core, func(id int64) {
		// another instance holds our node id now; ids could collide
		log.With("nodeId", id).Panic("lost snowflake node id lease")
	})
	if err != nil {
		log.WithError(err).Panic("fail to lease a snowflake node id")
	}
	log.With("nodeId", g.NodeId).Info("snowflake node id leased")
	return g
}

// ProvidePolicyWatcher keeps RBAC policies in sync across instances.
func ProvidePolicyWatcher(core *redis.Client, log *logger.Logger) persist.Watcher {
	return auth.NewRedisWatcher(core, log)
}

func ProvideLogger(cfg *config.Config) *logger.Logger {
	return logger.New(cfg.Log.Level, cfg.Log.Format, CommitHash)
}

// seconds turns a config value into a duration: 0 means def seconds, a
// negative value no limit (0).
func seconds(v, def int) time.Duration {
	switch {
	case v == 0:
		return time.Duration(def) * time.Second
	case v < 0:
		return 0
	}
	return time.Duration(v) * time.Second
}
