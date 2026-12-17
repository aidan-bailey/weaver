package gitmirror

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// BranchTips returns the commit of Weaver's branch (refs/heads/<branch>) and of
// upstream's as last synced (refs/upstream/heads/<branch>); each is "" when the
// ref is missing. Never a tag. The error wraps ErrInvalidRef or ErrMirrorMissing.
func (r *Reader) BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error) {
	if err := ValidateRef(branch); err != nil {
		return "", "", err
	}
	// ValidateRef lets a leading '+' through, which a refspec would read as a
	// force; it is no part of a branch name here.
	if branch[0] == '+' {
		return "", "", fmt.Errorf("%w: %q", ErrInvalidRef, branch)
	}
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return "", "", err
	}
	if local, err = r.revParseCommit(ctx, dir, "refs/heads/"+branch); err != nil {
		return "", "", err
	}
	if upstream, err = r.revParseCommit(ctx, dir, upstreamHeadsPrefix+branch); err != nil {
		return "", "", err
	}
	return local, upstream, nil
}

// AheadBehind counts the commits reachable from local and not from upstream
// (ahead) and the reverse (behind). Both are full object IDs. The error wraps
// ErrInvalidRef, ErrRefNotFound or ErrMirrorMissing where one applies.
func (r *Reader) AheadBehind(ctx context.Context, repoID uuid.UUID, upstream, local string) (ahead, behind int, err error) {
	dir, err := r.commitsTarget(repoID, upstream, local)
	if err != nil {
		return 0, 0, err
	}
	// With upstream...local, the left count is what only upstream has (behind)
	// and the right count what only local has (ahead).
	out, _, code, err := r.runner.run(ctx, dir, 4096,
		"rev-list", "--left-right", "--count", "--end-of-options", upstream+"..."+local)
	if err != nil {
		// Both are full object IDs, so git can only call the expression
		// invalid when one of them is no commit the mirror has.
		if gitUnknownCommit(code, err) || (code == 128 && strings.Contains(err.Error(), "Invalid symmetric difference")) {
			return 0, 0, fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return 0, 0, fmt.Errorf("counting ahead and behind (exit %d): %w", code, err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 2 {
		behind, err = strconv.Atoi(fields[0])
		if err == nil {
			ahead, err = strconv.Atoi(fields[1])
		}
	} else {
		err = fmt.Errorf("%d fields", len(fields))
	}
	if err != nil || ahead < 0 || behind < 0 {
		return 0, 0, fmt.Errorf("counting ahead and behind: unexpected output %q", strings.TrimSpace(string(out)))
	}
	return ahead, behind, nil
}

// NewBranchCommits lists the commits reachable from head and from none of
// upstream's branches (refs/upstream/heads/*), newest first and capped as
// Commits is, with their full count. head must be a full object ID. The error
// wraps ErrInvalidRef, ErrRefNotFound or ErrMirrorMissing where one applies.
func (r *Reader) NewBranchCommits(ctx context.Context, repoID uuid.UUID, head string) (model.CodeCommitList, int, error) {
	dir, err := r.commitsTarget(repoID, head)
	if err != nil {
		return model.CodeCommitList{}, 0, err
	}
	// --not --glob=... --not puts upstream's branches under --not and then
	// turns it off again, so only the glob is excluded and head, which comes
	// after --end-of-options, is included.
	exclude := []string{"--not", "--glob=" + upstreamHeadsPrefix + "*", "--not", "--end-of-options", head}

	out, _, code, err := r.runner.run(ctx, dir, 4096, append([]string{"rev-list", "--count"}, exclude...)...)
	if err != nil {
		if gitUnknownCommit(code, err) {
			return model.CodeCommitList{}, 0, fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return model.CodeCommitList{}, 0, fmt.Errorf("counting new commits (exit %d): %w", code, err)
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || count < 0 {
		return model.CodeCommitList{}, 0, fmt.Errorf("counting new commits: unexpected output %q", strings.TrimSpace(string(out)))
	}

	// One more than the limit, so a list longer than it shows as cut.
	out, truncated, code, err := r.runner.run(ctx, dir, r.maxLogOut, append([]string{
		"rev-list", "--max-count=" + strconv.Itoa(r.maxCommits+1), "--format=%H%x00%an%x00%at%x00%s"}, exclude...)...)
	if err != nil {
		if gitUnknownCommit(code, err) {
			return model.CodeCommitList{}, 0, fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return model.CodeCommitList{}, 0, fmt.Errorf("listing new commits (exit %d): %w", code, err)
	}
	return r.parseCommitList(out, truncated), count, nil
}

// HasLayout reports whether the repository's mirror is in the fork layout.
func (r *Reader) HasLayout(repoID uuid.UUID) bool {
	return HasLayout(r.dir(repoID))
}
