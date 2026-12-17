// Package gitmirror keeps bare git copies of upstream repositories that
// Weaver hosts. Upstream's branches are fetched into refs/upstream/heads/*;
// Weaver's own branches live in refs/heads/*. It is the only code in Weaver
// that runs git. Its fetching runner starts only the subcommands in
// allowedSubcommands, and none of them writes to a remote. The one write to an
// upstream is Mirror.Send, which a namespace owner or admin starts by pressing
// Send to GitHub: a push-only runner, one branch, the commit they confirmed,
// as a fast-forward or a new branch, never a force, a deletion or a tag.
package gitmirror

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Sentinel errors.
var (
	ErrHostBlocked          = errors.New("mirror host blocked")
	ErrTimeout              = errors.New("mirror fetch timed out")
	ErrSubcommandNotAllowed = errors.New("git subcommand not allowed")
	ErrUnknownLayout        = errors.New("mirror layout version not known")
)

// pushURL makes even a hand-run git push from a mirror fail.
const pushURL = "no-push://weaver-mirror-is-read-only"

// LayoutFile, in a mirror's directory, holds layoutVersion once the mirror is
// in the fork layout: upstream's branches in refs/upstream/heads/*, Weaver's
// own in refs/heads/*. It is written last, so a conversion cut short is
// finished by the next Ensure.
const LayoutFile = "weaver-layout"

const layoutVersion = "2"

// followedPrefix holds, per branch, the upstream tip Weaver's branch was last
// judged against: the follow step's memory, which a failed sync cannot lose.
const followedPrefix = "refs/weaver/followed/"

// upstreamHeadsPrefix is where a fetch stores upstream's branches.
const upstreamHeadsPrefix = "refs/upstream/heads/"

// oldHeadsRefspec is the fetch refspec of a mirror made before the fork
// layout, which stored upstream's branches in refs/heads/*.
const oldHeadsRefspec = "+refs/heads/*:refs/heads/*"

// fetchRefspecs are the fetch refspecs of a mirror in the fork layout.
var fetchRefspecs = []string{"+refs/heads/*:" + upstreamHeadsPrefix + "*", "+refs/tags/*:refs/tags/*"}

// CheckLayout reports whether dir holds a mirror in the fork layout. A missing
// LayoutFile, or an empty one (a write cut short), is a mirror not converted
// yet: false and no error. A file holding any other text is a version this
// build does not know, which a newer Weaver may have written: false and an
// error wrapping ErrUnknownLayout, so nothing converts or removes it.
func CheckLayout(dir string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, LayoutFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", LayoutFile, err)
	}
	switch v := strings.TrimSpace(string(b)); v {
	case layoutVersion:
		return true, nil
	case "":
		return false, nil
	default:
		return false, fmt.Errorf("%w: %s in %s holds %q", ErrUnknownLayout, LayoutFile, dir, v)
	}
}

// HasLayout reports whether dir holds a mirror in the fork layout. Only a file
// holding the current version counts: a mirror whose version is unknown has no
// layout this build can serve a push into.
func HasLayout(dir string) bool {
	ok, err := CheckLayout(dir)
	return ok && err == nil
}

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
	push    pushRunner // starts git push, for Send and nothing else
	resolve Resolver
	// hostCheck is checkHost; in-package tests replace it to reach an
	// httptest server on loopback.
	hostCheck func(ctx context.Context, rawURL string, resolve Resolver) (string, error)
	// afterFollowRead is a test hook, nil in production: follow calls it
	// after reading the refs and before its first write.
	afterFollowRead func()
}

// New creates a Mirror.
func New(opts Options) *Mirror {
	m := &Mirror{r: runner{gitPath: opts.GitPath, allowFile: opts.AllowFileProtocol}, resolve: opts.Resolve, hostCheck: checkHost}
	if m.r.gitPath == "" {
		m.r.gitPath = "git"
	}
	m.push = pushRunner{base: m.r}
	if m.resolve == nil {
		m.resolve = defaultResolver
	}
	return m
}

// Ensure makes dir a bare mirror of url in the fork layout. A new mirror is
// built in a temporary sibling and renamed into place, so a crash never
// leaves a half-made mirror at dir; an existing one has its URL updated if it
// changed (url with .git appended, which Fetch may have switched to, counts
// as unchanged) and is converted to the fork layout when LayoutFile is
// missing. An existing mirror whose LayoutFile holds a version this build does
// not know is left as it is and Ensure returns an error wrapping
// ErrUnknownLayout.
func (m *Mirror) Ensure(ctx context.Context, dir, url string) error {
	if _, err := os.Stat(dir); err == nil {
		converted, err := CheckLayout(dir)
		if err != nil {
			return fmt.Errorf("checking mirror layout: %w", err)
		}
		cur, err := m.r.run(ctx, runOpts{dir: dir}, "config", "--get", "remote.origin.url")
		if cur = strings.TrimSpace(cur); err != nil || (cur != url && cur != url+".git") {
			if _, err := m.r.run(ctx, runOpts{dir: dir}, "config", "remote.origin.url", url); err != nil {
				return fmt.Errorf("updating mirror url: %w", err)
			}
		}
		if !converted {
			return m.convert(ctx, dir)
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
		{"config", "remote.origin.pushurl", pushURL},
	}
	steps = append(steps, fetchRefspecSteps()...)
	for _, args := range steps {
		if _, err := m.r.run(ctx, o, args...); err != nil {
			return fmt.Errorf("initializing mirror: %w", err)
		}
	}
	return writeLayout(dir)
}

// fetchRefspecSteps are the git config calls that store fetchRefspecs: the
// first replaces any refspec already set, the rest add to it.
func fetchRefspecSteps() [][]string {
	var steps [][]string
	for i, spec := range fetchRefspecs {
		if i == 0 {
			steps = append(steps, []string{"config", "--replace-all", "remote.origin.fetch", spec})
		} else {
			steps = append(steps, []string{"config", "--add", "remote.origin.fetch", spec})
		}
	}
	return steps
}

func writeLayout(dir string) error {
	if err := os.WriteFile(filepath.Join(dir, LayoutFile), []byte(layoutVersion+"\n"), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", LayoutFile, err)
	}
	return nil
}

// convert moves a mirror made before the fork layout into it, in place. Each
// step is safe to repeat and LayoutFile comes last, so a conversion cut short
// is finished by the next call. The branch copy runs only while the fetch
// refspec is still the old one: once it is new, refs/upstream/heads/* and
// refs/weaver/followed/* may hold what a fetch and a follow step stored, which
// a copy would overwrite. It copies each branch to both, so the first follow
// step sees every branch as untouched.
func (m *Mirror) convert(ctx context.Context, dir string) error {
	o := runOpts{dir: dir}
	out, err := m.r.run(ctx, o, "config", "--get-all", "remote.origin.fetch")
	if err != nil {
		return fmt.Errorf("reading mirror refspecs: %w", err)
	}
	if slices.Contains(strings.Fields(out), oldHeadsRefspec) {
		out, err := m.r.run(ctx, o, "for-each-ref", "--format=%(refname:lstrip=2) %(objectname)", "refs/heads")
		if err != nil {
			return fmt.Errorf("listing branches to convert: %w", err)
		}
		for _, line := range strings.Split(out, "\n") {
			name, oid, ok := strings.Cut(strings.TrimSpace(line), " ")
			if !ok {
				continue
			}
			for _, prefix := range []string{upstreamHeadsPrefix, followedPrefix} {
				if _, err := m.r.run(ctx, o, "update-ref", prefix+name, oid); err != nil {
					return fmt.Errorf("copying branch %s to %s: %w", name, prefix, err)
				}
			}
		}
	}
	for _, args := range fetchRefspecSteps() {
		if _, err := m.r.run(ctx, o, args...); err != nil {
			return fmt.Errorf("setting mirror refspecs: %w", err)
		}
	}
	return writeLayout(dir)
}

// Fetch brings the mirror at dir up to date with its upstream. It fetches
// upstream's branches (into refs/upstream/heads/*) and tags (pruned), then
// moves Weaver's branches (refs/heads/*) to follow upstream's wherever they
// hold nothing upstream lacks (see follow), and points HEAD at Weaver's
// branch named as upstream's default when Weaver has it. A sync that fails
// anywhere leaves what follow remembers (refs/weaver/followed/*) as it was,
// so the next one judges every branch it didn't reach. token may be empty.
// The upstream's host (after any insteadOf rewrite) must pass checkHost before
// git connects. An upstream that redirects a URL without .git (GitLab does)
// is retried once with .git appended, and the mirror keeps that URL when it
// works. A mirror made with a narrower mode than mirrorDirMode is opened
// first.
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
	if err := m.follow(ctx, dir, branch); err != nil {
		return err
	}
	if branch == "" {
		branch, err = m.fallbackHead(ctx, dir)
		if err != nil || branch == "" {
			return err
		}
	}
	// Weaver may lack the default branch (it was deleted in Weaver and the
	// follow step couldn't recreate it): HEAD then stays where it was.
	tip, err := m.readRef(ctx, dir, localHeadsPrefix+branch)
	if err != nil {
		return err
	}
	if tip == "" {
		log.Ctx(ctx).Warn().Str("branch", branch).Msg("mirror: upstream's default branch is not among Weaver's branches; HEAD left as it was")
		return nil
	}
	if _, err := m.r.run(ctx, runOpts{dir: dir}, "symbolic-ref", "HEAD", localHeadsPrefix+branch); err != nil {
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
