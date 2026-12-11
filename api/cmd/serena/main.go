// Command serena-supervisor is the code intelligence service. `serena-supervisor
// serve` keeps one Serena instance per repository that has code intelligence
// switched on, and serves them to the Weaver API over HTTP (see
// api/internal/codeintel).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	// Before anything starts a child: a child must not read SERENA_TOKEN from
	// this process's /proc/<pid>/environ. A failure only means the read stays
	// possible, which the deployment docs say.
	if err := denyEnvironRead(); err != nil {
		log.Warn().Err(err).Msg("a child process can read this process's environment")
	}
	if isInit() {
		// The container has no init of its own (compose sets none: see
		// initRun), so this process is pid 1: run the supervisor as a child and
		// reap what its instances leave behind.
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "serena init: %v\n", err)
			os.Exit(127)
		}
		os.Exit(initRun(append([]string{self}, os.Args[1:]...)))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without the process: it returns the exit code. The logger writes
// to stderr.
func run(ctx context.Context, args []string, stderr io.Writer) int {
	log.Logger = zerolog.New(stderr).With().Timestamp().Logger()
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: serena-supervisor serve")
		return 2
	}
	if args[1] != "serve" {
		fmt.Fprintf(stderr, "unknown command %q\nusage: serena-supervisor serve\n", args[1])
		return 2
	}
	if err := serve(ctx); err != nil {
		log.Error().Err(err).Msg("serena supervisor")
		return 1
	}
	return 0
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
