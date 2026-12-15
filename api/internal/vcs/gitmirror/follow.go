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
// (refs/upstream/heads/*) where they hold nothing upstream lacks; old holds
// upstream's branches as they were before the fetch. defaultBranch is
// upstream's default, "" when unknown, which always exists in Weaver's
// branches afterwards. Every write is update-ref with the old value given, so
// a push that lands after the read wins and the next sync decides again. A
// failed write is logged and skipped; only a failure to read refs is returned.
func (m *Mirror) follow(ctx context.Context, dir string, old map[string]string, defaultBranch string) error {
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
		o, u, l := old[n], upstream[n], local[n]
		ancestor := func() (bool, error) { return m.isAncestor(ctx, dir, l, u) }
		op, err := decideFollow(o, u, l, n == defaultBranch, ancestor)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("branch", n).Msg("mirror follow: comparing branch with upstream's; left as is")
			continue
		}
		var args []string
		switch op {
		case followCreate:
			args = []string{"update-ref", localHeadsPrefix + n, u, strings.Repeat("0", len(u))}
		case followMove:
			args = []string{"update-ref", localHeadsPrefix + n, u, l}
		case followDelete:
			args = []string{"update-ref", "-d", localHeadsPrefix + n, l}
		default:
			continue
		}
		if _, err := m.r.run(ctx, runOpts{dir: dir}, args...); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("following upstream: %w", ctx.Err())
			}
			m.logFailedWrite(ctx, dir, n, l, err)
		}
	}
	return nil
}

// logFailedWrite says why a follow write failed: a push moved the branch
// since the read (debug; the next sync decides again), or the write is
// impossible (a warning, as with a branch feat and a new upstream feat/x).
func (m *Mirror) logFailedWrite(ctx context.Context, dir, name, was string, err error) {
	cur := ""
	if out, rerr := m.r.run(ctx, runOpts{dir: dir}, "rev-parse", "--verify", "--quiet", localHeadsPrefix+name); rerr == nil {
		cur = strings.TrimSpace(out)
	}
	if cur != was {
		log.Ctx(ctx).Debug().Str("branch", name).Msg("mirror follow: branch changed since it was read; left as is")
		return
	}
	log.Ctx(ctx).Warn().Err(err).Str("branch", name).Msg("mirror follow: could not update branch; left as is")
}

// isAncestor reports whether commit a is an ancestor of commit b.
func (m *Mirror) isAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	_, err := m.r.run(ctx, runOpts{dir: dir}, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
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
