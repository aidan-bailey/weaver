// Package gitmirror keeps read-only bare git mirrors of upstream
// repositories. It is the only code in Weaver that runs git, and it cannot
// push: its runner starts only the subcommands in allowedSubcommands.
package gitmirror

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Sentinel errors.
var (
	ErrHostBlocked          = errors.New("mirror host blocked")
	ErrTimeout              = errors.New("mirror fetch timed out")
	ErrSubcommandNotAllowed = errors.New("git subcommand not allowed")
)

// pushURL makes even a hand-run git push from a mirror fail.
const pushURL = "no-push://weaver-mirror-is-read-only"

// Resolver looks up a host's addresses.
type Resolver func(ctx context.Context, host string) ([]net.IP, error)

// Options configures a Mirror.
type Options struct {
	AllowFileProtocol bool     // tests only: allow file:// upstreams, which skip the host check
	Resolve           Resolver // nil = the system resolver
	GitPath           string   // "" = "git" on PATH
}

// Mirror creates, fetches and inspects bare mirrors.
type Mirror struct {
	r       runner
	resolve Resolver
	// hostCheck is checkHost; in-package tests replace it to reach an
	// httptest server on loopback.
	hostCheck func(ctx context.Context, rawURL string, resolve Resolver) (string, error)
}

// New creates a Mirror.
func New(opts Options) *Mirror {
	m := &Mirror{r: runner{gitPath: opts.GitPath, allowFile: opts.AllowFileProtocol}, resolve: opts.Resolve, hostCheck: checkHost}
	if m.r.gitPath == "" {
		m.r.gitPath = "git"
	}
	if m.resolve == nil {
		m.resolve = defaultResolver
	}
	return m
}

// Ensure makes dir a bare mirror of url. A new mirror is built in a
// temporary sibling and renamed into place, so a crash never leaves a
// half-made mirror at dir; an existing one has its URL updated if it changed
// (url with .git appended, which Fetch may have switched to, counts as
// unchanged).
func (m *Mirror) Ensure(ctx context.Context, dir, url string) error {
	if _, err := os.Stat(dir); err == nil {
		cur, err := m.r.run(ctx, runOpts{dir: dir}, "config", "--get", "remote.origin.url")
		if cur = strings.TrimSpace(cur); err == nil && (cur == url || cur == url+".git") {
			return nil
		}
		if _, err := m.r.run(ctx, runOpts{dir: dir}, "config", "remote.origin.url", url); err != nil {
			return fmt.Errorf("updating mirror url: %w", err)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking mirror dir: %w", err)
	}

	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, mirrorDirMode); err != nil {
		return fmt.Errorf("creating mirror parent: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-")
	if err != nil {
		return fmt.Errorf("creating temp mirror dir: %w", err)
	}
	if err := openToReaders(tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := m.initBare(ctx, tmp, url); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("moving mirror into place: %w", err)
	}
	return nil
}

// mirrorDirMode is the mode of a mirror's top directory and its parent: the
// Serena service reads the mirrors as another user through a read-only mount,
// and os.MkdirTemp makes 0700. Everything git writes below follows the
// process umask (files 0644 or 0444, directories 0755 under the usual 022).
const mirrorDirMode = 0o755

// openToReaders gives dir mirrorDirMode when it has another mode, as the
// mirrors made before the mode was set (0700) have.
func openToReaders(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("checking mirror dir: %w", err)
	}
	if fi.Mode().Perm() == mirrorDirMode {
		return nil
	}
	if err := os.Chmod(dir, mirrorDirMode); err != nil {
		return fmt.Errorf("opening mirror dir to readers: %w", err)
	}
	return nil
}

func (m *Mirror) initBare(ctx context.Context, dir, url string) error {
	o := runOpts{dir: dir}
	steps := [][]string{
		{"init", "--bare", "--quiet"},
		{"config", "remote.origin.url", url},
		{"config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*"},
		{"config", "--add", "remote.origin.fetch", "+refs/tags/*:refs/tags/*"},
		{"config", "remote.origin.pushurl", pushURL},
	}
	for _, args := range steps {
		if _, err := m.r.run(ctx, o, args...); err != nil {
			return fmt.Errorf("initializing mirror: %w", err)
		}
	}
	return nil
}

// Fetch brings the mirror at dir up to date with its upstream: branches and
// tags, pruned, with HEAD following upstream's default branch. token may be
// empty. The upstream's host (after any insteadOf rewrite) must pass
// checkHost before git connects. An upstream that redirects a URL without
// .git (GitLab does) is retried once with .git appended, and the mirror
// keeps that URL when it works. A mirror made with a narrower mode than
// mirrorDirMode is opened first.
func (m *Mirror) Fetch(ctx context.Context, dir, token string) error {
	if err := openToReaders(dir); err != nil {
		return err
	}
	o, err := m.fetchRefs(ctx, dir, token)
	if errors.Is(err, errRedirect) {
		o, err = m.retryWithGitSuffix(ctx, dir, token, err)
	}
	if err != nil {
		return err
	}
	out, err := m.r.run(ctx, o, "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return fmt.Errorf("reading upstream HEAD: %w", err)
	}
	branch := parseSymref(out)
	if branch == "" {
		branch, err = m.fallbackHead(ctx, dir)
		if err != nil || branch == "" {
			return err
		}
	}
	if _, err := m.r.run(ctx, runOpts{dir: dir}, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("pointing HEAD at %s: %w", branch, err)
	}
	return nil
}

// fetchRefs checks the upstream's host and fetches its branches and tags. It
// returns the options (token and pinned address) later calls to the same
// upstream use.
func (m *Mirror) fetchRefs(ctx context.Context, dir, token string) (runOpts, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "ls-remote", "--get-url", "origin")
	if err != nil {
		return runOpts{}, fmt.Errorf("reading mirror url: %w", err)
	}
	effective := strings.TrimSpace(out)
	pin := ""
	if !(m.r.allowFile && strings.HasPrefix(effective, "file://")) {
		if pin, err = m.hostCheck(ctx, effective, m.resolve); err != nil {
			return runOpts{}, err
		}
	}
	o := runOpts{dir: dir, token: token, pin: pin}
	if _, err := m.r.run(ctx, o, "fetch", "--prune", "--prune-tags", "--quiet", "origin"); err != nil {
		return runOpts{}, fmt.Errorf("fetching: %w", err)
	}
	return o, nil
}

// retryWithGitSuffix points the mirror at its URL plus .git and fetches
// again, re-checking the host. When that fails too, or the URL already ends
// in .git, it restores the URL and returns firstErr.
func (m *Mirror) retryWithGitSuffix(ctx context.Context, dir, token string, firstErr error) (runOpts, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "config", "--get", "remote.origin.url")
	url := strings.TrimSpace(out)
	if err != nil || strings.HasSuffix(url, ".git") {
		return runOpts{}, firstErr
	}
	if _, err := m.r.run(ctx, runOpts{dir: dir}, "config", "remote.origin.url", url+".git"); err != nil {
		return runOpts{}, firstErr
	}
	o, err := m.fetchRefs(ctx, dir, token)
	if err != nil {
		_, _ = m.r.run(ctx, runOpts{dir: dir}, "config", "remote.origin.url", url)
		return runOpts{}, firstErr
	}
	return o, nil
}

// parseSymref returns the branch in "ref: refs/heads/<b>\tHEAD", or "".
func parseSymref(out string) string {
	for _, line := range strings.Split(out, "\n") {
		ref, target, ok := strings.Cut(line, "\t")
		if !ok || target != "HEAD" || !strings.HasPrefix(ref, "ref: refs/heads/") {
			continue
		}
		return strings.TrimPrefix(ref, "ref: refs/heads/")
	}
	return ""
}

// fallbackHead picks a branch for an unborn HEAD when upstream does not
// report its default (a dumb-HTTP server): main, else master, else the first
// branch. It returns "" when HEAD already resolves or there are no branches.
func (m *Mirror) fallbackHead(ctx context.Context, dir string) (string, error) {
	if _, err := m.r.run(ctx, runOpts{dir: dir}, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		return "", nil
	}
	out, err := m.r.run(ctx, runOpts{dir: dir}, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return "", fmt.Errorf("listing branches: %w", err)
	}
	branches := strings.Fields(out)
	for _, want := range []string{"main", "master"} {
		for _, b := range branches {
			if b == want {
				return b, nil
			}
		}
	}
	if len(branches) > 0 {
		return branches[0], nil
	}
	return "", nil
}

// Inspect reads the mirror's default branch, its head commit, the number of
// branches and the size on disk. An empty mirror has no head.
func (m *Mirror) Inspect(ctx context.Context, dir string) (model.MirrorInfo, error) {
	o := runOpts{dir: dir}
	var info model.MirrorInfo
	if out, err := m.r.run(ctx, o, "symbolic-ref", "--short", "HEAD"); err == nil {
		info.DefaultBranch = strings.TrimSpace(out)
	}
	if out, err := m.r.run(ctx, o, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		info.HeadSHA = strings.TrimSpace(out)
	}
	out, err := m.r.run(ctx, o, "for-each-ref", "--format=x", "refs/heads")
	if err != nil {
		return model.MirrorInfo{}, fmt.Errorf("counting branches: %w", err)
	}
	info.BranchCount = len(strings.Fields(out))
	out, err = m.r.run(ctx, o, "count-objects", "-v")
	if err != nil {
		return model.MirrorInfo{}, fmt.Errorf("measuring mirror: %w", err)
	}
	info.SizeBytes = parseCountObjects(out)
	return info, nil
}

// parseCountObjects sums the loose ("size") and packed ("size-pack") KiB
// that git count-objects -v reports, in bytes.
func parseCountObjects(out string) int64 {
	var kib int64
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ": ")
		if !ok || (key != "size" && key != "size-pack") {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64); err == nil {
			kib += n
		}
	}
	return kib * 1024
}
