package codeintel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// gitTimeout bounds one git call. A clone of a large mirror is local
	// and shares its objects, so it is far below this.
	gitTimeout = 5 * time.Minute
	// maxGitStdout bounds the output kept from one call (a file list).
	maxGitStdout = 256 << 20
	// maxGitStderr bounds the stderr kept for an error message.
	maxGitStderr = 4096
)

// commitPattern is a full object name, which keeps a caller's value from
// being read by git as an option or a revision expression.
var commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// Git runs the git CLI over the bare mirrors and the supervisor's checkouts.
// Every call gets an environment built from scratch: nothing the supervisor's
// own environment holds (its token included) reaches git, and git has no
// credential helper, no prompt and no network beyond the mirror's path.
type Git struct {
	pathEnv string
	timeout time.Duration
}

// Head is a mirror's default branch (short name) and the commit it points at.
type Head struct {
	Branch string
	Commit string
}

// NewGit returns a Git whose children get pathEnv as their PATH.
func NewGit(pathEnv string) *Git {
	return &Git{pathEnv: pathEnv, timeout: gitTimeout}
}

// env builds git's environment. gitDir and workTree are set for calls that
// must not search parent directories for a repository.
func (g *Git) env(gitDir, workTree string) []string {
	env := []string{
		"PATH=" + g.pathEnv,
		"HOME=" + os.TempDir(),
		"LC_ALL=C",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		// The mirrors belong to root, the checkouts to the supervisor.
		"GIT_CONFIG_COUNT=4",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=*",
		// A checkout is untrusted content. core.symlinks=false checks a
		// tracked link out as a plain file holding its target, so an
		// installer that empties or fills node_modules or .venv cannot be
		// pointed at another repository's checkout, the cache or the home.
		// No hook and no monitor program runs, and only the file transport
		// is allowed.
		"GIT_CONFIG_KEY_1=core.hooksPath",
		"GIT_CONFIG_VALUE_1=/dev/null",
		"GIT_CONFIG_KEY_2=core.fsmonitor",
		"GIT_CONFIG_VALUE_2=false",
		"GIT_CONFIG_KEY_3=core.symlinks",
		"GIT_CONFIG_VALUE_3=false",
		"GIT_ALLOW_PROTOCOL=file",
	}
	if gitDir != "" {
		env = append(env, "GIT_DIR="+gitDir)
	}
	if workTree != "" {
		env = append(env, "GIT_WORK_TREE="+workTree)
	}
	return env
}

// lookPath finds git on g's own PATH, not the supervisor's.
func (g *Git) lookPath() (string, error) { return lookPathIn(g.pathEnv, "git") }

// lookPathIn finds the executable name in the directories of pathEnv, never
// on the supervisor's own PATH, and returns its absolute path.
func lookPathIn(pathEnv, name string) (string, error) {
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return filepath.Abs(p)
		}
	}
	return "", fmt.Errorf("%s not found on PATH %q", name, pathEnv)
}

// gitExitError is a git call that ran and exited non-zero.
type gitExitError struct {
	args   []string
	code   int
	stderr string
	err    error
}

func (e *gitExitError) Error() string {
	return fmt.Sprintf("git %s (exit %d): %s: %v", e.args[0], e.code, e.stderr, e.err)
}
func (e *gitExitError) Unwrap() error { return e.err }

// limitBuffer collects up to max bytes and fails the write past it, which
// ends the git call with an error rather than growing without bound.
type limitBuffer struct {
	buf bytes.Buffer
	max int
}

var errOutputTooLarge = errors.New("git output too large")

func (b *limitBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		return 0, errOutputTooLarge
	}
	return b.buf.Write(p)
}

// run starts git with args in dir and returns its stdout. A zero exit status
// is the only success; a non-zero one returns a *gitExitError.
func (g *Git) run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	gitPath, err := g.lookPath()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, gitPath, args...)
	cmd.Dir = dir
	cmd.Env = env
	// A git helper that outlives the kill must not hold the pipes open.
	cmd.WaitDelay = 5 * time.Second
	ownGroup(cmd)
	stdout := &limitBuffer{max: maxGitStdout}
	stderr := &capWriter{max: maxGitStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], ctx.Err())
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return stdout.buf.Bytes(), &gitExitError{
				args: args, code: ee.ExitCode(), stderr: strings.TrimSpace(stderr.buf.String()), err: err,
			}
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return stdout.buf.Bytes(), nil
}

// capWriter keeps the first max bytes and silently drops the rest.
type capWriter struct {
	buf bytes.Buffer
	max int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// exitCode returns the exit status of a *gitExitError, or -1.
func exitCode(err error) int {
	var ee *gitExitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return -1
}

// MirrorHead returns the mirror's default branch and its commit. ok is false
// when the mirror directory is missing or the branch has no commit yet.
func (g *Git) MirrorHead(ctx context.Context, mirrorDir string) (head Head, ok bool, err error) {
	dir, err := filepath.Abs(mirrorDir)
	if err != nil {
		return Head{}, false, fmt.Errorf("resolving mirror path: %w", err)
	}
	if fi, statErr := os.Stat(dir); statErr != nil || !fi.IsDir() {
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return Head{}, false, fmt.Errorf("checking mirror: %w", statErr)
		}
		return Head{}, false, nil
	}
	env := g.env(dir, "")
	out, err := g.run(ctx, dir, env, "symbolic-ref", "HEAD")
	if err != nil {
		return Head{}, false, fmt.Errorf("reading the mirror's default branch: %w", err)
	}
	ref := strings.TrimSpace(string(out))
	branch, found := strings.CutPrefix(ref, "refs/heads/")
	if !found || branch == "" {
		return Head{}, false, fmt.Errorf("reading the mirror's default branch: HEAD is %q", ref)
	}
	out, err = g.run(ctx, dir, env, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if exitCode(err) == 1 && len(bytes.TrimSpace(out)) == 0 {
			return Head{}, false, nil
		}
		return Head{}, false, fmt.Errorf("resolving %s: %w", ref, err)
	}
	commit := strings.TrimSpace(string(out))
	if !commitPattern.MatchString(commit) {
		return Head{}, false, fmt.Errorf("resolving %s: unexpected output %q", ref, commit)
	}
	return Head{Branch: branch, Commit: commit}, true, nil
}

// checkoutEnv is the environment for a call inside an existing checkout. It
// names the repository so a broken checkout fails instead of git finding an
// enclosing repository.
func (g *Git) checkoutEnv(checkoutDir string) []string {
	return g.env(filepath.Join(checkoutDir, ".git"), checkoutDir)
}

// CheckoutCommit returns the commit the checkout has checked out, or "" when
// there is no usable checkout (missing, not a repository, or a broken one),
// so the caller syncs it.
func (g *Git) CheckoutCommit(ctx context.Context, checkoutDir string) (string, error) {
	checkoutDir, err := filepath.Abs(checkoutDir)
	if err != nil {
		return "", fmt.Errorf("resolving checkout path: %w", err)
	}
	if _, err := os.Stat(filepath.Join(checkoutDir, ".git")); err != nil {
		return "", nil
	}
	out, err := g.run(ctx, checkoutDir, g.checkoutEnv(checkoutDir), "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		if exitCode(err) >= 0 {
			return "", nil
		}
		return "", fmt.Errorf("reading the checkout's commit: %w", err)
	}
	commit := strings.TrimSpace(string(out))
	if !commitPattern.MatchString(commit) {
		return "", nil
	}
	return commit, nil
}

// Sync makes checkoutDir hold the files of commit, which the mirror has. A
// new checkout is a shared clone of the mirror (its objects are borrowed, not
// copied) with a detached HEAD; an existing one is fetched and moved to the
// commit, keeping untracked files such as installed dependencies. A checkout
// that cannot be updated (corrupt, force-pushed history, not a repository) is
// removed and cloned once.
func (g *Git) Sync(ctx context.Context, mirrorDir, checkoutDir, commit string) error {
	_, err := g.SyncFresh(ctx, mirrorDir, checkoutDir, commit)
	return err
}

// SyncFresh is Sync that also reports whether the checkout was made from
// scratch (none existed, or it could not be updated and was cloned again),
// which loses everything installed in it: a caller must then install again
// whatever its last result says.
func (g *Git) SyncFresh(ctx context.Context, mirrorDir, checkoutDir, commit string) (fresh bool, err error) {
	if !commitPattern.MatchString(commit) {
		return false, fmt.Errorf("syncing checkout: %q is not a full commit id", commit)
	}
	mirror, err := filepath.Abs(mirrorDir)
	if err != nil {
		return false, fmt.Errorf("resolving mirror path: %w", err)
	}
	checkout, err := filepath.Abs(checkoutDir)
	if err != nil {
		return false, fmt.Errorf("resolving checkout path: %w", err)
	}
	if _, statErr := os.Stat(filepath.Join(checkout, ".git")); statErr == nil {
		updateErr := g.update(ctx, checkout, commit)
		if updateErr == nil {
			return false, nil
		}
		if ctx.Err() != nil {
			return false, fmt.Errorf("updating checkout: %w", updateErr)
		}
	}
	if err := os.RemoveAll(checkout); err != nil {
		return false, fmt.Errorf("removing checkout: %w", err)
	}
	if err := g.clone(ctx, mirror, checkout, commit); err != nil {
		// Leave nothing half-cloned for the next pass to mistake for a checkout.
		_ = os.RemoveAll(checkout)
		return false, err
	}
	return true, nil
}

// uploadPack is the command git runs on the mirror's side of a clone or fetch.
// That child does not inherit the safe.directory setting of GIT_CONFIG_COUNT
// in git 2.39 (the image's) and refuses a mirror owned by another user, so the
// setting is part of the command itself.
const uploadPack = "--upload-pack=git -c 'safe.directory=*' upload-pack"

func (g *Git) update(ctx context.Context, checkout, commit string) error {
	env := g.checkoutEnv(checkout)
	if _, err := g.run(ctx, checkout, env, "fetch", "--force", uploadPack, "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		return fmt.Errorf("fetching: %w", err)
	}
	return g.checkout(ctx, checkout, commit)
}

func (g *Git) clone(ctx context.Context, mirror, checkout, commit string) error {
	parent := filepath.Dir(checkout)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("creating checkout parent: %w", err)
	}
	if _, err := g.run(ctx, parent, g.env("", ""), "clone", "--shared", "--no-checkout", uploadPack, "--", mirror, checkout); err != nil {
		return fmt.Errorf("cloning mirror: %w", err)
	}
	return g.checkout(ctx, checkout, commit)
}

func (g *Git) checkout(ctx context.Context, checkout, commit string) error {
	if _, err := g.run(ctx, checkout, g.checkoutEnv(checkout), "checkout", "--force", "--detach", commit, "--"); err != nil {
		return fmt.Errorf("checking out %s: %w", commit, err)
	}
	return nil
}

// TrackedFiles lists the files the checkout's HEAD tracks, slash-separated
// and relative to the checkout.
func (g *Git) TrackedFiles(ctx context.Context, checkoutDir string) ([]string, error) {
	checkout, err := filepath.Abs(checkoutDir)
	if err != nil {
		return nil, fmt.Errorf("resolving checkout path: %w", err)
	}
	out, err := g.run(ctx, checkout, g.checkoutEnv(checkout), "ls-files", "-z")
	if err != nil {
		return nil, fmt.Errorf("listing tracked files: %w", err)
	}
	return splitNUL(out), nil
}

// ChangedFiles lists the paths that differ between commits from and to, both
// present in the checkout; a path deleted or renamed away is listed too. An
// empty from (nothing was checked out before) returns nil.
func (g *Git) ChangedFiles(ctx context.Context, checkoutDir, from, to string) ([]string, error) {
	if from == "" {
		return nil, nil
	}
	if !commitPattern.MatchString(from) || !commitPattern.MatchString(to) {
		return nil, fmt.Errorf("listing changed files: %q and %q must be full commit ids", from, to)
	}
	checkout, err := filepath.Abs(checkoutDir)
	if err != nil {
		return nil, fmt.Errorf("resolving checkout path: %w", err)
	}
	out, err := g.run(ctx, checkout, g.checkoutEnv(checkout), "diff", "--name-only", "--no-renames", "-z", from, to, "--")
	if err != nil {
		return nil, fmt.Errorf("listing changed files: %w", err)
	}
	return splitNUL(out), nil
}

// IgnoredTracked lists the tracked files that the checkout's ignore rules
// match (force-added generated code, say), slash-separated and relative to
// the checkout. Serena leaves them out of its index.
func (g *Git) IgnoredTracked(ctx context.Context, checkoutDir string) ([]string, error) {
	checkout, err := filepath.Abs(checkoutDir)
	if err != nil {
		return nil, fmt.Errorf("resolving checkout path: %w", err)
	}
	out, err := g.run(ctx, checkout, g.checkoutEnv(checkout), "ls-files", "-z", "--cached", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("listing ignored tracked files: %w", err)
	}
	return splitNUL(out), nil
}

func splitNUL(out []byte) []string {
	var files []string
	for _, f := range bytes.Split(out, []byte{0}) {
		if len(f) > 0 {
			files = append(files, string(f))
		}
	}
	return files
}
