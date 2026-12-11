// Command serena-supervisor is the code intelligence service. `serena-supervisor
// serve` keeps one Serena instance per repository that has code intelligence
// switched on, and serves them to the Weaver API over HTTP (see
// api/internal/codeintel).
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

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/codeintel"
)

func main() {
	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()
	if len(os.Args) != 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: serena-supervisor serve")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx); err != nil {
		log.Error().Err(err).Msg("serena supervisor")
		os.Exit(1)
	}
}

func serve(ctx context.Context) error {
	cfg, err := loadSettings(os.Getenv)
	if err != nil {
		return err
	}
	sup := codeintel.New(cfg.Config, log.Logger)
	srv := &http.Server{Addr: cfg.Addr, Handler: sup.Handler(), ReadHeaderTimeout: 10 * time.Second}

	loopCtx, cancelLoop := context.WithCancel(ctx)
	defer cancelLoop()
	loopDone := make(chan error, 1)
	go func() { loopDone <- sup.Run(loopCtx) }()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	log.Info().Str("addr", cfg.Addr).Str("mirrors", cfg.MirrorDir).Str("data", cfg.DataDir).Msg("serena supervisor listening")

	var result error
	loopEnded := false
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			result = fmt.Errorf("serving: %w", err)
		}
	case err := <-loopDone:
		// Run ends before the signal only when it could not start.
		loopEnded = true
		if err != nil {
			result = fmt.Errorf("running the supervisor: %w", err)
		}
	case <-ctx.Done():
	}

	// Stop taking requests, then end the loop, which stops every instance.
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		_ = srv.Close() // a long MCP stream outlived the grace period
	}
	cancelLoop()
	if !loopEnded {
		if err := <-loopDone; err != nil && result == nil {
			result = fmt.Errorf("running the supervisor: %w", err)
		}
	}
	return result
}
