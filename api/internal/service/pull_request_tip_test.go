package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// prMirror is a fake PullRequestMirror: refs maps a branch name to its commit,
// a ref in errs answers that error instead, and mergeBase is what MergeBase
// answers (mergeBaseErr when set).
type prMirror struct {
	missing      bool
	refs         map[string]string
	errs         map[string]error
	defaultName  string
	mergeBase    string
	mergeBaseErr error
}

func (m *prMirror) Exists(uuid.UUID) bool { return !m.missing }

func (m *prMirror) Resolve(_ context.Context, _ uuid.UUID, ref string) (model.CodeRef, error) {
	if ref == "" {
		ref = m.defaultName
	}
	if err := m.errs[ref]; err != nil {
		return model.CodeRef{}, err
	}
	c, ok := m.refs[ref]
	if !ok {
		return model.CodeRef{}, fmt.Errorf("%w: %s", gitmirror.ErrRefNotFound, ref)
	}
	return model.CodeRef{Name: ref, Commit: c}, nil
}

func (m *prMirror) MergeBase(context.Context, uuid.UUID, string, string) (string, error) {
	return m.mergeBase, m.mergeBaseErr
}

const (
	tipHead  = "1111111111111111111111111111111111111111"
	tipBase  = "2222222222222222222222222222222222222222"
	tipMerge = "3333333333333333333333333333333333333333"
)

func TestReadPullRequestTip_NilOrMissingMirror(t *testing.T) {
	got, err := readPullRequestTip(context.Background(), nil, uuid.New(), "feat", "main")
	if err != nil || got != (pullRequestTip{}) {
		t.Fatalf("nil mirror: got %+v, %v", got, err)
	}
	got, err = readPullRequestTip(context.Background(), &prMirror{missing: true}, uuid.New(), "feat", "main")
	if err != nil || got != (pullRequestTip{}) {
		t.Fatalf("missing mirror: got %+v, %v", got, err)
	}
}

func TestReadPullRequestTip_BranchMissing(t *testing.T) {
	m := &prMirror{refs: map[string]string{"main": tipBase}}
	got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
	if err != nil || got.Found {
		t.Fatalf("got %+v, %v; want not found", got, err)
	}
}

func TestReadPullRequestTip_Ahead(t *testing.T) {
	m := &prMirror{refs: map[string]string{"feat": tipHead, "main": tipBase}, mergeBase: tipMerge}
	got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
	want := pullRequestTip{Found: true, Head: tipHead, MergeBase: tipMerge}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestReadPullRequestTip_OnBase(t *testing.T) {
	m := &prMirror{refs: map[string]string{"feat": tipHead, "main": tipBase}, mergeBase: tipHead}
	got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
	want := pullRequestTip{Found: true, Head: tipHead, OnBase: true}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestReadPullRequestTip_BaseMissingOrUnrelated(t *testing.T) {
	want := pullRequestTip{Found: true, Head: tipHead}
	t.Run("base missing", func(t *testing.T) {
		m := &prMirror{refs: map[string]string{"feat": tipHead}}
		got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("no merge base", func(t *testing.T) {
		m := &prMirror{refs: map[string]string{"feat": tipHead, "main": tipBase}}
		got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("merge base commit pruned", func(t *testing.T) {
		m := &prMirror{refs: map[string]string{"feat": tipHead, "main": tipBase}, mergeBaseErr: gitmirror.ErrRefNotFound}
		got, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main")
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	})
}

func TestReadPullRequestTip_OtherErrorsPass(t *testing.T) {
	boom := errors.New("git exploded")
	m := &prMirror{refs: map[string]string{"main": tipBase}, errs: map[string]error{"feat": boom}}
	if _, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main"); !errors.Is(err, boom) {
		t.Fatalf("head error: got %v, want %v", err, boom)
	}
	m = &prMirror{refs: map[string]string{"feat": tipHead, "main": tipBase}, mergeBaseErr: boom}
	if _, err := readPullRequestTip(context.Background(), m, uuid.New(), "feat", "main"); !errors.Is(err, boom) {
		t.Fatalf("merge base error: got %v, want %v", err, boom)
	}
}
