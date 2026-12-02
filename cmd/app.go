package main

import (
	"context"
	"strings"
	"time"

	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/route/handler"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/common/logger"
	authV1 "github.com/Template7/protobuf/gen/proto/template7/auth"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

const (
	// idempotencyKeyRetention: how long a money request can be retried with the
	// same Idempotency-Key and still be recognised as a repeat
	idempotencyKeyRetention = 24 * time.Hour
	idempotencyCleanupEvery = time.Hour
)

type App struct {
	route                *gin.Engine
	authController       *handler.AuthController
	userController       *handler.UserController
	walletController     *handler.WalletController
	healthController     *handler.HealthController
	middlewareController *middleware.Controller
	authService          auth.Auth
	db                   db.Client
	config               *config.Config
	Log                  *logger.Logger
}

func (a *App) SetupRoutes() *gin.Engine {
	handler.RegisterValidators()

	a.route = gin.New()
	// only believe X-Forwarded-For from configured proxies, so c.ClientIP()
	// (used for login limits and logs) can't be spoofed by clients
	if err := a.route.SetTrustedProxies(a.config.Service.TrustedProxies); err != nil {
		a.Log.WithError(err).Panic("invalid service.trustedProxies")
	}
	m := a.middlewareController
	a.route.Use(m.Request, m.AccessLog, m.RecoverMiddleware)

	a.route.GET("", handler.HelloPage)
	a.route.GET("/healthz", a.healthController.Live)
	a.route.GET("/readyz", a.healthController.Ready)
	// keep /metrics internal: don't route it through the public ingress
	a.route.GET("/metrics", gin.WrapH(promhttp.Handler()))

	apiV1 := a.route.Group("/api/v1")

	// login
	login := apiV1.Group("/login")
	login.POST("/native", a.authController.NativeLogin)
	login.POST("/refresh", a.authController.Refresh)

	apiV1.Use(m.AuthToken, m.Permission)

	apiV1.POST("/logout", a.authController.Logout)

	// user
	user := apiV1.Group("/user")
	user.GET("/info", m.CheckAccountStatusInitialized, a.userController.GetUserInfo)
	user.GET("/wallets", m.CheckAccountStatusInitialized, a.walletController.GetUserWallets)
	user.PUT("/info", m.CheckAccountStatusActivated, a.userController.UpdateUser)

	// wallet (ownership is checked by the wallet service)
	wallet := apiV1.Group("/wallets/:walletId")
	wallet.GET("", m.CheckAccountStatusInitialized, a.walletController.GetWallet)
	// money moves only with a live session (one Redis lookup); reads accept any
	// unexpired access token
	wallet.POST("/deposit", m.CheckAccountStatusActivated, m.ActiveSession, a.walletController.Deposit)
	wallet.POST("/withdraw", m.CheckAccountStatusActivated, m.ActiveSession, a.walletController.Withdraw)
	wallet.GET("/history", m.CheckAccountStatusActivated, a.walletController.GetWalletBalanceHistory)
	wallet.GET("/currencies/:currency/history", m.CheckAccountStatusActivated, a.walletController.GetWalletBalanceHistoryByCurrency)

	// transfer
	transfer := apiV1.Group("/transfer", m.CheckAccountStatusActivated, m.ActiveSession)
	transfer.POST("", a.walletController.Transfer)

	// admin
	adminV1 := a.route.Group("/admin/v1", m.AuthToken, m.ActiveSession, m.Permission)
	adminV1.POST("/user", a.userController.CreateUser)
	adminV1.DELETE("/users/:userId", a.userController.DeleteUser)
	adminV1.POST("/users/:userId/activate", a.userController.ActivateUser)
	adminV1.POST("/users/:userId/activation-code", a.userController.ReissueActivationCode)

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
	middlewareController *middleware.Controller,
	authService auth.Auth,
	db db.Client,
	config *config.Config,
	log *logger.Logger) *App {
	return &App{
		authController:       authController,
		userController:       userController,
		walletController:     walletController,
		healthController:     healthController,
		middlewareController: middlewareController,
		authService:          authService,
		db:                   db,
		config:               config,
		Log:                  log.WithService("app"),
	}
}
