package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	_ "github.com/Template7/backend/docs"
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

// @title Template7 Backend API
// @version 2.0
// @description Multi-currency wallet API. Behaviour notes: docs/API.md.

// @license.name MIT
// @license.url https://github.com/Template7/backend/blob/main/LICENSE

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description "Bearer <access token>"

// schemes http
func main() {
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1:]))
	}
	app := InitializeApp()
	err := run(app)
	app.Close()
	if err != nil {
		app.Log.WithError(err).Error("server stopped with an error")
		os.Exit(1)
	}
	app.Log.Info("server exited properly")
}

// run serves until SIGINT/SIGTERM or a server fails, then drains in-flight
// requests. It returns why the server stopped, if not a signal.
func run(app *App) error {
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", app.config.Service.Port),
		Handler:           app.SetupRoutes(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	serveErr := make(chan error, 2)
	serve := func(s *http.Server, name string) {
		if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("%s server: %w", name, err)
		}
	}

	// background work; waited for before the connections close
	ctx, stopWork := context.WithCancel(context.Background())
	var work sync.WaitGroup
	work.Add(1)
	go func() {
		defer work.Done()
		app.CleanIdempotencyKeys(ctx)
	}()
	defer func() {
		stopWork()
		work.Wait()
	}()

	// metrics on their own listener, so they stay off the public port
	var metricsSrv *http.Server
	if port := app.config.Service.MetricsPort; port > 0 {
		metricsSrv = &http.Server{
			Addr:              fmt.Sprintf(":%d", port),
			Handler:           MetricsHandler(),
			ReadHeaderTimeout: readHeaderTimeout,
		}
		go serve(metricsSrv, "metrics")
	}
	app.Log.With("port", app.config.Service.Port).Info("server started")
	go serve(srv, "api")

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	var runErr error
	select {
	case sig := <-quit:
		app.Log.With("signal", sig.String()).Info("shutdown server")
	case runErr = <-serveErr:
		app.Log.WithError(runErr).Error("server failed, shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// requests still running after the timeout are cut off
		app.Log.WithError(err).Warn("drain timed out, closing remaining connections")
		_ = srv.Close()
	}
	if metricsSrv != nil {
		if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
			_ = metricsSrv.Close()
		}
	}
	return runErr
}
