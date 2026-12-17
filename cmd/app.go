package main

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/idgen"
	"github.com/Template7/backend/internal/route/handler"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/casbin/casbin/v3/persist"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"gorm.io/gorm"
)

const (
	// idempotencyKeyRetention: how long a money request can be retried with the
	// same Idempotency-Key and still be recognised as a repeat
	idempotencyKeyRetention = 24 * time.Hour
	idempotencyCleanupEvery = time.Hour

	// googleLoginsPerIp: admin sign-ins per minute from one IP
	googleLoginsPerIp = 20
)

type App struct {
	route                *gin.Engine
	authController       *handler.AuthController
	userController       *handler.UserController
	walletController     *handler.WalletController
	healthController     *handler.HealthController
	auditController      *handler.AuditController
	dashboardController  *handler.DashboardController
	middlewareController *middleware.Controller
	authService          auth.Auth
	db                   db.Client
	ids                  *idgen.Generator
	sqlCore              *gorm.DB
	cacheCore            *redis.Client
	policyWatcher        persist.Watcher
	config               *config.Config
	Log                  *logger.Logger
}

func (a *App) SetupRoutes() *gin.Engine {
	handler.RegisterValidators()

	if a.config.Env != "dev" {
		gin.SetMode(gin.ReleaseMode) // no debug route dump or warnings in production
	}
	a.route = gin.New()
	// only believe X-Forwarded-For from configured proxies, so c.ClientIP()
	// (used for login limits and logs) can't be spoofed by clients
	if err := a.route.SetTrustedProxies(a.config.Service.TrustedProxies); err != nil {
		a.Log.WithError(err).Panic("invalid service.trustedProxies")
	}
	m := a.middlewareController
	a.route.Use(m.Request, m.AccessLog, m.RecoverMiddleware, m.LimitBody,
		middleware.Timeout(requestTimeout(a.config.Service.RequestTimeoutSeconds)))

	a.route.NoRoute(handler.NoRoute)
	a.route.GET("", handler.HelloPage)
	a.route.GET("/healthz", a.healthController.Live)
	a.route.GET("/readyz", a.healthController.Ready)

	rl := a.config.RateLimit
	moneyLimit := m.RateLimit("money", orDefault(rl.MoneyPerUser, 60), middleware.ByUser)
	accountLimit := m.RateLimit("account", orDefault(rl.AccountPerUser, 20), middleware.ByUser)
	refreshLimit := m.RateLimit("refresh", orDefault(rl.RefreshPerIp, 60), middleware.ByIp)

	apiV1 := a.route.Group("/api/v1")

	// login (public)
	login := apiV1.Group("/login")
	login.POST("/native", a.authController.NativeLogin) // limited by failed-attempt counting
	login.GET("/google", a.authController.GoogleLoginConfig)
	login.POST("/google", m.RateLimit("googleLogin", googleLoginsPerIp, middleware.ByIp), a.authController.GoogleLogin) // the admin
	login.POST("/refresh", refreshLimit, a.authController.Refresh)

	// Everything below needs a valid access token. Routes with m.ActiveSession
	// also need a live session (one Redis lookup), so logout takes effect on them
	// at once: money, account changes, admin. Other routes accept the token until
	// it expires.
	apiV1.Use(m.AuthToken, m.Permission)

	apiV1.POST("/logout", a.authController.Logout)
	apiV1.POST("/logout/all", m.ActiveSession, a.authController.LogoutAll)

	// me: the caller's own account and the things listed for it
	me := apiV1.Group("/me")
	me.GET("", m.CheckAccountStatusInitialized, a.userController.GetUserInfo)
	me.PUT("", m.CheckAccountStatusActivated, m.ActiveSession, accountLimit, a.userController.UpdateUser)
	me.PUT("/password", m.CheckAccountStatusInitialized, m.ActiveSession, accountLimit, a.userController.ChangePassword)
	me.GET("/wallets", m.CheckAccountStatusInitialized, a.walletController.GetUserWallets)
	me.GET("/deposit-requests", m.CheckAccountStatusActivated, a.walletController.ListMyDepositRequests)
	me.POST("/deposit-requests/:requestId/cancel", m.CheckAccountStatusActivated, m.ActiveSession, moneyLimit, a.walletController.CancelDepositRequest)
	me.GET("/withdraw-requests", m.CheckAccountStatusActivated, a.walletController.ListMyWithdrawRequests)
	me.POST("/withdraw-requests/:requestId/cancel", m.CheckAccountStatusActivated, m.ActiveSession, moneyLimit, a.walletController.CancelWithdrawRequest)

	// wallet (ownership is checked by the wallet service)
	wallet := apiV1.Group("/wallets/:walletId")
	wallet.GET("", m.CheckAccountStatusInitialized, a.walletController.GetWallet)
	// money in and out only by request: the admin approves or rejects it
	wallet.POST("/deposit-requests", m.CheckAccountStatusActivated, m.ActiveSession, moneyLimit, a.walletController.RequestDeposit)
	wallet.POST("/withdraw-requests", m.CheckAccountStatusActivated, m.ActiveSession, moneyLimit, a.walletController.RequestWithdraw)
	wallet.GET("/history", m.CheckAccountStatusActivated, a.walletController.GetWalletBalanceHistory)
	wallet.GET("/currencies/:currency/history", m.CheckAccountStatusActivated, a.walletController.GetWalletBalanceHistoryByCurrency)

	// transfer
	apiV1.POST("/transfer", m.CheckAccountStatusActivated, m.ActiveSession, moneyLimit, a.walletController.Transfer)

	// admin
	adminV1 := a.route.Group("/admin/v1", m.AuthToken, m.ActiveSession, m.Permission)
	users := adminV1.Group("/users")
	users.GET("", a.userController.ListUsers)
	users.POST("", a.userController.CreateUser)
	users.DELETE("/:userId", a.userController.DeleteUser)
	users.PUT("/:userId/status", a.userController.SetUserStatus)
	users.POST("/:userId/activate", a.userController.ActivateUser)
	users.POST("/:userId/activation-code", a.userController.ReissueActivationCode)
	users.GET("/:userId/wallets", a.walletController.AdminGetUserWallets)
	// money enters the system only through the admin: directly, or by approving a request
	adminV1.POST("/wallets/:walletId/deposit", moneyLimit, a.walletController.Deposit)
	adminV1.GET("/wallets/:walletId/history", a.walletController.AdminGetWalletBalanceHistory)
	adminV1.GET("/deposit-requests", a.walletController.ListDepositRequests)
	adminV1.POST("/deposit-requests/:requestId/approve", moneyLimit, a.walletController.ApproveDepositRequest)
	adminV1.POST("/deposit-requests/:requestId/reject", a.walletController.RejectDepositRequest)
	adminV1.GET("/withdraw-requests", a.walletController.ListWithdrawRequests)
	adminV1.POST("/withdraw-requests/:requestId/approve", moneyLimit, a.walletController.ApproveWithdrawRequest)
	adminV1.POST("/withdraw-requests/:requestId/reject", a.walletController.RejectWithdrawRequest)
	adminV1.GET("/audit-log", a.auditController.ListAuditLog)
	adminV1.GET("/dashboard/summary", a.dashboardController.DashboardSummary)
	adminV1.GET("/dashboard/activity", a.dashboardController.DashboardActivity)

	if a.config.Env == "dev" {
		a.route.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}

	// the user role may call every authenticated /api/v1 route; admins pass every
	// check (checkAdmin in config/rbac_model.conf). Policies follow the routes above.
	if err := a.authService.SyncRolePolicies(context.Background(), authV1.Role_user, userRules(a.route.Routes())); err != nil {
		a.Log.WithError(err).Panic("fail to sync RBAC policies")
	}

	return a.route
}

func orDefault(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// MetricsHandler serves Prometheus metrics; main runs it on its own port.
func MetricsHandler() http.Handler {
	return promhttp.Handler()
}

// userRules lists the routes the user role may call: everything under /api/v1
// except the public login routes.
func userRules(routes gin.RoutesInfo) []auth.Rule {
	var rules []auth.Rule
	for _, r := range routes {
		if strings.HasPrefix(r.Path, "/api/v1/") && !strings.HasPrefix(r.Path, "/api/v1/login/") {
			rules = append(rules, auth.Rule{Path: r.Path, Method: r.Method})
		}
	}
	return rules
}

// CleanIdempotencyKeys deletes expired idempotency keys every hour until ctx ends.
func (a *App) CleanIdempotencyKeys(ctx context.Context) {
	ticker := time.NewTicker(idempotencyCleanupEvery)
	defer ticker.Stop()
	for {
		n, err := a.db.DeleteIdempotencyKeysBefore(ctx, time.Now().Add(-idempotencyKeyRetention))
		if err != nil {
			a.Log.WithError(err).Error("fail to delete expired idempotency keys")
		} else if n > 0 {
			a.Log.With("deleted", n).Info("deleted expired idempotency keys")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func NewApp(
	authController *handler.AuthController,
	userController *handler.UserController,
	walletController *handler.WalletController,
	healthController *handler.HealthController,
	auditController *handler.AuditController,
	dashboardController *handler.DashboardController,
	middlewareController *middleware.Controller,
	authService auth.Auth,
	db db.Client,
	ids *idgen.Generator,
	sqlCore *gorm.DB,
	cacheCore *redis.Client,
	policyWatcher persist.Watcher,
	config *config.Config,
	log *logger.Logger) *App {
	return &App{
		authController:       authController,
		userController:       userController,
		walletController:     walletController,
		healthController:     healthController,
		auditController:      auditController,
		dashboardController:  dashboardController,
		middlewareController: middlewareController,
		authService:          authService,
		db:                   db,
		ids:                  ids,
		sqlCore:              sqlCore,
		cacheCore:            cacheCore,
		policyWatcher:        policyWatcher,
		config:               config,
		Log:                  log.WithService("app"),
	}
}

// Close releases what the app holds, in dependency order: the snowflake node id
// (its lease lives in Redis), the policy watcher, then the Redis and Postgres
// connections. Call it once the servers have stopped.
func (a *App) Close() {
	a.ids.Close()
	a.policyWatcher.Close()
	if err := a.cacheCore.Close(); err != nil {
		a.Log.WithError(err).Warn("fail to close redis")
	}
	if sqlDb, err := a.sqlCore.DB(); err == nil {
		if err := sqlDb.Close(); err != nil {
			a.Log.WithError(err).Warn("fail to close postgres")
		}
	}
}

// requestTimeout: 0 means the default 15s, a negative value no limit.
func requestTimeout(v int) time.Duration {
	switch {
	case v == 0:
		return 15 * time.Second
	case v < 0:
		return 0
	}
	return time.Duration(v) * time.Second
}
