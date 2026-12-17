package auth

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/persist"
	"github.com/casbin/gorm-adapter/v3"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	minJwtSecretLen = 32
	bcryptCost      = bcrypt.DefaultCost

	// MaxPasswordBytes is bcrypt's input limit; longer passwords are rejected
	// instead of failing to hash.
	MaxPasswordBytes = 72

	defaultMaxFailuresPerUser = 5
	defaultMaxFailuresPerIp   = 20
	defaultMaxFailuresPerAcct = 50
	// an IP an account logged in from stays known for this long after the login
	knownIpTtl           = 30 * 24 * time.Hour
	defaultFailureWindow = 15 * time.Minute

	// a user without roles may have been added on another instance whose notice
	// we missed; reload the policies at most this often to find out
	policyReloadInterval = 5 * time.Second
)

// ErrPasswordTooLong is returned by HashPassword for passwords over MaxPasswordBytes.
var ErrPasswordTooLong = errors.New("password longer than 72 bytes")

// dummyPasswordHash is compared against when the user doesn't exist,
// so a login for an unknown user takes as long as a wrong password.
var dummyPasswordHash, _ = HashPassword("dummy-password-for-timing")

// UserTokenClaims are the access token's claims. RegisteredClaims.ID is the jti,
// unique per token (logged with each request); Sid is the login session.
type UserTokenClaims struct {
	jwt.RegisteredClaims
	Sid    string `json:"sid"`
	UserId string `json:"userId"`
	Role   string `json:"role"`
	Status int    `json:"status"`
}

type service struct {
	core       *casbin.SyncedEnforcer
	keys       signingKeys
	db         db.UserRepo
	cache      cache.Interface
	limits     loginLimits
	google     googleLogin
	ttl        tokenTtls
	log        *logger.Logger
	lastReload atomic.Int64 // unix nanos of the last on-demand policy reload
}

type tokenTtls struct {
	access  time.Duration
	session cache.SessionLimits // Idle: refresh token lifetime; Max: session age
}

func newTokenTtls(cfg *config.Config) tokenTtls {
	t := tokenTtls{
		access: time.Duration(cfg.Auth.AccessTokenTtlMinutes) * time.Minute,
		session: cache.SessionLimits{
			Idle: time.Duration(cfg.Auth.RefreshTokenTtlHours) * time.Hour,
			Max:  time.Duration(cfg.Auth.MaxSessionDays) * 24 * time.Hour,
		},
	}
	if t.access <= 0 {
		t.access = defaultAccessTokenTtl
	}
	if t.session.Idle <= 0 {
		t.session.Idle = defaultRefreshTokenTtl
	}
	if t.session.Max <= 0 {
		t.session.Max = defaultMaxSessionAge
	}
	return t
}

type loginLimits struct {
	perUser    int64
	perIp      int64
	perAccount int64
	window     time.Duration
}

// New builds the auth service. watcher may be nil (single instance, tests).
func New(db db.Client, dbCore *gorm.DB, cache cache.Interface, watcher persist.Watcher, google GoogleVerifier, log *logger.Logger, cfg *config.Config) Auth {
	keys, err := newSigningKeys(cfg.Auth.JwtSecret, cfg.Auth.JwtPreviousSecrets)
	if err != nil {
		log.WithError(err).Panic("invalid jwt secrets: set auth.jwtSecret / T7_AUTH_JWTSECRET")
	}

	// the casbin_rule table comes from the migrations; the adapter must not
	// migrate it (replicas starting together would race)
	adapterDb := dbCore.Session(&gorm.Session{NewDB: true})
	gormadapter.TurnOffAutoMigrate(adapterDb)
	adapter, err := gormadapter.NewAdapterByDB(adapterDb)
	if err != nil {
		log.WithError(err).Panic("fail to create casbin adapter")
	}

	// synced: requests enforce concurrently while roles are added and the watcher reloads
	e, err := casbin.NewSyncedEnforcer(cfg.Auth.RbacModelPath, adapter)
	if err != nil {
		log.WithError(err).Panic("fail to new enforcer")
	}
	if err := e.LoadPolicy(); err != nil {
		log.WithError(err).Panic("fail to load policy")
	}
	e.AddFunction("checkAdmin", func(args ...interface{}) (interface{}, error) {
		role, _ := args[0].(string)
		return role == authV1.Role_admin.String(), nil
	})

	s := &service{
		core:   e,
		keys:   keys,
		db:     db,
		cache:  cache,
		limits: newLoginLimits(cfg),
		google: newGoogleLogin(cfg, google),
		ttl:    newTokenTtls(cfg),
		log:    log.WithService("auth"),
	}

	if watcher != nil {
		if err := e.SetWatcher(watcher); err != nil {
			log.WithError(err).Panic("fail to set policy watcher")
		}
		// SetWatcher's default callback reloads without the synced lock; use the locked one
		if err := watcher.SetUpdateCallback(func(string) {
			if err := e.LoadPolicy(); err != nil {
				s.log.WithError(err).Error("fail to reload policies after a change on another instance")
			}
		}); err != nil {
			log.WithError(err).Panic("fail to set policy watcher callback")
		}
	}

	if !s.google.enabled() {
		s.log.Warn("nobody can sign in as the admin: set auth.google.clientId and auth.google.adminEmails")
	}
	s.log.Debug("auth service initialized")
	return s
}

// CheckPassword reports whether password matches the stored bcrypt hash.
func CheckPassword(hash, password string) bool {
	return checkPasswordHash(password, hash)
}

// HashPassword returns the bcrypt hash to store for a new password.
func HashPassword(password string) (string, error) {
	if len(password) > MaxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return string(bytes), err
}

func checkPasswordHash(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

func newLoginLimits(cfg *config.Config) loginLimits {
	l := loginLimits{
		perUser:    int64(cfg.Auth.Login.MaxFailuresPerUser),
		perIp:      int64(cfg.Auth.Login.MaxFailuresPerIp),
		perAccount: int64(cfg.Auth.Login.MaxFailuresPerAccount),
		window:     time.Duration(cfg.Auth.Login.WindowMinutes) * time.Minute,
	}
	if l.perUser <= 0 {
		l.perUser = defaultMaxFailuresPerUser
	}
	if l.perIp <= 0 {
		l.perIp = defaultMaxFailuresPerIp
	}
	if l.perAccount <= 0 {
		l.perAccount = defaultMaxFailuresPerAcct
	}
	if l.window <= 0 {
		l.window = defaultFailureWindow
	}
	return l
}
