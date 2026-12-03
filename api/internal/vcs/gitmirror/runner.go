package gitmirror

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

// allowedSubcommands is every git subcommand the runner will start. None of
// them writes to a remote; push, send-pack and anything else is refused
// before a process starts. Keep it that way: a mirror that can push breaks
// Weaver's read-only promise to upstreams.
var allowedSubcommands = map[string]bool{
	"init":          true,
	"config":        true,
	"fetch":         true,
	"ls-remote":     true,
	"symbolic-ref":  true,
	"for-each-ref":  true,
	"rev-parse":     true,
	"count-objects": true,
}

// oomWrapper makes git, not the worker, the process the kernel kills first
// when the container runs out of memory, then execs git with the arguments.
const oomWrapper = `echo 1000 > /proc/self/oom_score_adj 2>/dev/null; exec "$0" "$@"`

type runner struct {
	gitPath   string
	allowFile bool
}

// runOpts carries one invocation's working directory and secrets.
type runOpts struct {
	dir   string
	token string // sent only as an http.extraHeader through the environment
	pin   string // host:port:ip for http.curloptResolve
}

// run starts git with args in o.dir and returns its stdout. The error wraps
// ErrSubcommandNotAllowed, ErrTimeout, vcs.ErrNotFound or vcs.ErrAuth where
// one applies, and never contains the token.
func (r *runner) run(ctx context.Context, o runOpts, args ...string) (string, error) {
	if len(args) == 0 || !allowedSubcommands[args[0]] {
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		return "", fmt.Errorf("%w: %q", ErrSubcommandNotAllowed, sub)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", oomWrapper, r.gitPath}, args...)...)
	cmd.Dir = o.dir
	cmd.Env = r.env(o)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}
	msg := scrub(strings.TrimSpace(stderr.String()), o.token)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("git %s: %w", args[0], ErrTimeout)
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	if sentinel := classify(msg); sentinel != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], sentinel, msg)
	}
	return "", fmt.Errorf("git %s: %v: %s", args[0], err, msg)
}

// env builds git's environment from scratch, so nothing from the worker's
// own environment (GIT_* variables, credentials) leaks in. Configuration goes
// through GIT_CONFIG_COUNT, which outranks every config file, and never
// touches the repository's config on disk. GIT_CONFIG_NOSYSTEM stays unset:
// an operator's /etc/gitconfig (E2E's insteadOf rewrite) still applies.
func (r *runner) env(o runOpts) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"LC_ALL=C", // stderr is matched in English
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	}
	cfg := [][2]string{
		{"protocol.allow", "never"},
		{"protocol.https.allow", "always"},
		{"protocol.http.allow", "always"},
		{"credential.helper", ""},
		{"http.followRedirects", "false"},
		{"pack.threads", "1"},
	}
	if r.allowFile {
		cfg = append(cfg, [2]string{"protocol.file.allow", "always"})
	}
	if o.token != "" {
		cfg = append(cfg, [2]string{"http.extraHeader", "Authorization: Basic " + basicAuth(o.token)})
	}
	if o.pin != "" {
		cfg = append(cfg, [2]string{"http.curloptResolve", o.pin})
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfg)))
	for i, kv := range cfg {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}
	return env
}

func basicAuth(token string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
}

// scrub replaces the token, raw or as its Basic credential, with ***.
func scrub(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, basicAuth(token), "***")
	return strings.ReplaceAll(s, token, "***")
}

var dumbNotFound = regexp.MustCompile(`repository '[^']*' not found`)

// classify maps git's stderr (in the C locale) to a vcs sentinel, or nil.
func classify(stderr string) error {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "repository not found"),
		strings.Contains(lower, "returned error: 404"),
		dumbNotFound.MatchString(lower):
		return vcs.ErrNotFound
	case strings.Contains(lower, "authentication failed"),
		strings.Contains(lower, "could not read username"),
		strings.Contains(lower, "returned error: 401"),
		strings.Contains(lower, "returned error: 403"):
		return vcs.ErrAuth
	}
	return nil
}
