package gitmirror

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The longest commit subject and author name returned, in characters.
const (
	maxCommitSubject = 500
	maxCommitAuthor  = 200
)

// ResolveRev resolves rev to a commit. A full object ID is read as the commit
// it names (a tag object peels to its commit), with Name "", whether or not a
// branch still points at it, so a merged branch that was deleted and pruned
// still reads. An object ID in uppercase hex, as some tools copy it, is read
// in lowercase, as git reads it. Anything else is a branch or tag name,
// resolved by Resolve. The error wraps ErrRefNotFound, ErrInvalidRef or
// ErrMirrorMissing where one applies.
func (r *Reader) ResolveRev(ctx context.Context, repoID uuid.UUID, rev string) (model.CodeRef, error) {
	lower := strings.ToLower(rev)
	if !validCommit(lower) {
		return r.Resolve(ctx, repoID, rev)
	}
	rev = lower
	dir, err := r.mirrorDir(repoID)
	if err != nil {
		return model.CodeRef{}, err
	}
	commit, err := r.revParseCommit(ctx, dir, rev)
	if err != nil {
		return model.CodeRef{}, err
	}
	if commit == "" {
		return model.CodeRef{}, fmt.Errorf("%w: commit %s", ErrRefNotFound, rev)
	}
	return model.CodeRef{Commit: commit}, nil
}

// MergeBase returns the best common ancestor of commits a and b, or "" when
// they share no history. Both must be full object IDs. The error wraps
// ErrInvalidRef, ErrRefNotFound (a commit the mirror lacks) or
// ErrMirrorMissing where one applies.
func (r *Reader) MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error) {
	dir, err := r.commitsTarget(repoID, a, b)
	if err != nil {
		return "", err
	}
	out, _, code, err := r.runner.run(ctx, dir, 4096, "merge-base", "--end-of-options", a, b)
	if err != nil {
		// merge-base exits 1, saying nothing, when there is no common ancestor.
		if code == 1 && len(bytes.TrimSpace(out)) == 0 {
			return "", nil
		}
		if gitUnknownCommit(code, err) {
			return "", fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return "", fmt.Errorf("finding the merge base (exit %d): %w", code, err)
	}
	base, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if !validCommit(base) {
		return "", fmt.Errorf("finding the merge base: unexpected output %q", base)
	}
	return base, nil
}

// Commits lists the commits reachable from head and not from base (what head
// adds, as a pull request lists them), newest first. Both must be full object
// IDs. Truncated is set when there are more than the reader's limit, or the
// output hit its cap, which leaves the oldest out. The error wraps
// ErrInvalidRef, ErrRefNotFound or ErrMirrorMissing where one applies.
func (r *Reader) Commits(ctx context.Context, repoID uuid.UUID, base, head string) (model.CodeCommitList, error) {
	dir, err := r.commitsTarget(repoID, base, head)
	if err != nil {
		return model.CodeCommitList{}, err
	}
	// One more than the limit, so a range longer than it shows as cut.
	out, truncated, code, err := r.runner.run(ctx, dir, r.maxLogOut,
		"rev-list", "--max-count="+strconv.Itoa(r.maxCommits+1),
		"--format=%H%x00%an%x00%at%x00%s", "--end-of-options", head, "^"+base)
	if err != nil {
		if gitUnknownCommit(code, err) {
			return model.CodeCommitList{}, fmt.Errorf("%w: %v", ErrRefNotFound, err)
		}
		return model.CodeCommitList{}, fmt.Errorf("listing commits (exit %d): %w", code, err)
	}
	return r.parseCommitList(out, truncated), nil
}

// parseCommitList reads the output of rev-list with the format Commits and
// NewBranchCommits ask for. truncated says the output hit its cap, which leaves
// the oldest commits out; the list is also cut at the reader's commit limit.
func (r *Reader) parseCommitList(out []byte, truncated bool) model.CodeCommitList {
	if truncated {
		// Drop the line the cut left half-written.
		if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
			out = out[:i+1]
		} else {
			out = nil
		}
	}
	list := model.CodeCommitList{Commits: []model.CodeCommit{}, Truncated: truncated}
	for _, line := range strings.Split(string(out), "\n") {
		// rev-list prints a "commit <hash>" header before each formatted line;
		// it has no NUL, so it fails this split.
		fields := strings.Split(line, "\x00")
		if len(fields) != 4 || !validCommit(fields[0]) {
			continue
		}
		at, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			continue
		}
		if len(list.Commits) == r.maxCommits {
			list.Truncated = true
			break
		}
		list.Commits = append(list.Commits, model.CodeCommit{
			Hash:       fields[0],
			Author:     cutText(fields[1], maxCommitAuthor),
			AuthoredAt: time.Unix(at, 0).UTC(),
			Subject:    cutText(fields[3], maxCommitSubject),
		})
	}
	return list
}

// commitsTarget checks that every commit is a full object ID, as Resolve
// returns, so that git can only read it as a commit and never as an option or
// a revision expression, and returns the mirror's directory.
func (r *Reader) commitsTarget(repoID uuid.UUID, commits ...string) (string, error) {
	for _, c := range commits {
		if !validCommit(c) {
			return "", fmt.Errorf("%w: commit must be a full object ID", ErrInvalidRef)
		}
	}
	return r.mirrorDir(repoID)
}

// gitUnknownCommit reports whether err is git refusing a commit it was given
// as one the mirror does not have (or that is not a commit), as opposed to any
// other failure: merge-base says "Not a valid commit name", diff and rev-list
// "bad object".
func gitUnknownCommit(code int, err error) bool {
	if code != 128 || err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Not a valid commit name") || strings.Contains(msg, "bad object") ||
		strings.Contains(msg, "Not a valid object name")
}
