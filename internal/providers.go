package internal

import (
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/config"
	backendDb "github.com/Template7/backend/internal/db"
	"github.com/Template7/common/cache"
	"github.com/Template7/common/db"
	"github.com/Template7/common/logger"
	"github.com/casbin/casbin/v3/persist"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

var CommitHash string

func ProvideSqlCore(cfg *config.Config, log *logger.Logger) *gorm.DB {
	core := db.NewSql(
		cfg.Db.Sql.Host,
		cfg.Db.Sql.Port,
		cfg.Db.Sql.Username,
		cfg.Db.Sql.Password,
		cfg.Db.Sql.Db,
		cfg.Db.Sql.Connection.Min,
		cfg.Db.Sql.Connection.Max,
		log)
	if err := backendDb.Migrate(core); err != nil {
		log.WithError(err).Panic("fail to migrate tables")
	}
	return core
}

func ProvideCacheCore(cfg *config.Config, log *logger.Logger) *redis.Client {
	return cache.New(cfg.Cache.Host, cfg.Cache.Password, cfg.Cache.ReadTimeout, cfg.Cache.WriteTimeout, log)
}

// ProvidePolicyWatcher keeps RBAC policies in sync across instances.
func ProvidePolicyWatcher(core *redis.Client, log *logger.Logger) persist.Watcher {
	return auth.NewRedisWatcher(core, log)
}

func ProvideLogger(cfg *config.Config) *logger.Logger {
	return logger.New(cfg.Log.Level, cfg.Log.Format, CommitHash)
}
