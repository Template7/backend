//go:build wireinject
// +build wireinject

package main

import (
	"github.com/Template7/backend/internal"
	"github.com/Template7/backend/internal/audit"
	"github.com/Template7/backend/internal/auth"
	"github.com/Template7/backend/internal/cache"
	"github.com/Template7/backend/internal/config"
	"github.com/Template7/backend/internal/dashboard"
	"github.com/Template7/backend/internal/db"
	"github.com/Template7/backend/internal/route/handler"
	"github.com/Template7/backend/internal/route/middleware"
	"github.com/Template7/backend/internal/user"
	"github.com/Template7/backend/internal/wallet"
	"github.com/google/wire"
)

func InitializeApp() *App {
	wire.Build(
		NewApp,
		config.New,
		internal.ProvideLogger,
		internal.ProvideCacheCore,
		internal.ProvideSqlCore,
		internal.ProvidePolicyWatcher,
		internal.ProvideIdGenerator,
		db.New,
		cache.New,
		handler.NewAuthController,
		handler.NewUserController,
		handler.NewWalletController,
		handler.NewHealthController,
		handler.NewAuditController,
		handler.NewDashboardController,
		auth.New,
		auth.NewGoogleVerifier,
		user.New,
		wallet.New,
		audit.New,
		dashboard.New,
		middleware.New,
	)
	return &App{}
}

func InitializeCli() *Cli {
	wire.Build(
		NewCli,
		config.New,
		internal.ProvideLogger,
		internal.ProvideCacheCore,
		internal.ProvideSqlCore,
		internal.ProvidePolicyWatcher,
		db.New,
		cache.New,
		auth.New,
		auth.NewGoogleVerifier,
		user.New,
	)
	return &Cli{}
}
