// Command assistant is the AI assistant's runner. `assistant serve` serves
// the runner's HTTP API to the Weaver API and owns the claude processes;
// `assistant mcp-approve` is the stdio approval MCP server those processes
// start (see api/internal/assistant/runner).
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/assistant/runner"
)

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: assistant serve | assistant mcp-approve")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(ctx)
	case "mcp-approve":
		err = mcpApprove(ctx)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Error().Err(err).Msg("assistant")
		os.Exit(1)
	}
}

func mcpApprove(ctx context.Context) error {
	user, err := uuid.Parse(os.Getenv("ASSISTANT_CONVERSATION"))
	if err != nil {
		return fmt.Errorf("ASSISTANT_CONVERSATION: %w", err)
	}
	return runner.ServeApprovalMCP(ctx, env("ASSISTANT_APPROVAL_SOCKET", "/tmp/assistant-approve.sock"), user, os.Stdin, os.Stdout)
}

// loggerContext is the base context of a server's requests. It carries the
// logger, without which log.Ctx in a handler writes nothing.
func loggerContext(net.Listener) context.Context {
	return log.Logger.WithContext(context.Background())
}

func serve(ctx context.Context) error {
	token := strings.TrimSpace(os.Getenv("ASSISTANT_TOKEN"))
	if token == "" {
		return errors.New("ASSISTANT_TOKEN must be set")
	}
	weaverURL := strings.TrimRight(env("WEAVER_URL", ""), "/")
	if weaverURL == "" {
		return errors.New("WEAVER_URL must be set")
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating the assistant binary: %w", err)
	}
	models, err := runner.LoadModelSettings(os.Getenv)
	if err != nil {
		return err
	}
	claudePath := env("CLAUDE_PATH", "claude")
	apiKey := strings.TrimSpace(os.Getenv(runner.APIKeyVar))
	context7Key := strings.TrimSpace(os.Getenv(runner.Context7KeyVar))
	socket := env("ASSISTANT_APPROVAL_SOCKET", "/tmp/assistant-approve.sock")
	m := runner.NewManager(runner.Config{
		ClaudePath: claudePath, WeaverMCPPath: env("WEAVER_MCP_PATH", "weaver-mcp"), WeaverURL: weaverURL,
		SelfPath: self, WorkRoot: env("ASSISTANT_WORK_ROOT", "/home/assistant/work"), ApprovalSocket: socket,
		IdleTimeout: 15 * time.Minute, ApprovalTimeout: 10 * time.Minute, BufferTurns: 2,
		Model: models.Model, Effort: models.Effort, APIKey: apiKey, Context7Key: context7Key,
	})

	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("listening on the approval socket: %w", err)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		return fmt.Errorf("restricting the approval socket: %w", err)
	}
	approvals := &http.Server{Handler: runner.NewApprovalSocketHandler(m), ReadHeaderTimeout: 10 * time.Second, BaseContext: loggerContext}
	go func() {
		if err := approvals.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error().Err(err).Msg("approval socket")
		}
	}()

	status := func(ctx context.Context) assistant.Status {
		return runner.ProbeStatus(ctx, claudePath, runner.SubscriptionEnv(os.Environ()))
	}
	api := &http.Server{
		Addr:              env("ASSISTANT_LISTEN", ":7431"),
		Handler:           runner.NewServer(m, token, 15*time.Second, status),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       loggerContext,
	}
	errc := make(chan error, 1)
	go func() { errc <- api.ListenAndServe() }()
	log.Info().Str("addr", api.Addr).Str("model", models.Model).Str("effort", models.Effort).Bool("api_key_set", apiKey != "").Bool("context7_key_set", context7Key != "").Msg("assistant runner listening")

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serving the runner API: %w", err)
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = api.Shutdown(shutdown)
	m.Shutdown(shutdown)
	_ = approvals.Shutdown(shutdown)
	return nil
}
