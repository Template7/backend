package config

import (
	"github.com/spf13/viper"
	"log"
	"strings"
)

const (
	configPath = "config"

	// envPrefix: any config key can be overridden by an env var,
	// e.g. db.sql.password -> T7_DB_SQL_PASSWORD, auth.jwtSecret -> T7_AUTH_JWTSECRET
	envPrefix = "T7"
)

type Config struct {
	Env     string
	Service struct {
		Port int
		// TrustedProxies are the proxy/load balancer addresses (IPs or CIDRs) whose
		// X-Forwarded-For header is believed. Empty: use the connection's address.
		TrustedProxies []string
	}
	Log struct {
		Format string // json(default) | console
		Level  string // debug(default) | info | warn | error
	}
	Auth struct {
		RbacModelPath string
		JwtSecret     string
		// AccessTokenTtlMinutes: lifetime of access tokens (default 10). Most routes
		// only verify the signature, so a logged-out access token keeps working on
		// them until it expires.
		AccessTokenTtlMinutes int
		// RefreshTokenTtlHours: a session ends if not refreshed for this long (default 168).
		RefreshTokenTtlHours int
		Login                struct {
			// failed logins allowed per username / per client IP within the window;
			// 0 uses the default
			MaxFailuresPerUser int
			MaxFailuresPerIp   int
			WindowMinutes      int
		}
	}
	Db struct {
		Sql struct {
			Db         string
			Host       string
			Port       int
			Username   string
			Password   string
			Connection struct {
				Min int
				Max int
			}
		}
	}
	Cache struct {
		Host         string
		Password     string
		ReadTimeout  int
		WriteTimeout int
	}
}

func New() *Config {
	viper.SetConfigType("yaml")
	viper.AddConfigPath(configPath)
	viper.SetConfigName("config")
	viper.SetEnvPrefix(envPrefix)
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	cfg := &Config{}
	if err := viper.ReadInConfig(); err != nil {
		panic(err)
	}
	if err := viper.Unmarshal(cfg); err != nil {
		panic(err)
	}

	log.Println("config initialized")
	return cfg
}
