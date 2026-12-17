package config

import (
	"log"
	"strings"

	"github.com/spf13/viper"
)

const (
	configPath = "config"

	// envPrefix: any config key in config.yaml can be overridden by an env var,
	// e.g. db.postgres.password -> T7_DB_POSTGRES_PASSWORD, auth.jwtSecret -> T7_AUTH_JWTSECRET
	envPrefix = "T7"
)

type Config struct {
	Env     string // prod (default) | dev: dev serves Swagger
	Service struct {
		Port int
		// MetricsPort serves /metrics on its own listener so it stays off the
		// public port; 0 disables it.
		MetricsPort int
		// TrustedProxies are the proxy/load balancer addresses (IPs or CIDRs) whose
		// X-Forwarded-For header is believed. Empty: use the connection's address.
		TrustedProxies []string
		// RequestTimeoutSeconds: a request's context is cancelled after this, so
		// its database and Redis calls stop (default 15; -1: no limit)
		RequestTimeoutSeconds int
		// NodeId (0-1023) makes this instance's snowflake ids unique; give every
		// replica its own. -1: lease a free one from Redis (see idgen.Lease).
		NodeId int
		// MaxBodyBytes caps request bodies (default 1 MiB).
		MaxBodyBytes int64
	}
	Log struct {
		Format string // json(default) | console
		Level  string // info(default) | debug | warn | error
	}
	Auth struct {
		RbacModelPath string
		// JwtSecret signs new access tokens.
		JwtSecret string
		// JwtPreviousSecrets still verify tokens (and nothing else), so the signing
		// secret can be rotated without logging everyone out: move the old secret
		// here, and remove it once its tokens expired (access token lifetime).
		JwtPreviousSecrets []string
		// AccessTokenTtlMinutes: lifetime of access tokens (default 10). Most routes
		// only verify the signature, so a logged-out access token keeps working on
		// them until it expires.
		AccessTokenTtlMinutes int
		// RefreshTokenTtlHours: a session ends if not refreshed for this long (default 168).
		RefreshTokenTtlHours int
		// MaxSessionDays: a session ends this long after login however often it
		// is refreshed; the user logs in again (default 30).
		MaxSessionDays int
		Login          struct {
			// failed logins allowed within the window, 0 uses the default:
			// per username and client IP (5), per client IP (20), and per
			// username from IPs it hasn't logged in from in 30 days (50)
			MaxFailuresPerUser    int
			MaxFailuresPerIp      int
			MaxFailuresPerAccount int
			WindowMinutes         int
		}
		// Google: how the admin signs in (the only way; users have passwords).
		// Without both settings nobody can sign in as the admin.
		Google struct {
			// ClientId of the OAuth 2.0 client (type "Web application") in the
			// Google Cloud console. Not a secret.
			ClientId string
			// AdminEmails are the Google accounts that may sign in as the admin:
			// Gmail or Google Workspace addresses.
			AdminEmails []string
		}
	}
	// RateLimit: requests per minute; 0 uses the default.
	RateLimit struct {
		MoneyPerUser   int // deposit, withdraw, transfer (default 60)
		RefreshPerIp   int // token refresh (default 60)
		AccountPerUser int // password and profile changes (default 20)
	}
	Db struct {
		Postgres struct {
			Host     string
			Port     int
			User     string
			Password string
			Name     string
			SslMode  string // disable | require | verify-full ...
			MaxConns int
			MinConns int // idle connections kept open
			// StatementTimeoutSeconds caps one SQL statement (default 10),
			// LockTimeoutSeconds one wait for a lock (default 5); -1: no limit
			StatementTimeoutSeconds int
			LockTimeoutSeconds      int
			// MigrateOnStart applies pending migrations at startup (under an advisory
			// lock, so concurrent replicas are safe).
			MigrateOnStart bool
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
