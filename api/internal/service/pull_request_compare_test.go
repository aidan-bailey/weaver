package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	cmpHead  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cmpMerge = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// prCode is a PullRequestCode that records each (base, head) it is asked for
// and answers from fn.
type prCode struct {
	calls [][2]string
	fn    func(base, head string) (*RepoCodeCompare, error)
}

func (c *prCode) Compare(_ context.Context, _ *model.AuthInfo, _ uuid.UUID, base, head string) (*RepoCodeCompare, error) {
	c.calls = append(c.calls, [2]string{base, head})
	return c.fn(base, head)
}

// cmpAnswer answers every compare with the given merge base.
func cmpAnswer(mergeBase string) func(string, string) (*RepoCodeCompare, error) {
	return func(base, head string) (*RepoCodeCompare, error) {
		return &RepoCodeCompare{Base: RepoCodeRev{Commit: base}, Head: RepoCodeRev{Commit: head}, MergeBase: mergeBase}, nil
	}
}

func refNotFound(revision string) error {
	var params map[string]string
	if revision != "" {
		params = map[string]string{"revision": revision}
	}
	return model.NewKeyedError(model.ErrNotFound, "ref_not_found", "branch or tag not found", params)
}

// cmpFixture seeds a pull request in state with the stored head and, when
// withMergeBase, a stored merge base, and wires a fake code service.
func cmpFixture(t *testing.T, state string, withMergeBase bool) (*prFixture, *model.PullRequest, *prCode) {
	t.Helper()
	fx := newPRFixture(t)
	pr := fx.seed(state)
	pr.BaseBranch = "main"
	head, merge := cmpHead, cmpMerge
	pr.HeadCommit = &head
	if withMergeBase {
		pr.MergeBase = &merge
	}
	code := &prCode{fn: cmpAnswer(cmpMerge)}
	fx.svc.code = code
	return fx, pr, code
}

func (fx *prFixture) compare(pr *model.PullRequest) (*PullRequestCompare, error) {
	return fx.svc.Compare(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number)
}

func wantCalls(t *testing.T, code *prCode, want ...[2]string) {
	t.Helper()
	if len(code.calls) != len(want) {
		t.Fatalf("compare calls = %v, want %v", code.calls, want)
	}
	for i := range want {
		if code.calls[i] != want[i] {
			t.Fatalf("compare call %d = %v, want %v", i, code.calls[i], want[i])
		}
	}
}

func TestPullRequestCompare_OpenReadsBaseByName(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
	got, err := fx.compare(pr)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls(t, code, [2]string{"main", cmpHead})
	if got.AlreadyInBase {
		t.Error("AlreadyInBase = true, want false")
	}
	if got.MergeBase != cmpMerge {
		t.Errorf("MergeBase = %q, want the compare's", got.MergeBase)
	}
}

func TestPullRequestCompare_OpenAlreadyInBaseUsesStoredMergeBase(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
	code.fn = func(base, head string) (*RepoCodeCompare, error) {
		if base == "main" {
			return &RepoCodeCompare{MergeBase: head}, nil
		}
		return &RepoCodeCompare{Base: RepoCodeRev{Commit: base}, MergeBase: base}, nil
	}
	got, err := fx.compare(pr)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls(t, code, [2]string{"main", cmpHead}, [2]string{cmpMerge, cmpHead})
	if !got.AlreadyInBase {
		t.Error("AlreadyInBase = false, want true")
	}
	if got.Base.Commit != cmpMerge {
		t.Errorf("answer is the first one, want the second (base %q)", got.Base.Commit)
	}
}

func TestPullRequestCompare_OpenAlreadyInBaseWithoutMergeBase(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, false)
	code.fn = cmpAnswer(cmpHead)
	got, err := fx.compare(pr)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls(t, code, [2]string{"main", cmpHead})
	if !got.AlreadyInBase {
		t.Error("AlreadyInBase = false, want true")
	}
}

func TestPullRequestCompare_ClosedAndMergedReadStoredCommits(t *testing.T) {
	for _, state := range []string{model.PullRequestClosed, model.PullRequestMerged} {
		t.Run(state+"/stored merge base", func(t *testing.T) {
			fx, pr, code := cmpFixture(t, state, true)
			// A merge base equal to the head must not flag the stored read.
			code.fn = cmpAnswer(cmpHead)
			got, err := fx.compare(pr)
			if err != nil {
				t.Fatal(err)
			}
			wantCalls(t, code, [2]string{cmpMerge, cmpHead})
			if got.AlreadyInBase {
				t.Error("AlreadyInBase = true, want false")
			}
		})
		for _, already := range []bool{false, true} {
			name := state + "/no merge base"
			if already {
				name += "/already in base"
			}
			t.Run(name, func(t *testing.T) {
				fx, pr, code := cmpFixture(t, state, false)
				if already {
					code.fn = cmpAnswer(cmpHead)
				}
				got, err := fx.compare(pr)
				if err != nil {
					t.Fatal(err)
				}
				wantCalls(t, code, [2]string{"main", cmpHead})
				if got.AlreadyInBase != already {
					t.Errorf("AlreadyInBase = %v, want %v", got.AlreadyInBase, already)
				}
			})
		}
	}
}

func TestPullRequestCompare_NotInMirror(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, false)
	pr.HeadCommit = nil
	_, err := fx.compare(pr)
	wantKeyed(t, err, model.ErrConflict, "pull_request_not_in_mirror")
	wantCalls(t, code)
}

func TestPullRequestCompare_BaseBranchGone(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
	code.fn = func(string, string) (*RepoCodeCompare, error) { return nil, refNotFound("base") }
	_, err := fx.compare(pr)
	wantKeyed(t, err, model.ErrConflict, "pull_request_base_missing")
}

func TestPullRequestCompare_CommitsGone(t *testing.T) {
	for _, tt := range []struct {
		name  string
		state string
		merge bool
		err   error
	}{
		{"head", model.PullRequestOpen, true, refNotFound("head")},
		{"stored base", model.PullRequestMerged, true, refNotFound("base")},
		{"no revision", model.PullRequestOpen, true, refNotFound("")},
		{"head of a closed one by name", model.PullRequestClosed, false, refNotFound("head")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx, pr, code := cmpFixture(t, tt.state, tt.merge)
			code.fn = func(string, string) (*RepoCodeCompare, error) { return nil, tt.err }
			_, err := fx.compare(pr)
			wantKeyed(t, err, model.ErrNotFound, "pull_request_commits_gone")
		})
	}
}

func TestPullRequestCompare_StoredBaseGoneInSecondCall(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
	code.fn = func(base, head string) (*RepoCodeCompare, error) {
		if base == "main" {
			return &RepoCodeCompare{MergeBase: head}, nil
		}
		return nil, refNotFound("base")
	}
	_, err := fx.compare(pr)
	wantKeyed(t, err, model.ErrNotFound, "pull_request_commits_gone")
}

func TestPullRequestCompare_PassesMirrorErrors(t *testing.T) {
	for _, err := range []error{
		model.NewKeyedError(model.ErrConflict, "mirror_not_ready", "x", nil),
		model.NewKeyedError(model.ErrConflict, "repo_not_mirrored", "x", nil),
		model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "x", nil),
		model.NewKeyedError(model.ErrUnavailable, "mirror_unavailable", "x", nil),
		model.NewKeyedError(model.ErrConflict, "no_merge_base", "x", nil),
		model.ErrNotFound,
	} {
		key, _ := model.ErrorKey(err)
		t.Run(key, func(t *testing.T) {
			fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
			code.fn = func(string, string) (*RepoCodeCompare, error) { return nil, err }
			_, got := fx.compare(pr)
			if !errors.Is(got, err) {
				t.Fatalf("err = %v, want %v unchanged", got, err)
			}
			if gotKey, _ := model.ErrorKey(got); gotKey != key {
				t.Errorf("key = %q, want %q", gotKey, key)
			}
		})
	}
}

func TestPullRequestCompare_Access(t *testing.T) {
	fx, pr, code := cmpFixture(t, model.PullRequestOpen, true)
	for _, role := range []string{model.ProjectRoleCustomer, "non-member"} {
		if _, err := fx.svc.Compare(context.Background(), fx.roleOf[role], "PROJ", fx.repo.ID, pr.Number); err == nil {
			t.Errorf("%s: want an error", role)
		}
	}
	if _, err := fx.svc.Compare(context.Background(), fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, pr.Number); err != nil {
		t.Errorf("viewer: %v", err)
	}
	if _, err := fx.svc.Compare(context.Background(), fx.member, "PROJ", fx.repo.ID, 999); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown number: err = %v, want not found", err)
	}
	if len(code.calls) != 1 {
		t.Errorf("compare calls = %d, want only the viewer's", len(code.calls))
	}
}

func TestPullRequestCompare_LandedInBase(t *testing.T) {
	landed := cmpHead
	yes, no := true, false
	for _, tt := range []struct {
		name      string
		state     string
		mergeBase bool // a stored merge base (cmpFixture's withMergeBase)
		landed    *string
		set       func(fx *prFixture)
		want      *bool
	}{
		{"pushed", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.mirror.mergeBase = cmpHead }, &yes},
		{"pushed, no stored merge base", model.PullRequestMerged, false, &landed, func(fx *prFixture) { fx.mirror.mergeBase = cmpHead }, &yes},
		{"not pushed", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.mirror.mergeBase = tipMerge }, &no},
		{"open", model.PullRequestOpen, true, &landed, func(fx *prFixture) { fx.mirror.mergeBase = cmpHead }, nil},
		{"no landed commit", model.PullRequestMerged, true, nil, func(fx *prFixture) {}, nil},
		{"mirror off", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.svc.mirror = nil }, nil},
		{"mirror missing", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.mirror.missing = true }, nil},
		{"base unresolvable", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.mirror.errs = map[string]error{"main": errors.New("boom")} }, nil},
		{"merge-base fails", model.PullRequestMerged, true, &landed, func(fx *prFixture) { fx.mirror.mergeBaseErr = errors.New("boom") }, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx, pr, _ := cmpFixture(t, tt.state, tt.mergeBase)
			pr.LandedCommit = tt.landed
			tt.set(fx)
			got, err := fx.compare(pr)
			if err != nil {
				t.Fatalf("the check must never fail the compare: %v", err)
			}
			switch {
			case tt.want == nil && got.LandedInBase != nil:
				t.Errorf("LandedInBase = %v, want nil", *got.LandedInBase)
			case tt.want != nil && got.LandedInBase == nil:
				t.Errorf("LandedInBase = nil, want %v", *tt.want)
			case tt.want != nil && *got.LandedInBase != *tt.want:
				t.Errorf("LandedInBase = %v, want %v", *got.LandedInBase, *tt.want)
			}
		})
	}
}

// A merge made on GitHub lands on GitHub's base, which the mirror follows on
// its next sync, so only a merge loom landed before has a landed-in-base
// answer.
func TestPullRequestService_Compare_LandedInBaseOnlyForOldMerges(t *testing.T) {
	landed := cmpHead
	fx, pr, _ := cmpFixture(t, model.PullRequestMerged, true)
	pr.LandedCommit = &landed
	fx.mirror.mergeBase = cmpHead
	number := 348
	pr.GitHubNumber = &number
	got, err := fx.compare(pr)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if got.LandedInBase != nil {
		t.Errorf("LandedInBase = %v, want nil for a pull request merged on GitHub", *got.LandedInBase)
	}

	pr.GitHubNumber = nil
	got, err = fx.compare(pr)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if got.LandedInBase == nil || !*got.LandedInBase {
		t.Errorf("LandedInBase = %v, want true for an old merge whose commit reached the base", got.LandedInBase)
	}
}
