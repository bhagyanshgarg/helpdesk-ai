// Package server runs an http.Server until a signal arrives, then shuts it
// down without cutting off requests that are already running.
package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"
)

// Run serves until ctx is cancelled (Ctrl+C or SIGTERM in main) or the
// listener fails. On cancellation it stops accepting new connections and waits
// up to timeout for in-flight requests to finish.
func Run(ctx context.Context, srv *http.Server, timeout time.Duration, log *zap.Logger) error {
	errc := make(chan error, 1)
	go func() {
		log.Info("server listening", zap.String("addr", srv.Addr))
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc: // could not start, or stopped by itself
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down: waiting for running requests", zap.Duration("timeout", timeout))
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close() // timed out: drop the stragglers
		return err
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("shutdown complete")
	return nil
}
