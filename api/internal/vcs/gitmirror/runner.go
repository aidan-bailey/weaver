package gitmirror

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

// allowedSubcommands is every git subcommand the fetcher will start. Some
// write to the mirror's own refs (update-ref) but none writes to a remote;
// push, send-pack and anything else is refused before a process starts. Keep
// it that way: a write to an upstream starts in one place only, the push-only
// runner behind Mirror.Send (send.go), which a person's confirmation reaches.
var allowedSubcommands = map[string]bool{
	"init":          true,
	"config":        true,
	"fetch":         true,
	"ls-remote":     true,
	"symbolic-ref":  true,
	"for-each-ref":  true,
	"rev-parse":     true,
	"count-objects": true,
	"update-ref":    true,
	"merge-base":    true,
	"rev-list":      true,
}

// oomWrapper makes git, not the worker, the process the kernel kills first
// when the container runs out of memory, then execs git with the arguments.
const oomWrapper = `echo 1000 > /proc/self/oom_score_adj 2>/dev/null; exec "$0" "$@"`

// waitDelay bounds how long run waits, after git is killed, for any
// process still holding its output pipes.
const waitDelay = 5 * time.Second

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
// one applies, and otherwise the *exec.ExitError (for a command whose exit
// status carries an answer, as merge-base --is-ancestor's does). It never
// contains the token.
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
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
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
	return "", fmt.Errorf("git %s: %w: %s", args[0], err, msg)
}

// env builds git's environment from scratch, so nothing from the worker's
// own environment (GIT_* variables, credentials) leaks in. Configuration goes
// through GIT_CONFIG_COUNT, which outranks every config file, and never
// touches the repository's config on disk. GIT_CONFIG_NOSYSTEM stays unset:
// an operator's /etc/gitconfig (E2E's insteadOf rewrite) still applies.
func (r *runner) env(o runOpts) []string { return r.envWith(o, nil) }

// envWith is env with extra config entries after the fetcher's own.
func (r *runner) envWith(o runOpts, extra [][2]string) []string {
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
		// Abort a transfer slower than 1 KB/s for a minute: a server that
		// accepts and then stalls would otherwise hold the fetch until its
		// deadline.
		{"http.lowSpeedLimit", "1000"},
		{"http.lowSpeedTime", "60"},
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
	cfg = append(cfg, extra...)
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

// scrub replaces the token with *** in every form it can take in git's
// output: raw, as its Basic credential, as bare base64 and percent-encoded.
// Every text that leaves the package in an error or a detail goes through it.
func scrub(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, basicAuth(token), "***")
	s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(token)), "***")
	s = strings.ReplaceAll(s, token, "***")
	// The two escapes differ for a space (+ or %20) and some punctuation.
	for _, esc := range []string{url.QueryEscape(token), url.PathEscape(token)} {
		if esc != token {
			s = strings.ReplaceAll(s, esc, "***")
		}
	}
	return s
}

// Scrub is scrub for a caller outside the package that logs or stores an
// error holding text that did not come through the runners (a credential
// lookup, the database): it replaces the token in every form git's output can
// show it.
func Scrub(s, token string) string { return scrub(s, token) }

var dumbNotFound = regexp.MustCompile(`repository '[^']*' not found`)

// errRedirect marks a fetch the upstream answered with a 3xx, which git
// never follows (http.followRedirects=false).
var errRedirect = errors.New("upstream redirected")

// classify maps git's stderr (in the C locale) to a vcs sentinel or
// errRedirect, or nil.
func classify(stderr string) error {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "returned error: 30"):
		return errRedirect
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
