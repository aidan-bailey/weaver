package gitmirror

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/rs/zerolog/log"
)

const localHeadsPrefix = "refs/heads/"

// followOp is what the follow step does to one of Weaver's branches.
type followOp int

const (
	followNone followOp = iota
	followCreate
	followMove
	followDelete
)

// decideFollow says what to do with Weaver's branch, given the commit IDs of
// upstream's branch before this fetch (o), after it (u) and of Weaver's branch
// (l); "" is a missing ref. A branch moves only where it holds nothing
// upstream lacks:
//
//	u missing: delete l when it equals o, else leave it.
//	u exists, l missing: create it for a new upstream branch (o missing) or the
//	  default branch, else leave it (it was deleted in Weaver).
//	l equals u: nothing. l equals o (untouched): move to u. l an ancestor of u:
//	  move to u. Anything else (ahead or diverged): leave it.
//
// ancestor runs only when l != "" and l != u and l != o and u != "".
func decideFollow(o, u, l string, isDefault bool, ancestor func() (bool, error)) (followOp, error) {
	if u == "" {
		if o != "" && l == o {
			return followDelete, nil
		}
		return followNone, nil
	}
	switch {
	case l == u:
		return followNone, nil
	case l == "":
		if o == "" || isDefault {
			return followCreate, nil
		}
		return followNone, nil
	case l == o:
		return followMove, nil
	}
	behind, err := ancestor()
	if err != nil {
		return followNone, err
	}
	if behind {
		return followMove, nil
	}
	return followNone, nil
}

// refs lists the refs under prefix as short name (the prefix cut) to commit ID.
func (m *Mirror) refs(ctx context.Context, dir, prefix string) (map[string]string, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "for-each-ref", "--format=%(refname) %(objectname)", strings.TrimSuffix(prefix, "/"))
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", prefix, err)
	}
	res := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		name, oid, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !strings.HasPrefix(name, prefix) {
			continue
		}
		res[strings.TrimPrefix(name, prefix)] = oid
	}
	return res, nil
}

// follow moves Weaver's branches (refs/heads/*) to follow upstream's
// (refs/upstream/heads/*) where they hold nothing upstream lacks. For each
// branch it judges Weaver's branch against two upstream tips: the one the
// branch was last judged against (refs/weaver/followed/*) and the one just
// fetched. defaultBranch is upstream's default, "" when unknown, which always
// exists in Weaver's branches afterwards. Every write to a branch is
// update-ref with the old value given, so a push that lands after the read
// wins and the next sync decides again.
//
// Once a branch is judged, and its write, if any, succeeded or lost a race,
// its followed ref is set to the fetched tip (or deleted when upstream no
// longer has the branch). A branch whose write failed for another reason
// keeps its old followed ref, so the next sync judges it again, and so does a
// branch the step never reached: a sync cut short loses nothing. A failed
// write is logged and skipped; follow returns an error only when reading refs
// fails or ctx is done.
func (m *Mirror) follow(ctx context.Context, dir string, defaultBranch string) error {
	old, err := m.refs(ctx, dir, followedPrefix)
	if err != nil {
		return err
	}
	upstream, err := m.refs(ctx, dir, upstreamHeadsPrefix)
	if err != nil {
		return err
	}
	local, err := m.refs(ctx, dir, localHeadsPrefix)
	if err != nil {
		return err
	}
	if m.afterFollowRead != nil {
		m.afterFollowRead()
	}
	names := make([]string, 0, len(old)+len(upstream))
	for n := range old {
		names = append(names, n)
	}
	for n := range upstream {
		if _, ok := old[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("following upstream: %w", err)
		}
		o, u, l := old[n], upstream[n], local[n]
		ancestor := func() (bool, error) { return m.isAncestor(ctx, dir, l, u) }
		op, err := decideFollow(o, u, l, n == defaultBranch, ancestor)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("branch", n).Msg("mirror follow: comparing branch with upstream's; left as is")
			continue
		}
		if !m.applyFollow(ctx, dir, n, op, u, l) {
			continue
		}
		if err := m.recordFollowed(ctx, dir, n, o, u); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("following upstream: %w", ctx.Err())
			}
			log.Ctx(ctx).Warn().Err(err).Str("branch", n).Msg("mirror follow: could not record the followed tip; the next sync judges the branch again")
		}
	}
	return nil
}

// applyFollow does op to Weaver's branch n and reports whether the branch is
// settled for this sync: the write succeeded, was not needed, or lost a race
// to a push. It is false when the write failed for another reason.
func (m *Mirror) applyFollow(ctx context.Context, dir, n string, op followOp, u, l string) bool {
	var args []string
	switch op {
	case followCreate:
		args = []string{"update-ref", localHeadsPrefix + n, u, strings.Repeat("0", len(u))}
	case followMove:
		args = []string{"update-ref", localHeadsPrefix + n, u, l}
	case followDelete:
		args = []string{"update-ref", "-d", localHeadsPrefix + n, l}
	default:
		return true
	}
	_, err := m.r.run(ctx, runOpts{dir: dir}, args...)
	if err == nil {
		return true
	}
	cur, rerr := m.readRef(ctx, dir, localHeadsPrefix+n)
	switch {
	case rerr != nil:
		log.Ctx(ctx).Warn().Err(err).AnErr("reread", rerr).Str("branch", n).Msg("mirror follow: could not update branch; left as is")
		return false
	case cur != l:
		log.Ctx(ctx).Debug().Str("branch", n).Msg("mirror follow: branch changed since it was read; left as is")
		return true
	}
	log.Ctx(ctx).Warn().Err(err).Str("branch", n).Msg("mirror follow: could not update branch; left as is")
	return false
}

// recordFollowed sets branch n's followed ref to u, deleting it when u is "".
// o is what it holds now.
func (m *Mirror) recordFollowed(ctx context.Context, dir, n, o, u string) error {
	if o == u {
		return nil
	}
	args := []string{"update-ref", followedPrefix + n, u}
	if u == "" {
		args = []string{"update-ref", "-d", followedPrefix + n}
	}
	if _, err := m.r.run(ctx, runOpts{dir: dir}, args...); err != nil {
		return fmt.Errorf("recording followed tip of %s: %w", n, err)
	}
	return nil
}

// readRef returns the commit ID of ref, or "" when the ref does not exist. Any
// other failure is an error.
func (m *Mirror) readRef(ctx context.Context, dir, ref string) (string, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "rev-parse", "--verify", "--quiet", ref)
	if err == nil {
		return strings.TrimSpace(out), nil
	}
	if exitCode(err) == 1 {
		return "", nil
	}
	return "", fmt.Errorf("reading %s: %w", ref, err)
}

// exitCode returns the exit status of the git process err came from, or -1.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// isAncestor reports whether commit a is an ancestor of commit b.
func (m *Mirror) isAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	_, err := m.r.run(ctx, runOpts{dir: dir}, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	if exitCode(err) == 1 {
		return false, nil
	}
	return false, fmt.Errorf("comparing %s with %s: %w", a, b, err)
}

// HasOwnWork reports whether some branch in refs/heads reaches a commit that
// no ref in refs/upstream/heads does.
func (m *Mirror) HasOwnWork(ctx context.Context, dir string) (bool, error) {
	out, err := m.r.run(ctx, runOpts{dir: dir}, "rev-list", "-n", "1", "--branches", "--not", "--glob="+upstreamHeadsPrefix+"*")
	if err != nil {
		return false, fmt.Errorf("looking for own work: %w", err)
	}
	return strings.TrimSpace(out) != "", nil
}
