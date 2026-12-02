package main

import (
	"context"
	"errors"
	"fmt"
	_ "github.com/Template7/backend/docs"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// server timeouts: a slow or idle client can't hold a connection forever
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 64 << 10
	shutdownTimeout   = 30 * time.Second
)

// @title Backend API
// @version 1.0
// @description API Documentation

// @license.name Apache 2.0
// @license.url http://www.apache.org/licenses/LICENSE-2.0.html

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description "Bearer <token>" (a bare token is accepted too)

// schemes http
func main() {
	app := InitializeApp()
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", app.config.Service.Port),
		Handler:           app.SetupRoutes(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go app.CleanIdempotencyKeys(ctx)

	go func() {
		app.Log.With("port", app.config.Service.Port).Info("server started")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Log.WithError(err).Panic(err.Error())
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	app.Log.Info("shutdown server")
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		app.Log.WithError(err).Panic("fail to shutdown server")
	}

	app.Log.Info("server exited properly")
}
