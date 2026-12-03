package gitmirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Errors the Reader returns, wrapped with detail. The service maps each to a
// client-facing error key.
var (
	ErrRefNotFound   = errors.New("ref not found")
	ErrPathNotFound  = errors.New("path not found")
	ErrInvalidRef    = errors.New("invalid ref")
	ErrInvalidPath   = errors.New("invalid path")
	ErrInvalidQuery  = errors.New("invalid query")
	ErrFileTooLarge  = errors.New("file too large")
	ErrBusy          = errors.New("mirror reader busy")
	ErrMirrorMissing = errors.New("mirror missing on disk")
)

// readAllowed is every git subcommand the reader will start. All of them only
// read the object database and refs; none touches the network or writes. It is
// separate from the fetcher's allowedSubcommands on purpose: widening one must
// not widen the other.
var readAllowed = map[string]bool{
	"for-each-ref": true,
	"rev-parse":    true,
	"symbolic-ref": true,
	"ls-tree":      true,
	"cat-file":     true,
	"grep":         true,
}

// maxStderr bounds the stderr the reader keeps for an error message.
const maxStderr = 4096

// Reader reads code from the bare mirrors the fetcher keeps under Root. It is
// read-only and safe for concurrent use.
type Reader struct {
	root   string
	runner *readRunner
}

// ReaderOptions configures a Reader. Zero values take the defaults.
type ReaderOptions struct {
	Root          string        // directory holding <repo id>.git
	GitPath       string        // default "git"
	MaxConcurrent int           // git processes at once, default 8
	Timeout       time.Duration // per git call, slot wait included, default 10 s
}

// NewReader returns a Reader over the mirrors in opts.Root.
func NewReader(opts ReaderOptions) *Reader {
	if opts.GitPath == "" {
		opts.GitPath = "git"
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = 8
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	return &Reader{
		root: opts.Root,
		runner: &readRunner{
			gitPath: opts.GitPath,
			timeout: opts.Timeout,
			slots:   make(chan struct{}, opts.MaxConcurrent),
		},
	}
}

func (r *Reader) dir(repoID uuid.UUID) string {
	return filepath.Join(r.root, repoID.String()+".git")
}

// Exists reports whether the repository's mirror directory is on disk.
func (r *Reader) Exists(repoID uuid.UUID) bool {
	fi, err := os.Stat(r.dir(repoID))
	return err == nil && fi.IsDir()
}

// Branches returns the mirror's branches by name and its default branch (HEAD's
// target, which is set even when the mirror has no commits yet).
func (r *Reader) Branches(ctx context.Context, repoID uuid.UUID) ([]model.CodeBranch, string, error) {
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return nil, "", err
	}
	// refname:lstrip=2 drops "refs/heads/" without the shortening that
	// refname:short applies when a tag has the same name.
	out, truncated, code, err := r.runner.run(ctx, dir, 4<<20, "for-each-ref", "--format=%(refname:lstrip=2)%00%(objectname)", "refs/heads")
	if err != nil {
		return nil, "", fmt.Errorf("listing branches (exit %d): %w", code, err)
	}
	if truncated {
		// Drop the line the cut left half-written.
		if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
			out = out[:i+1]
		} else {
			out = nil
		}
	}
	branches := []model.CodeBranch{}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		name, commit, ok := strings.Cut(line, "\x00")
		if !ok || !validCommit(commit) {
			return nil, "", fmt.Errorf("listing branches: unexpected line %q", line)
		}
		branches = append(branches, model.CodeBranch{Name: name, Commit: commit})
	}
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	def, err := r.defaultBranch(ctx, dir)
	if err != nil {
		return nil, "", err
	}
	return branches, def, nil
}

// Resolve resolves ref, a branch or tag name, to its commit. "" means the
// default branch. A branch wins over a tag of the same name. The error wraps
// ErrInvalidRef or ErrRefNotFound where one applies.
func (r *Reader) Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error) {
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return model.CodeRef{}, err
	}
	candidates := []string{"refs/heads/", "refs/tags/"}
	if ref == "" {
		if ref, err = r.defaultBranch(ctx, dir); err != nil {
			return model.CodeRef{}, err
		}
		candidates = candidates[:1]
	}
	if err := ValidateRef(ref); err != nil {
		return model.CodeRef{}, err
	}
	for _, prefix := range candidates {
		commit, err := r.revParseCommit(ctx, dir, prefix+ref)
		if err != nil {
			return model.CodeRef{}, err
		}
		if commit != "" {
			return model.CodeRef{Name: ref, Commit: commit}, nil
		}
	}
	return model.CodeRef{}, fmt.Errorf("%w: %q", ErrRefNotFound, ref)
}

// mirrorDir returns the mirror's directory, or ErrMirrorMissing.
func (r *Reader) mirrorDir(repoID uuid.UUID) (string, error) {
	if !r.Exists(repoID) {
		return "", ErrMirrorMissing
	}
	return r.dir(repoID), nil
}

// defaultBranch returns the branch HEAD points at, which need not exist yet.
func (r *Reader) defaultBranch(ctx context.Context, dir string) (string, error) {
	out, _, code, err := r.runner.run(ctx, dir, 4096, "symbolic-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("reading the default branch (exit %d): %w", code, err)
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if !ok || name == "" {
		return "", fmt.Errorf("reading the default branch: HEAD is %q", strings.TrimSpace(string(out)))
	}
	return name, nil
}

// revParseCommit returns the commit fullRef (a full ref name) peels to, or ""
// when there is no such ref or it does not lead to a commit.
func (r *Reader) revParseCommit(ctx context.Context, dir, fullRef string) (string, error) {
	out, _, code, err := r.runner.run(ctx, dir, 4096, "rev-parse", "--verify", "--quiet", "--end-of-options", fullRef+"^{commit}")
	if err != nil {
		if code == 1 && len(bytes.TrimSpace(out)) == 0 {
			return "", nil
		}
		return "", fmt.Errorf("resolving %s (exit %d): %w", fullRef, code, err)
	}
	commit := strings.TrimSpace(string(out))
	if !validCommit(commit) {
		return "", fmt.Errorf("resolving %s: unexpected output %q", fullRef, commit)
	}
	return commit, nil
}

// readRunner starts the reader's git processes: allowlisted subcommands only,
// a bounded number at once, each under a deadline and an output cap.
type readRunner struct {
	gitPath string
	timeout time.Duration
	slots   chan struct{}
}

// run starts git with args in dir and returns its stdout, capped at maxOut
// bytes. When git writes more, truncated is set and git is killed. A non-zero
// exit returns the code and an error carrying git's stderr. The error wraps
// ErrSubcommandNotAllowed, ErrBusy (no slot before the deadline) or
// context.DeadlineExceeded where one applies.
func (r *readRunner) run(ctx context.Context, dir string, maxOut int, args ...string) (out []byte, truncated bool, exitCode int, err error) {
	if len(args) == 0 || !readAllowed[args[0]] {
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		return nil, false, -1, fmt.Errorf("%w: %q", ErrSubcommandNotAllowed, sub)
	}
	ctx, cancelTimeout := context.WithTimeout(ctx, r.timeout)
	defer cancelTimeout()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, false, -1, fmt.Errorf("git %s: %w", args[0], ErrBusy)
		}
		return nil, false, -1, fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}

	// Cancelling cmdCtx kills git's whole process group; the output writer
	// does that once the cap is hit.
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "/bin/sh", append([]string{"-c", oomWrapper, r.gitPath}, args...)...)
	cmd.Dir = dir
	cmd.Env = r.env()
	killGroupOnCancel(cmd)
	cmd.WaitDelay = waitDelay
	stdout := &capWriter{max: maxOut, onFull: cancel}
	var stderr capWriter
	stderr.max = maxStderr
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if stdout.truncated {
		return stdout.buf.Bytes(), true, 0, nil
	}
	if runErr == nil {
		return stdout.buf.Bytes(), false, 0, nil
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, false, -1, fmt.Errorf("git %s timed out: %w", args[0], context.DeadlineExceeded)
		}
		return nil, false, -1, fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	msg := strings.TrimSpace(stderr.buf.String())
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return stdout.buf.Bytes(), false, exitErr.ExitCode(), fmt.Errorf("git %s: exit status %d: %s", args[0], exitErr.ExitCode(), msg)
	}
	return nil, false, -1, fmt.Errorf("git %s: %v: %s", args[0], runErr, msg)
}

// env builds git's environment from scratch: nothing from the API's own
// environment reaches git (no GIT_DIR, no tokens), and there is no credential
// or network configuration, since the reader never talks to a remote. The
// mirror directories belong to the worker's user, so safe.directory=* keeps
// git from refusing them.
func (r *readRunner) env() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		// Paths from clients are literal names, never glob or magic pathspecs.
		"GIT_LITERAL_PATHSPECS=1",
		// A partial clone must not turn a read into a network fetch.
		"GIT_NO_LAZY_FETCH=1",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=*",
	}
}

// capWriter stores up to max bytes, drops the rest and calls onFull the first
// time it drops any. Write always reports success, so git is not handed an
// error to react to before onFull kills it.
type capWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
	onFull    func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	room := w.max - w.buf.Len()
	if len(p) <= room {
		w.buf.Write(p)
		return len(p), nil
	}
	if room > 0 {
		w.buf.Write(p[:room])
	}
	if !w.truncated {
		w.truncated = true
		if w.onFull != nil {
			w.onFull()
		}
	}
	return len(p), nil
}
