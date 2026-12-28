// Command api runs the BookMySeat HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/messaging"
	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/logx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/store"
	"github.com/Anjali-534/bookmyseat/services/api/internal/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logx.New(cfg.AppEnv, cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := store.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	rdb, err := store.OpenRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	senders, err := messaging.FromConfig(cfg, log)
	if err != nil {
		return err
	}
	log.Info("messaging", "sms", cfg.SMSProvider, "email", cfg.EmailProvider)

	engine, err := server.New(server.Deps{Cfg: cfg, Log: log, Pool: pool, Redis: rdb, SMS: senders.OTP, Stop: ctx.Done()}, server.DefaultAuthRateLimits)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout is left at 0 so the seat SSE stream isn't cut off;
		// non-streaming handlers are bounded by their DB/Redis timeouts.
		IdleTimeout: 120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "port", cfg.Port, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}
