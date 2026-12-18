package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
)

// ghMergeSHA is the merge commit the fake GitHub answers a merge with.
const ghMergeSHA = "cccccccccccccccccccccccccccccccccccccccc"

// prGitHub is a PullRequestGitHub that records each call. The first Get
// answers pull (or getErr), and each later one the next of reGets, else the
// same; Merge answers mergeSHA (or mergeErr). Like a real client, a call on a
// done context answers the context's error.
type prGitHub struct {
	pull     model.GitHubPull
	getErr   error
	reGets   []prGetAnswer
	mergeSHA string
	mergeErr error
	gets     []int
	merges   []prGitHubMerge
	// patchCalls records each Patch; patchErr, when set, is its answer, and
	// onPatch runs as one is sent, before the context is checked.
	patchCalls []prGitHubPatch
	patchErr   error
	onPatch    func()
	// beforeMerge, when set, runs as the merge is sent, before the context is checked.
	beforeMerge func()
	// afterMerge, when set, runs once GitHub has merged, before the answer returns.
	afterMerge func()
}

type prGetAnswer struct {
	pull model.GitHubPull
	err  error
}

type prGitHubPatch struct {
	number int
	patch  model.GitHubPullPatch
}

type prGitHubMerge struct {
	number     int
	sha, title string
}

func (g *prGitHub) Get(ctx context.Context, _ *model.SourceRepo, number int) (model.GitHubPull, error) {
	g.gets = append(g.gets, number)
	if err := ctx.Err(); err != nil {
		return model.GitHubPull{}, err
	}
	if len(g.gets) > 1 && len(g.reGets) > 0 {
		a := g.reGets[0]
		g.reGets = g.reGets[1:]
		return a.pull, a.err
	}
	if g.getErr != nil {
		return model.GitHubPull{}, g.getErr
	}
	return g.pull, nil
}

func (g *prGitHub) Merge(ctx context.Context, _ *model.SourceRepo, number int, sha, commitTitle string) (string, error) {
	g.merges = append(g.merges, prGitHubMerge{number: number, sha: sha, title: commitTitle})
	if g.beforeMerge != nil {
		g.beforeMerge()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if g.mergeErr != nil {
		return "", g.mergeErr
	}
	if g.afterMerge != nil {
		g.afterMerge()
	}
	return g.mergeSHA, nil
}

func (g *prGitHub) Patch(ctx context.Context, _ *model.SourceRepo, number int, patch model.GitHubPullPatch) (model.GitHubPull, error) {
	g.patchCalls = append(g.patchCalls, prGitHubPatch{number: number, patch: patch})
	if g.onPatch != nil {
		g.onPatch()
	}
	if err := ctx.Err(); err != nil {
		return model.GitHubPull{}, err
	}
	if g.patchErr != nil {
		return model.GitHubPull{}, g.patchErr
	}
	return g.pull, nil
}

// prBranches is a PullRequestBranches answering relation (or err) for every
// branch, and recording the branches it was asked about and the pull requests
// whose send was requested (RequestForPullRequest answers requestErr).
type prBranches struct {
	relation   string
	err        error
	branches   []string
	sends      []model.PullRequest
	sendRepos  []uuid.UUID
	requestErr error
}

func (b *prBranches) Relation(_ context.Context, _ *model.SourceRepo, branch string) (string, string, error) {
	b.branches = append(b.branches, branch)
	return b.relation, "", b.err
}

func (b *prBranches) RequestForPullRequest(_ context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error) {
	b.sends = append(b.sends, *pr)
	b.sendRepos = append(b.sendRepos, repo.ID)
	if b.requestErr != nil {
		return nil, b.requestErr
	}
	return &model.RepoSend{ID: uuid.New(), Branch: pr.HeadBranch, State: model.RepoSendPending}, nil
}

// prPullSync is a PullRequestPullSync that records each request and answers
// err, when set.
type prPullSync struct {
	repoIDs [][]uuid.UUID
	minAges []time.Duration
	err     error
}

func (p *prPullSync) RequestSync(_ context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error) {
	p.repoIDs = append(p.repoIDs, repoIDs)
	p.minAges = append(p.minAges, minAge)
	if p.err != nil {
		return 0, p.err
	}
	return int64(len(repoIDs)), nil
}

// mergeFixture is the fixture's own open pull request from weaver/feature onto
// main with the stored head cmpHead, on a GitHub repository where it is pull
// request #348 at the same head, and whose session item is PROJ-7. GitHub
// merges it with ghMergeSHA, and Weaver's main is the same as GitHub's.
func mergeFixture(t *testing.T) (*prFixture, *model.PullRequest, *prGitHub, *prBranches) {
	t.Helper()
	fx := newPRFixture(t)
	fx.repo.Provider, fx.repo.URL = model.SourceRepoProviderGitHub, "https://github.com/acme/api"
	pr := fx.seedOwn()
	head, number := cmpHead, 348
	pr.HeadCommit, pr.GitHubHead, pr.GitHubNumber = &head, &head, &number
	pr.HeadBranch, pr.BaseBranch = "weaver/feature", "main"
	fx.store.items[0].DisplayID = "PROJ-7"
	gh := &prGitHub{pull: model.GitHubPull{Number: 348, State: "open", HeadSHA: cmpHead}, mergeSHA: ghMergeSHA}
	br := &prBranches{relation: model.SendRelationSame}
	fx.pullSync = &prPullSync{}
	fx.svc.github, fx.svc.branches, fx.svc.pullSync = gh, br, fx.pullSync
	return fx, pr, gh, br
}

func TestPullRequestService_Merge_MergesOnGitHubAndRecords(t *testing.T) {
	ctx := context.Background()
	fx, pr, gh, br := mergeFixture(t)
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !reflect.DeepEqual(gh.gets, []int{348}) {
		t.Errorf("gets = %v, want [348]", gh.gets)
	}
	want := []prGitHubMerge{{number: 348, sha: cmpHead, title: "[PROJ-7] Merge branch 'weaver/feature'"}}
	if !reflect.DeepEqual(gh.merges, want) {
		t.Errorf("merges = %+v, want %+v", gh.merges, want)
	}
	if !reflect.DeepEqual(br.branches, []string{"main"}) {
		t.Errorf("relation asked for %v, want the base branch", br.branches)
	}
	if res.Land != nil {
		t.Errorf("land = %s, want nil", res.Land)
	}
	if res.Detail.State != model.PullRequestMerged || res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != ghMergeSHA {
		t.Errorf("detail = %+v, want merged at GitHub's merge commit", res.Detail.PullRequest)
	}
	if len(fx.store.events) != 1 {
		t.Fatalf("events = %d, want 1", len(fx.store.events))
	}
	ev := fx.store.events[0]
	if ev.EventType != model.PullRequestEventMerged || ev.ActorID == nil || *ev.ActorID != fx.member.UserID {
		t.Errorf("event = %+v", ev)
	}
	wantMeta := map[string]any{"commit": ghMergeSHA, "head": cmpHead, "base": "main", "via": "weaver"}
	if !reflect.DeepEqual(ev.Metadata, wantMeta) {
		t.Errorf("metadata = %v, want %v", ev.Metadata, wantMeta)
	}
	if !reflect.DeepEqual(fx.sync.ids, []uuid.UUID{fx.repo.ID}) {
		t.Errorf("mirror syncs = %v, want one for the repository", fx.sync.ids)
	}
	if len(fx.pullSync.repoIDs) != 0 {
		t.Errorf("pull syncs = %v, want none for a merge that went through", fx.pullSync.repoIDs)
	}
}

func TestPullRequestService_Merge_RefusesAnyKey(t *testing.T) {
	ctx := context.Background()
	for _, keyType := range []string{model.KeyTypeUser, model.KeyTypeSystem} {
		t.Run(keyType, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			info := &model.AuthInfo{UserID: fx.member.UserID, KeyType: keyType, KeyID: uuid.New(), GlobalRole: model.RoleUser}
			_, err := fx.svc.Merge(ctx, info, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, model.ErrForbidden) || keyOf(t, err) != "pull_request_merge_requires_sign_in" {
				t.Fatalf("err = %v, want ErrForbidden with key pull_request_merge_requires_sign_in", err)
			}
			if fx.store.reads != 0 || len(gh.gets) != 0 || len(gh.merges) != 0 {
				t.Errorf("reads = %d, GitHub gets %v merges %v; want the key refused first", fx.store.reads, gh.gets, gh.merges)
			}
		})
	}
	t.Run("a member's session", func(t *testing.T) {
		fx, pr, gh, _ := mergeFixture(t)
		if _, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if len(gh.merges) != 1 {
			t.Errorf("merges = %d, want 1", len(gh.merges))
		}
	})
}

func TestPullRequestService_Merge_Refusals(t *testing.T) {
	ctx := context.Background()
	stored := "send_no_write_access"
	cases := []struct {
		name   string
		key    string
		want   error
		params map[string]string // checked when set
		head   string
		prep   func(fx *prFixture, pr *model.PullRequest, gh *prGitHub, br *prBranches)
		// gitHubRead says whether the refusal comes after GitHub's pull request was read.
		gitHubRead bool
	}{
		{"closed", "pull_request_closed", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, pr *model.PullRequest, _ *prGitHub, _ *prBranches) {
				pr.State = model.PullRequestClosed
			}, false},
		{"no stored head", "pull_request_not_in_mirror", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, pr *model.PullRequest, _ *prGitHub, _ *prBranches) { pr.HeadCommit = nil }, false},
		{"head moved", "pull_request_head_moved", model.ErrConflict, nil, tipBase, nil, false},
		{"not on GitHub: the stored reason", "pull_request_not_on_github", model.ErrConflict, map[string]string{"reason": stored}, cmpHead,
			func(_ *prFixture, pr *model.PullRequest, _ *prGitHub, _ *prBranches) {
				pr.GitHubNumber, pr.GitHubErrorKey = nil, &stored
			}, false},
		{"not on GitHub: not GitHub's", "pull_request_not_on_github", model.ErrConflict, map[string]string{"reason": "send_provider_unsupported"}, cmpHead,
			func(fx *prFixture, pr *model.PullRequest, _ *prGitHub, _ *prBranches) {
				pr.GitHubNumber, fx.repo.Provider = nil, model.SourceRepoProviderGeneric
			}, false},
		{"not on GitHub: pending", "pull_request_not_on_github", model.ErrConflict, map[string]string{"reason": "pending"}, cmpHead,
			func(_ *prFixture, pr *model.PullRequest, _ *prGitHub, _ *prBranches) { pr.GitHubNumber = nil }, false},
		{"base ahead", "pull_request_base_ahead", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, _ *model.PullRequest, _ *prGitHub, br *prBranches) {
				br.relation = model.SendRelationAhead
			}, false},
		{"base diverged", "pull_request_base_ahead", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, _ *model.PullRequest, _ *prGitHub, br *prBranches) {
				br.relation = model.SendRelationDiverged
			}, false},
		{"base new", "pull_request_base_ahead", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, _ *model.PullRequest, _ *prGitHub, br *prBranches) {
				br.relation = model.SendRelationNew
			}, false},
		{"closed on GitHub", "pull_request_closed", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, _ *model.PullRequest, gh *prGitHub, _ *prBranches) { gh.pull.State = "closed" }, true},
		{"GitHub's head differs", "pull_request_head_moved", model.ErrConflict, nil, cmpHead,
			func(_ *prFixture, _ *model.PullRequest, gh *prGitHub, _ *prBranches) { gh.pull.HeadSHA = tipHead }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, gh, br := mergeFixture(t)
			if tc.prep != nil {
				tc.prep(fx, pr, gh, br)
			}
			_, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, tc.head)
			if !errors.Is(err, tc.want) || keyOf(t, err) != tc.key {
				t.Fatalf("err = %v (key %q), want %v with key %q", err, keyOf(t, err), tc.want, tc.key)
			}
			if tc.params != nil {
				if _, params := model.ErrorKey(err); !reflect.DeepEqual(params, tc.params) {
					t.Errorf("params = %v, want %v", params, tc.params)
				}
			}
			if len(gh.merges) != 0 || fx.store.setMergedCalls != 0 || len(fx.store.events) != 0 {
				t.Errorf("a refused merge merged %v / recorded %d times", gh.merges, fx.store.setMergedCalls)
			}
			if !tc.gitHubRead && len(gh.gets) != 0 {
				t.Errorf("gets = %v, want GitHub untouched", gh.gets)
			}
			if tc.gitHubRead && len(fx.pullSync.repoIDs) != 1 {
				t.Errorf("pull syncs = %v, want one after GitHub refused", fx.pullSync.repoIDs)
			}
		})
	}

	t.Run("already merged", func(t *testing.T) {
		fx, pr, gh, br := mergeFixture(t)
		pr.State = model.PullRequestMerged
		res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, tipBase)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.Land != nil || res.Detail.State != model.PullRequestMerged || len(res.ItemMoves) != 0 {
			t.Errorf("answer = %+v, want the merged row unchanged", res)
		}
		if len(gh.gets) != 0 || len(gh.merges) != 0 || len(br.branches) != 0 || fx.store.setMergedCalls != 0 {
			t.Errorf("an already merged pull request reached GitHub (%v, %v) or recorded %d times", gh.gets, gh.merges, fx.store.setMergedCalls)
		}
	})

	t.Run("viewer", func(t *testing.T) {
		fx, pr, gh, _ := mergeFixture(t)
		_, err := fx.svc.Merge(ctx, fx.roleOf[model.ProjectRoleViewer], "PROJ", fx.repo.ID, pr.Number, cmpHead)
		if !errors.Is(err, model.ErrForbidden) || len(gh.gets) != 0 {
			t.Fatalf("err = %v, gets = %v; want ErrForbidden before GitHub", err, gh.gets)
		}
	})
}

func TestPullRequestService_Merge_GitHubAnswers(t *testing.T) {
	ctx := context.Background()
	pullErr := func(kind error, msg string) error { return &vcsgithub.PullError{Kind: kind, Message: msg} }
	cases := []struct {
		name   string
		err    error
		want   error
		key    string
		params map[string]string
	}{
		{"not mergeable", pullErr(vcs.ErrPullNotMergeable, "Pull Request is not mergeable"), model.ErrConflict, "pull_request_not_mergeable",
			map[string]string{"detail": "Pull Request is not mergeable"}},
		{"head moved", pullErr(vcs.ErrPullHeadMoved, "Head branch was modified"), model.ErrConflict, "pull_request_head_moved", nil},
		{"forbidden", pullErr(vcs.ErrPullsForbidden, "pull_requests=write"), model.ErrConflict, "pull_request_github_forbidden",
			map[string]string{"detail": "pull_requests=write"}},
		{"auth", fmt.Errorf("resolving: %w", vcs.ErrAuth), model.ErrConflict, "repo_auth_failed", nil},
		{"not found", vcs.ErrNotFound, model.ErrConflict, "repo_not_found", nil},
		{"no token", vcs.ErrNoToken, model.ErrConflict, "send_no_credential", nil},
		{"rate limited", vcs.ErrRateLimited, model.ErrUnavailable, "repo_rate_limited", nil},
		{"unknown", errors.New("calling github: context deadline exceeded"), model.ErrUnavailable, "pull_request_merge_unconfirmed", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			gh.mergeErr = tc.err
			_, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, tc.want) || keyOf(t, err) != tc.key {
				t.Fatalf("err = %v (key %q), want %v with key %q", err, keyOf(t, err), tc.want, tc.key)
			}
			if tc.params != nil {
				if _, params := model.ErrorKey(err); !reflect.DeepEqual(params, tc.params) {
					t.Errorf("params = %v, want %v", params, tc.params)
				}
			}
			if fx.store.setMergedCalls != 0 || len(fx.store.events) != 0 || fx.store.prs[0].State != model.PullRequestOpen {
				t.Errorf("a refused merge recorded %d times, state %s", fx.store.setMergedCalls, fx.store.prs[0].State)
			}
			if !reflect.DeepEqual(fx.pullSync.repoIDs, [][]uuid.UUID{{fx.repo.ID}}) || fx.pullSync.minAges[0] != 0 {
				t.Errorf("pull syncs = %v (min ages %v), want one at once for the repository", fx.pullSync.repoIDs, fx.pullSync.minAges)
			}
		})
	}
}

// A failed read of GitHub's pull request merges nothing: GitHub's answer is
// keyed, and an outcome nobody knows is GitHub's silence, not a merge.
func TestPullRequestService_Merge_GitHubReadFails(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want error
		key  string
	}{
		"rate limited": {vcs.ErrRateLimited, model.ErrUnavailable, "repo_rate_limited"},
		"unknown":      {errors.New("calling github: EOF"), model.ErrUnavailable, "pull_request_github_unconfirmed"},
	} {
		t.Run(name, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			gh.getErr = tc.err
			_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, tc.want) || keyOf(t, err) != tc.key {
				t.Fatalf("err = %v (key %q), want %v with key %q", err, keyOf(t, err), tc.want, tc.key)
			}
			if len(gh.merges) != 0 || fx.store.setMergedCalls != 0 || len(fx.pullSync.repoIDs) != 1 {
				t.Errorf("merges %v, records %d, pull syncs %v", gh.merges, fx.store.setMergedCalls, fx.pullSync.repoIDs)
			}
			if tc.key == "pull_request_github_unconfirmed" && !strings.Contains(err.Error(), "nothing was changed") {
				t.Errorf("message = %q, want it to say nothing was changed", err.Error())
			}
		})
	}
}

// With the mirror off or no GitHub client, Merge cannot reach GitHub.
func TestPullRequestService_Merge_NeedsGitHub(t *testing.T) {
	for name, prep := range map[string]func(fx *prFixture){
		"no mirror":   func(fx *prFixture) { fx.svc.mirror = nil },
		"no client":   func(fx *prFixture) { fx.svc.github = nil },
		"no branches": func(fx *prFixture) { fx.svc.branches = nil },
	} {
		t.Run(name, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			prep(fx)
			_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "mirror_unavailable" {
				t.Fatalf("err = %v, want ErrUnavailable with key mirror_unavailable", err)
			}
			if len(gh.merges) != 0 {
				t.Errorf("merges = %v", gh.merges)
			}
		})
	}
}

func TestPullRequestService_GitHubEnabled(t *testing.T) {
	fx, _, _, _ := mergeFixture(t)
	if !fx.svc.GitHubEnabled() {
		t.Error("GitHubEnabled = false with a mirror and a client")
	}
	fx.svc.mirror = nil
	if fx.svc.GitHubEnabled() {
		t.Error("GitHubEnabled = true with the mirror off")
	}
	fx, _, _, _ = mergeFixture(t)
	fx.svc.github = nil
	if fx.svc.GitHubEnabled() {
		t.Error("GitHubEnabled = true with no client")
	}
}

// A deleted repository refuses the merge before GitHub is called.
func TestPullRequestService_Merge_RepositoryGone(t *testing.T) {
	fx, pr, gh, _ := mergeFixture(t)
	delete(fx.repos.repos, fx.repo.ID)
	_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_no_repository" {
		t.Fatalf("err = %v, want pull_request_no_repository", err)
	}
	if len(gh.gets) != 0 {
		t.Errorf("gets = %v", gh.gets)
	}
}

// Weaver's base branch relation that cannot be read fails the merge with its
// error, before GitHub is called.
func TestPullRequestService_Merge_RelationErrorPassesThrough(t *testing.T) {
	fx, pr, gh, br := mergeFixture(t)
	br.err = model.NewKeyedError(model.ErrUnavailable, "mirror_busy", "busy", nil)
	_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "mirror_busy" {
		t.Fatalf("err = %v, want mirror_busy", err)
	}
	if len(gh.gets) != 0 {
		t.Errorf("gets = %v", gh.gets)
	}
}

// A press after a merge GitHub made (an earlier press whose answer was lost,
// or a merge on GitHub) records GitHub's merge, and the items move as the
// presser.
func TestPullRequestService_Merge_AlreadyMergedOnGitHubIsRecorded(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	gh := fx.svc.github.(*prGitHub)
	mergedAt := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	gh.pull.State, gh.pull.Merged, gh.pull.MergeCommitSHA, gh.pull.MergedAt = "closed", true, ghMergeSHA, &mergedAt

	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(gh.merges) != 0 {
		t.Errorf("merges = %v, want none", gh.merges)
	}
	row := fx.store.prs[0]
	if row.State != model.PullRequestMerged || row.LandedCommit == nil || *row.LandedCommit != ghMergeSHA ||
		row.MergedAt == nil || !row.MergedAt.Equal(mergedAt) {
		t.Errorf("row = %+v, want merged at GitHub's commit and time", row)
	}
	if res.Detail.State != model.PullRequestMerged || len(fx.store.events) != 1 {
		t.Errorf("state = %s, events = %d", res.Detail.State, len(fx.store.events))
	}
	if len(mover.calls) != 1 || mover.calls[0].info != fx.member || !mover.calls[0].input.RunTransitionActions {
		t.Errorf("mover calls = %+v, want one as the presser with the transition's actions", mover.calls)
	}
}

// Two presses at once: the one whose SetMerged lost answers the merged row
// and moves nothing.
func TestPullRequestService_Merge_ConcurrentPressMovesItemsOnce(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.store.mergeRace = true
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestMerged || len(res.ItemMoves) != 0 || len(mover.calls) != 0 {
		t.Errorf("state = %s, ItemMoves = %+v, mover calls = %d; want merged with no moves", res.Detail.State, res.ItemMoves, len(mover.calls))
	}
	if len(fx.store.events) != 0 {
		t.Errorf("events = %d, want 0: the winner recorded it", len(fx.store.events))
	}
}

// A Close that lands between GitHub's merge and the record does not undo the
// merge GitHub made: the row is recorded merged.
func TestPullRequestService_Merge_ConcurrentCloseStillRecordsTheMerge(t *testing.T) {
	fx, pr, _, _ := mergeFixture(t)
	fx.store.closeRace = true
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestMerged || res.Detail.ClosedAt != nil || len(fx.store.events) != 1 {
		t.Errorf("state = %s, closed at %v, events = %d; want merged once", res.Detail.State, res.Detail.ClosedAt, len(fx.store.events))
	}
}

// A client that disconnects while GitHub merges cancels the request's
// context; GitHub's confirmed merge is still recorded.
func TestPullRequestService_Merge_RecordsAfterTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx, pr, gh, _ := mergeFixture(t)
	gh.afterMerge = cancel
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestMerged || res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != ghMergeSHA {
		t.Errorf("detail = %+v", res.Detail.PullRequest)
	}
	if len(fx.store.events) != 1 || fx.store.events[0].EventType != model.PullRequestEventMerged {
		t.Errorf("events = %+v, want one merged", fx.store.events)
	}
}

// mergedPull is GitHub's pull request #348 merged at cmpHead with ghMergeSHA.
func mergedPull(at time.Time) model.GitHubPull {
	return model.GitHubPull{Number: 348, State: "closed", Merged: true, MergeCommitSHA: ghMergeSHA, MergedAt: &at, HeadSHA: cmpHead}
}

// Two presses both read GitHub's pull request open; GitHub merges the first
// and refuses the second's merge. The second press reads it again and answers
// the merged pull request, recording it only if the first has not, so the
// items move once across both.
func TestPullRequestService_Merge_ConcurrentPressOnGitHubAnswersMerged(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	refusals := map[string]error{
		"not mergeable": &vcsgithub.PullError{Kind: vcs.ErrPullNotMergeable, Message: "Pull Request is not mergeable"},
		"head moved":    &vcsgithub.PullError{Kind: vcs.ErrPullHeadMoved, Message: "Head branch was modified"},
	}
	for name, refusal := range refusals {
		t.Run(name+", the first press has not recorded", func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			gh := fx.svc.github.(*prGitHub)
			gh.mergeErr, gh.reGets = refusal, []prGetAnswer{{pull: mergedPull(at)}}
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err != nil {
				t.Fatalf("Merge: %v, want the merged pull request", err)
			}
			if res.Detail.State != model.PullRequestMerged || res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != ghMergeSHA {
				t.Errorf("detail = %+v, want merged at GitHub's commit", res.Detail.PullRequest)
			}
			if len(gh.gets) != 2 || len(fx.store.events) != 1 || len(mover.calls) != 1 {
				t.Errorf("gets %v, events %d, mover calls %d; want 2, 1, 1", gh.gets, len(fx.store.events), len(mover.calls))
			}
		})
		t.Run(name+", the first press recorded", func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			gh := fx.svc.github.(*prGitHub)
			gh.mergeErr, gh.reGets = refusal, []prGetAnswer{{pull: mergedPull(at)}}
			fx.store.mergeRace = true
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err != nil {
				t.Fatalf("Merge: %v, want the merged pull request", err)
			}
			if res.Detail.State != model.PullRequestMerged || len(res.ItemMoves) != 0 || len(mover.calls) != 0 || len(fx.store.events) != 0 {
				t.Errorf("state %s, moves %+v, mover calls %d, events %d; want merged and nothing moved",
					res.Detail.State, res.ItemMoves, len(mover.calls), len(fx.store.events))
			}
		})
	}
	for name, reGet := range map[string]prGetAnswer{
		"read again fails":       {err: errors.New("EOF")},
		"read again: not merged": {pull: model.GitHubPull{Number: 348, State: "open", HeadSHA: cmpHead}},
	} {
		t.Run(name, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			gh.mergeErr, gh.reGets = refusals["not mergeable"], []prGetAnswer{reGet}
			_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_not_mergeable" {
				t.Fatalf("err = %v, want the original refusal", err)
			}
			if fx.store.setMergedCalls != 0 {
				t.Errorf("recorded %d times", fx.store.setMergedCalls)
			}
		})
	}
}

// Once the merge is sent, a client that disconnects does not cut it short:
// the merge GitHub makes is recorded.
func TestPullRequestService_Merge_SentMergeSurvivesACancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx, pr, mover := moveFixture(t)
	gh := fx.svc.github.(*prGitHub)
	gh.beforeMerge = cancel
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v, want the merge recorded", err)
	}
	if res.Detail.State != model.PullRequestMerged || fx.store.prs[0].State != model.PullRequestMerged || len(fx.store.events) != 1 {
		t.Errorf("state %s, row %s, events %d; want merged once", res.Detail.State, fx.store.prs[0].State, len(fx.store.events))
	}
	if len(mover.calls) != 1 || mover.calls[0].ctxErr != nil {
		t.Errorf("mover calls = %+v, want one with a live context", mover.calls)
	}
}

// A merge commit GitHub does not name is never recorded as some other
// commit: a 200 without one is read again, and a merged pull request without
// one leaves the merge unconfirmed.
func TestPullRequestService_Merge_NeverRecordsAMissingMergeCommit(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	t.Run("a 200 without a sha, read again", func(t *testing.T) {
		fx, pr, gh, _ := mergeFixture(t)
		gh.mergeSHA, gh.reGets = "", []prGetAnswer{{pull: mergedPull(at)}}
		res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != ghMergeSHA || res.Detail.MergedAt == nil || !res.Detail.MergedAt.Equal(at) {
			t.Errorf("detail = %+v, want GitHub's merge commit and time", res.Detail.PullRequest)
		}
	})
	for name, prep := range map[string]func(gh *prGitHub){
		"a 200 without a sha, read again without one": func(gh *prGitHub) {
			p := mergedPull(at)
			p.MergeCommitSHA = ""
			gh.mergeSHA, gh.reGets = "", []prGetAnswer{{pull: p}}
		},
		"a 200 without a sha, read again fails": func(gh *prGitHub) {
			gh.mergeSHA, gh.reGets = "", []prGetAnswer{{err: errors.New("EOF")}}
		},
		"merged on GitHub without a merge commit": func(gh *prGitHub) {
			gh.pull = mergedPull(at)
			gh.pull.MergeCommitSHA = ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx, pr, gh, _ := mergeFixture(t)
			prep(gh)
			_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "pull_request_merge_unconfirmed" {
				t.Fatalf("err = %v, want 503 pull_request_merge_unconfirmed", err)
			}
			if fx.store.setMergedCalls != 0 || len(fx.pullSync.repoIDs) != 1 {
				t.Errorf("recorded %d times, pull syncs %v; want none and one", fx.store.setMergedCalls, fx.pullSync.repoIDs)
			}
		})
	}
}

// A pull request with no linked items merges with an unprefixed title.
func TestPullRequestService_Merge_NoItemsHasNoPrefix(t *testing.T) {
	fx, pr, gh, _ := mergeFixture(t)
	fx.store.items = nil
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(gh.merges) != 1 || gh.merges[0].title != "Merge branch 'weaver/feature'" {
		t.Errorf("merges = %+v, want one titled without a prefix", gh.merges)
	}
	if res.Detail.State != model.PullRequestMerged {
		t.Errorf("state = %s", res.Detail.State)
	}
}

// Without a credential the first call, GitHub's read, fails, and the merge is
// refused with send_no_credential.
func TestPullRequestService_Merge_ReadWithoutACredential(t *testing.T) {
	fx, pr, gh, _ := mergeFixture(t)
	gh.getErr = vcs.ErrNoToken
	_, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "send_no_credential" {
		t.Fatalf("err = %v, want 409 send_no_credential", err)
	}
	if len(gh.merges) != 0 || fx.store.setMergedCalls != 0 {
		t.Errorf("merges %v, records %d", gh.merges, fx.store.setMergedCalls)
	}
}

func TestMergeCommitTitle(t *testing.T) {
	items := []model.PullRequestItem{
		{DisplayID: "PROJ-8"},
		{DisplayID: "PROJ-7", SessionItem: true},
	}
	for _, tc := range []struct {
		name   string
		items  []model.PullRequestItem
		branch string
		want   string
	}{
		{"the session item wins", items, "b", "[PROJ-7] Merge branch 'b'"},
		{"else the first linked item", []model.PullRequestItem{{DisplayID: "PROJ-8"}, {DisplayID: "PROJ-9"}}, "b", "[PROJ-8] Merge branch 'b'"},
		{"no items", nil, "b", "Merge branch 'b'"},
		{"a quote in the branch is kept", nil, "feat/x'y", "Merge branch 'feat/x'y'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeCommitTitle(tc.items, tc.branch); got != tc.want {
				t.Errorf("mergeCommitTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGitHubCallError_UnconfirmedKey(t *testing.T) {
	err := githubCallError(errors.New("boom"), "pull_request_github_unconfirmed")
	if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "pull_request_github_unconfirmed" {
		t.Fatalf("err = %v, want the given unconfirmed key", err)
	}
	err = githubCallError(&vcsgithub.PullError{Kind: vcs.ErrPullRefused, Message: "Validation Failed"}, "x")
	if !errors.Is(err, model.ErrConflict) || keyOf(t, err) != "pull_request_github_refused" {
		t.Fatalf("err = %v, want pull_request_github_refused", err)
	}
	if _, params := model.ErrorKey(err); params["detail"] != "Validation Failed" {
		t.Errorf("params = %v, want GitHub's message as detail", params)
	}
}

// prItemMover is a PullRequestItemMover that records each call and answers
// from errs (by item number) and warns.
type prItemMover struct {
	calls []prMoveCall
	errs  map[int]error
	warns []model.WorkItemWarning
}

type prMoveCall struct {
	info       *model.AuthInfo
	projectKey string
	number     int
	input      UpdateWorkItemInput
	ctxErr     error // the context's error when the mover was called
}

func (m *prItemMover) UpdateWithWarnings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error) {
	m.calls = append(m.calls, prMoveCall{info: info, projectKey: projectKey, number: itemNumber, input: input, ctxErr: ctx.Err()})
	if err := m.errs[itemNumber]; err != nil {
		return nil, nil, err
	}
	return &model.WorkItem{ItemNumber: itemNumber}, m.warns, nil
}

// prItemWorkflows is a PullRequestItemWorkflows that answers by item type, and
// model.ErrNotFound for a type it has no workflow for.
type prItemWorkflows struct{ byType map[string]*model.Workflow }

func (w *prItemWorkflows) For(_ context.Context, _ *model.Project, itemType string) (*model.Workflow, error) {
	if wf, ok := w.byType[itemType]; ok {
		return wf, nil
	}
	return nil, model.ErrNotFound
}

// moveFixture is mergeFixture with the session item (PROJ-7, type "task", in
// "review") on a workflow whose merged status is "done", and a mover and a
// resolver wired in.
func moveFixture(t *testing.T) (*prFixture, *model.PullRequest, *prItemMover) {
	t.Helper()
	fx, pr, _, _ := mergeFixture(t)
	fx.item.Type, fx.item.Status, fx.item.DisplayID = "task", "review", "PROJ-7"
	mover := &prItemMover{}
	fx.svc.moves.mover = mover
	fx.svc.moves.workflows = &prItemWorkflows{byType: map[string]*model.Workflow{
		"task": {Name: "Task flow", MergedStatus: strPtr("done")},
	}}
	return fx, pr, mover
}

// linkItem stores PROJ-<number> of the given type and status, hand-linked to
// the pull request, and returns it.
func linkItem(fx *prFixture, number int, itemType, status string) *model.WorkItem {
	it := &model.WorkItem{
		ID: uuid.New(), ProjectID: fx.project.ID, ItemNumber: number, DisplayID: fmt.Sprintf("PROJ-%d", number),
		Type: itemType, Status: status,
	}
	fx.items.items[it.ID] = it
	fx.store.items = append(fx.store.items, model.PullRequestItem{WorkItemID: it.ID, ItemNumber: number, DisplayID: it.DisplayID})
	return it
}

func TestPullRequestService_Merge_MovesItemToMergedStatus(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 1 {
		t.Fatalf("mover calls = %d, want 1", len(mover.calls))
	}
	c := mover.calls[0]
	if c.info != fx.member || c.projectKey != "PROJ" || c.number != 7 {
		t.Errorf("call = info %p key %q number %d; want the merging user, PROJ, 7", c.info, c.projectKey, c.number)
	}
	want := UpdateWorkItemInput{Status: strPtr("done"), RunTransitionActions: true}
	if !reflect.DeepEqual(c.input, want) {
		t.Errorf("input = %+v, want only the status and RunTransitionActions", c.input)
	}
	want1 := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want1) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want1)
	}
}

func TestPullRequestService_Merge_MovesEveryLinkedItem(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	linkItem(fx, 8, "task", "in_progress")
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 2 || mover.calls[0].number != 7 || mover.calls[1].number != 8 {
		t.Fatalf("mover calls = %+v, want items 7 then 8", mover.calls)
	}
	if len(res.ItemMoves) != 2 || res.ItemMoves[1].DisplayID != "PROJ-8" || !res.ItemMoves[1].Moved {
		t.Errorf("ItemMoves = %+v", res.ItemMoves)
	}
}

func TestPullRequestService_Merge_SkipsItemsWithNothingToDo(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.svc.moves.workflows.(*prItemWorkflows).byType["plain"] = &model.Workflow{Name: "No merged status"}
	linkItem(fx, 8, "plain", "review")   // a workflow with no merged status
	linkItem(fx, 9, "task", "done")      // already in the merged status
	linkItem(fx, 10, "orphan", "review") // no workflow for its type
	fx.item.Status = "done"              // the session item is already there too

	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 0 || len(res.ItemMoves) != 0 {
		t.Errorf("mover calls = %+v, ItemMoves = %+v; want none", mover.calls, res.ItemMoves)
	}
}

func TestPullRequestService_Merge_MoveFailureNeverFailsTheMerge(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{"invalid transition", fmt.Errorf("transition from review to done: %w", model.ErrInvalidTransition), "no_transition"},
		{"keyed error", model.NewKeyedError(model.ErrConflict, "sub_items_incomplete", "2 sub-items open", map[string]string{"count": "2"}), "sub_items_incomplete"},
		{"plain error", errors.New("database is down"), "failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			mover.errs = map[int]error{7: tc.err}
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err != nil {
				t.Fatalf("Merge: %v, want a merge that stands", err)
			}
			if res.Detail.State != model.PullRequestMerged {
				t.Errorf("state = %s, want merged", res.Detail.State)
			}
			want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: false, Reason: tc.reason}}
			if !reflect.DeepEqual(res.ItemMoves, want) {
				t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
			}
		})
	}
}

func TestPullRequestService_Merge_CarriesActionWarnings(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	mover.warns = []model.WorkItemWarning{{Code: "transition_action_not_assignee"}}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.ItemMoves) != 1 || !res.ItemMoves[0].Moved || !reflect.DeepEqual(res.ItemMoves[0].Warnings, mover.warns) {
		t.Errorf("ItemMoves = %+v, want a moved entry carrying %+v", res.ItemMoves, mover.warns)
	}
}

func TestPullRequestService_Merge_MovesOnlyWhenThisCallRecorded(t *testing.T) {
	cases := []struct {
		name string
		prep func(fx *prFixture, pr *model.PullRequest, gh *prGitHub)
	}{
		{"already merged", func(_ *prFixture, pr *model.PullRequest, _ *prGitHub) { pr.State = model.PullRequestMerged }},
		{"lost the SetMerged race", func(fx *prFixture, _ *model.PullRequest, _ *prGitHub) { fx.store.mergeRace = true }},
		{"GitHub refused", func(_ *prFixture, _ *model.PullRequest, gh *prGitHub) {
			gh.mergeErr = &vcsgithub.PullError{Kind: vcs.ErrPullNotMergeable, Message: "conflict"}
		}},
		{"GitHub did not answer", func(_ *prFixture, _ *model.PullRequest, gh *prGitHub) { gh.mergeErr = errors.New("timeout") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			tc.prep(fx, pr, fx.svc.github.(*prGitHub))
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err == nil {
				if len(res.ItemMoves) != 0 {
					t.Errorf("ItemMoves = %+v, want none", res.ItemMoves)
				}
			}
			if len(mover.calls) != 0 {
				t.Errorf("mover called %d times, want 0", len(mover.calls))
			}
		})
	}
}

// The mover must not inherit the request's cancellation: the merge is
// recorded, so its moves run to completion.
func TestPullRequestService_Merge_MovesAfterTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx, pr, mover := moveFixture(t)
	fx.svc.github.(*prGitHub).afterMerge = cancel
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 1 || mover.calls[0].ctxErr != nil {
		t.Fatalf("mover calls = %+v, want one with a live context", mover.calls)
	}
	if len(res.ItemMoves) != 1 || !res.ItemMoves[0].Moved {
		t.Errorf("ItemMoves = %+v", res.ItemMoves)
	}
}

func TestPullRequestService_Merge_NoMoverNoMoves(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.svc.moves.mover = nil
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 {
		t.Fatalf("err = %v, ItemMoves = %+v; want a merge with no moves", err, res.ItemMoves)
	}
	fx, pr, mover := moveFixture(t)
	fx.svc.moves.workflows = nil
	res, err = fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 || len(mover.calls) != 0 {
		t.Fatalf("err = %v, ItemMoves = %+v, calls = %d; want a merge with no moves", err, res.ItemMoves, len(mover.calls))
	}
}

// A workflow lookup or an item read that fails leaves the item unmoved, with no
// entry for an item that is gone and a "failed" one otherwise.
func TestPullRequestService_Merge_UnreadableItemNeverFailsTheMerge(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.svc.moves.workflows = &prFailingWorkflows{}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 0 {
		t.Errorf("mover called %d times", len(mover.calls))
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Moved: false, Reason: "failed"}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}

	// An item deleted since it was linked is skipped.
	fx, pr, mover = moveFixture(t)
	delete(fx.items.items, fx.item.ID)
	res, err = fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 || len(mover.calls) != 0 {
		t.Errorf("err = %v, ItemMoves = %+v, calls = %d; want a merge with no moves", err, res.ItemMoves, len(mover.calls))
	}
}

type prFailingWorkflows struct{}

func (prFailingWorkflows) For(context.Context, *model.Project, string) (*model.Workflow, error) {
	return nil, errors.New("workflow store down")
}

func TestPullRequestService_Merge_RecordsEachItemMove(t *testing.T) {
	const secret = "SECRET-text-never-logged"
	fx, pr, mover := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.moves.log = act
	fx.store.items[0].Title = secret
	second := linkItem(fx, 8, "task", "review")
	mover.errs = map[int]error{8: model.NewKeyedError(model.ErrConflict, "sub_items_incomplete", secret, map[string]string{"reason": secret})}

	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	entries := act.named("pull_request.item_move")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want one per item (all: %+v)", len(entries), act.all())
	}
	ok, failed := entries[0], entries[1]
	if ok.Kind != model.ServerLogKindAction || ok.Trigger != model.ServerLogTriggerRequest ||
		ok.Outcome != model.ServerLogOutcomeOK || ok.ErrorKey != "" {
		t.Errorf("moved entry = %+v", ok)
	}
	if ok.WorkItemID == nil || *ok.WorkItemID != fx.item.ID || ok.ProjectID == nil || *ok.ProjectID != fx.project.ID ||
		ok.UserID == nil || *ok.UserID != fx.member.UserID || ok.ActorType != model.ServerLogActorUser {
		t.Errorf("moved entry ids = %+v", ok)
	}
	if ok.Metadata["pull_request_id"] != pr.ID.String() || ok.Metadata["to"] != "done" {
		t.Errorf("moved entry metadata = %v", ok.Metadata)
	}
	if failed.Outcome != model.ServerLogOutcomeError || failed.ErrorKey != "sub_items_incomplete" ||
		failed.WorkItemID == nil || *failed.WorkItemID != second.ID {
		t.Errorf("failed entry = %+v", failed)
	}
	for _, e := range entries {
		assertEntryHasNoText(t, e, secret)
	}
}

func TestPullRequestService_Merge_RecordsMoveFailureKeys(t *testing.T) {
	cases := map[string]struct {
		err error
		key string
	}{
		"invalid transition": {model.ErrInvalidTransition, "no_transition"},
		"plain error":        {errors.New("boom"), "failed"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			act := &fakeActivity{}
			fx.svc.moves.log = act
			mover.errs = map[int]error{7: tc.err}
			if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
				t.Fatalf("Merge: %v", err)
			}
			e := act.only(t, "pull_request.item_move")
			if e.Outcome != model.ServerLogOutcomeError || e.ErrorKey != tc.key {
				t.Errorf("entry = %+v, want an error with key %q", e, tc.key)
			}
		})
	}
}

// Nothing to move records nothing, and a merge with no recorder still moves.
func TestPullRequestService_Merge_MoveLogIsOptionalAndQuietWhenIdle(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.moves.log = act
	fx.item.Status = "done"
	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got := act.all(); len(got) != 0 {
		t.Errorf("entries = %+v, want none for a merge with nothing to move", got)
	}

	fx, pr, mover := moveFixture(t)
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(mover.calls) != 1 || len(res.ItemMoves) != 1 {
		t.Fatalf("a nil recorder: err = %v, calls = %d", err, len(mover.calls))
	}
}

// A merge and its moves that happened are not undone by a failed re-read of
// the pull request: the answer is the pull request as the call knows it, and
// the moves.
func TestPullRequestService_Merge_FailedRereadAnswersWithTheMergeAndItsMoves(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.store.rereadErr = errors.New("database is down")
	var logs strings.Builder
	ctx := zerolog.New(&logs).WithContext(context.Background())

	before := time.Now()
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v, want the merge that happened", err)
	}
	if res.Detail != nil && (res.Detail.MergedAt == nil || res.Detail.MergedAt.Before(before.Add(-time.Second)) ||
		res.Detail.MergedAt.After(time.Now().Add(time.Second)) || res.Detail.MergedAt.Location() != time.UTC) {
		t.Errorf("merged_at = %v, want the time of this merge, in UTC", res.Detail.MergedAt)
	}
	if res.Detail == nil || res.Detail.State != model.PullRequestMerged || res.Detail.ID != pr.ID ||
		res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != ghMergeSHA {
		t.Errorf("detail = %+v, want the pull request marked merged at GitHub's merge commit", res.Detail)
	}
	if res.Land != nil {
		t.Errorf("land = %s, want nil", res.Land)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want) || len(mover.calls) != 1 {
		t.Errorf("ItemMoves = %+v (mover calls %d), want %+v", res.ItemMoves, len(mover.calls), want)
	}
	if !strings.Contains(logs.String(), `"level":"warn"`) || !strings.Contains(logs.String(), "database is down") {
		t.Errorf("log = %s, want a warning with the re-read error", logs.String())
	}
}

// When this call did not record the merge, it does not know what the row
// became, so a failed re-read is still its error.
func TestPullRequestService_Merge_FailedRereadAfterAnUnrecordedMergeFails(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.store.mergeRace = true
	fx.store.rereadErr = errors.New("database is down")
	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err == nil ||
		!strings.Contains(err.Error(), "database is down") {
		t.Fatalf("Merge err = %v, want the re-read error", err)
	}
}

// An item that can't be read has no workflow to name a target status, so its
// entry's status is "" and its server log entry still names the pull
// request's project.
func TestPullRequestService_Merge_UnreadableItemLogEntryNamesTheProject(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.moves.log = act
	// The read fails once GitHub has merged, so the merge's own checks pass.
	fx.svc.github.(*prGitHub).afterMerge = func() { fx.items.getErr = errors.New("items store down") }

	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Reason: "failed"}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Fatalf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}
	e := act.only(t, "pull_request.item_move")
	if e.ProjectID == nil || *e.ProjectID != fx.project.ID {
		t.Errorf("entry project = %v, want %s", e.ProjectID, fx.project.ID)
	}
	if e.WorkItemID == nil || *e.WorkItemID != fx.item.ID || e.ErrorKey != "failed" {
		t.Errorf("entry = %+v", e)
	}
}

// The status name an entry carries is the display name of the move's status
// in the item's workflow, and "" when the workflow lacks the status.
func TestPullRequestService_Merge_ItemMoveCarriesTheStatusDisplayName(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.svc.moves.workflows = &prItemWorkflows{byType: map[string]*model.Workflow{
		"task": {Name: "Task flow", MergedStatus: strPtr("done"), Statuses: []model.WorkflowStatus{
			{Name: "review", DisplayName: "In review"}, {Name: "done", DisplayName: "Shipped"},
		}},
	}}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", StatusName: "Shipped", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}
}

// Merge moves its items through the service's mergedItemMover, as the
// merging user, running the transition's actions, logged as the request's.
func TestPullRequestService_Merge_MovesThroughTheSharedMover(t *testing.T) {
	fx, pr, unused := moveFixture(t)
	shared := &prItemMover{}
	act := &fakeActivity{}
	fx.svc.moves = &mergedItemMover{
		links: fx.store, items: fx.items, projects: fx.projects,
		workflows: fx.svc.moves.workflows, mover: shared, log: act,
	}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(unused.calls) != 0 || len(shared.calls) != 1 {
		t.Fatalf("calls: fixture mover %d, shared mover %d; want 0 and 1", len(unused.calls), len(shared.calls))
	}
	c := shared.calls[0]
	if c.info != fx.member || !c.input.RunTransitionActions {
		t.Errorf("call = %+v, want the merging user with the transition's actions", c)
	}
	if len(res.ItemMoves) != 1 || !res.ItemMoves[0].Moved {
		t.Errorf("ItemMoves = %+v", res.ItemMoves)
	}
	if e := act.only(t, "pull_request.item_move"); e.Trigger != model.ServerLogTriggerRequest {
		t.Errorf("trigger = %q, want request", e.Trigger)
	}
}

// The mover moves as whoever it is given, runs the actions only when asked,
// and logs each move under the trigger it is given.
func TestMergedItemMover_AsTheSystemWithoutActions(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.moves.log = act
	moves := fx.svc.moves.move(context.Background(), systemMergeActor(), pr, false, model.ServerLogTriggerSchedule)
	if len(mover.calls) != 1 {
		t.Fatalf("mover calls = %d, want 1", len(mover.calls))
	}
	c := mover.calls[0]
	if !reflect.DeepEqual(c.info, systemMergeActor()) {
		t.Errorf("info = %+v, want the system merge actor", c.info)
	}
	want := UpdateWorkItemInput{Status: strPtr("done")}
	if !reflect.DeepEqual(c.input, want) {
		t.Errorf("input = %+v, want only the status", c.input)
	}
	if len(moves) != 1 || !moves[0].Moved || moves[0].Status != "done" {
		t.Errorf("moves = %+v", moves)
	}
	e := act.only(t, "pull_request.item_move")
	if e.Trigger != model.ServerLogTriggerSchedule || e.ActorType != model.ServerLogActorSystemKey ||
		e.KeyType != model.KeyTypeSystem || e.KeyName != "github-pull-requests" || e.UserID != nil {
		t.Errorf("entry = %+v, want a schedule entry by the system key", e)
	}
	t.Run("a nil mover moves nothing", func(t *testing.T) {
		var m *mergedItemMover
		if got := m.move(context.Background(), systemMergeActor(), pr, false, model.ServerLogTriggerSchedule); got != nil {
			t.Errorf("moves = %+v", got)
		}
	})
}

func TestSystemMergeActor(t *testing.T) {
	got := systemMergeActor()
	want := &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyName: "github-pull-requests"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("systemMergeActor() = %+v, want %+v", got, want)
	}
	if got == systemMergeActor() {
		t.Error("systemMergeActor answers one shared value; a caller could change it for every other")
	}
}
