package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// prcStore is an in-memory PullRequestCommentStore. Update counts an edit as
// the repository does.
type prcStore struct {
	comments []*model.PullRequestComment
	deleted  map[uuid.UUID]bool
	err      error
}

func (s *prcStore) Create(_ context.Context, c *model.PullRequestComment) error {
	if s.err != nil {
		return s.err
	}
	c.CreatedAt = time.Now().UTC()
	c.UpdatedAt = c.CreatedAt
	cp := *c
	name := "Mia"
	cp.AuthorName = &name
	s.comments = append(s.comments, &cp)
	return nil
}

func (s *prcStore) List(_ context.Context, prID uuid.UUID) ([]model.PullRequestComment, error) {
	var out []model.PullRequestComment
	for _, c := range s.comments {
		if c.PullRequestID == prID && !s.deleted[c.ID] {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (s *prcStore) find(prID, id uuid.UUID) *model.PullRequestComment {
	for _, c := range s.comments {
		if c.PullRequestID == prID && c.ID == id && !s.deleted[c.ID] {
			return c
		}
	}
	return nil
}

func (s *prcStore) Get(_ context.Context, prID, id uuid.UUID) (*model.PullRequestComment, error) {
	c := s.find(prID, id)
	if c == nil {
		return nil, model.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (s *prcStore) Update(_ context.Context, id uuid.UUID, body string) error {
	for _, c := range s.comments {
		if c.ID == id && !s.deleted[id] {
			c.Body = body
			c.EditCount++
			return nil
		}
	}
	return model.ErrNotFound
}

func (s *prcStore) SoftDelete(_ context.Context, id uuid.UUID) error {
	for _, c := range s.comments {
		if c.ID == id && !s.deleted[id] {
			if s.deleted == nil {
				s.deleted = map[uuid.UUID]bool{}
			}
			s.deleted[id] = true
			return nil
		}
	}
	return model.ErrNotFound
}

// commentBy stores a comment of pr written by author.
func (fx *prFixture) commentBy(pr *model.PullRequest, author *model.AuthInfo, body string) *model.PullRequestComment {
	c := &model.PullRequestComment{ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, AuthorID: &author.UserID, Body: body}
	fx.comments.comments = append(fx.comments.comments, c)
	return c
}

func TestPullRequestComments_Rules(t *testing.T) {
	ctx := context.Background()
	fx := newPRFixture(t)
	pr := fx.seed(model.PullRequestOpen)
	n := pr.Number
	member, owner := fx.member, fx.roleOf[model.ProjectRoleOwner]

	t.Run("create validates the body", func(t *testing.T) {
		for _, body := range []string{"", "  \n\t "} {
			_, err := fx.svc.CreateComment(ctx, member, "PROJ", fx.repo.ID, n, body)
			if !errors.Is(err, model.ErrValidation) || keyOf(t, err) != "pull_request_comment_required" {
				t.Errorf("body %q: err = %v (key %q); want 400 pull_request_comment_required", body, err, keyOf(t, err))
			}
		}
		_, err := fx.svc.CreateComment(ctx, member, "PROJ", fx.repo.ID, n, strings.Repeat("a", model.MaxWorkItemDescriptionLen+1))
		if !errors.Is(err, model.ErrValidation) || keyOf(t, err) != "pull_request_comment_too_long" {
			t.Errorf("over-long body: err = %v (key %q); want 400 pull_request_comment_too_long", err, keyOf(t, err))
		}
		if _, err := fx.svc.CreateComment(ctx, member, "PROJ", fx.repo.ID, n, strings.Repeat("a", model.MaxWorkItemDescriptionLen)); err != nil {
			t.Errorf("a body at the limit: %v", err)
		}
		if got := len(fx.comments.comments); got != 1 {
			t.Errorf("%d comments stored; want only the one at the limit", got)
		}
	})

	t.Run("create returns the stored comment with its author", func(t *testing.T) {
		c, err := fx.svc.CreateComment(ctx, member, "PROJ", fx.repo.ID, n, "  looks good\n")
		if err != nil {
			t.Fatal(err)
		}
		if c.Body != "  looks good\n" || c.PullRequestID != pr.ID || c.AuthorID == nil || *c.AuthorID != member.UserID || c.AuthorName == nil || c.ID == uuid.Nil {
			t.Errorf("CreateComment = %+v; want the body as written, this pull request and the caller", c)
		}
		if c.ID.Version() != 7 {
			t.Errorf("comment ID version = %d; want a UUIDv7", c.ID.Version())
		}
	})

	t.Run("a viewer reads but may not write", func(t *testing.T) {
		viewer := fx.roleOf[model.ProjectRoleViewer]
		if _, err := fx.svc.CreateComment(ctx, viewer, "PROJ", fx.repo.ID, n, "hi"); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("viewer create = %v; want ErrForbidden", err)
		}
		if _, err := fx.svc.ListComments(ctx, viewer, "PROJ", fx.repo.ID, n); err != nil {
			t.Errorf("viewer list = %v; want success", err)
		}
	})

	t.Run("only the author edits", func(t *testing.T) {
		c := fx.commentBy(pr, member, "first")
		got, err := fx.svc.UpdateComment(ctx, member, "PROJ", fx.repo.ID, n, c.ID, "second")
		if err != nil || got.Body != "second" || got.EditCount != 1 {
			t.Fatalf("author edit = %+v, %v; want the new body and one edit", got, err)
		}
		for who, info := range map[string]*model.AuthInfo{
			"another member": fx.roleOf[model.ProjectRoleAdmin], "owner": owner, "global admin": fx.roleOf["global-admin"],
		} {
			if _, err := fx.svc.UpdateComment(ctx, info, "PROJ", fx.repo.ID, n, c.ID, "mine now"); !errors.Is(err, model.ErrForbidden) {
				t.Errorf("%s edit = %v; want ErrForbidden", who, err)
			}
		}
		if _, err := fx.svc.UpdateComment(ctx, member, "PROJ", fx.repo.ID, n, c.ID, " "); keyOf(t, err) != "pull_request_comment_required" {
			t.Errorf("blank edit = %v; want pull_request_comment_required", err)
		}
		if c.Body != "second" || c.EditCount != 1 {
			t.Errorf("a refused edit changed the comment: %+v", c)
		}
	})

	t.Run("who may delete", func(t *testing.T) {
		for _, tt := range []struct {
			who  string
			want error
		}{
			{"author", nil},
			{model.ProjectRoleOwner, nil},
			{model.ProjectRoleAdmin, nil},
			{"global-admin", nil},
			{model.ProjectRoleMember, model.ErrForbidden}, // a member who did not write it
			{model.ProjectRoleViewer, model.ErrForbidden},
		} {
			// The comment is the caller's own for "author", and a stranger's otherwise.
			writer, caller := &model.AuthInfo{UserID: uuid.New()}, fx.roleOf[tt.who]
			if tt.who == "author" {
				writer, caller = member, member
			}
			c := fx.commentBy(pr, writer, "a comment")
			err := fx.svc.DeleteComment(ctx, caller, "PROJ", fx.repo.ID, n, c.ID)
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("%s delete = %v; want %v", tt.who, err, tt.want)
			}
			if gone := fx.comments.deleted[c.ID]; gone != (tt.want == nil) {
				t.Errorf("%s delete: deleted = %v; want %v", tt.who, gone, tt.want == nil)
			}
		}
	})

	t.Run("a comment whose author is gone is deleted by a moderator only", func(t *testing.T) {
		c := &model.PullRequestComment{ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, Body: "from a deleted user"}
		fx.comments.comments = append(fx.comments.comments, c)
		if err := fx.svc.DeleteComment(ctx, fx.roleOf[model.ProjectRoleMember], "PROJ", fx.repo.ID, n, c.ID); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("member delete of an authorless comment = %v; want ErrForbidden", err)
		}
		if err := fx.svc.DeleteComment(ctx, owner, "PROJ", fx.repo.ID, n, c.ID); err != nil {
			t.Errorf("owner delete of an authorless comment = %v", err)
		}
	})

	t.Run("a comment of another pull request or a deleted one is not found", func(t *testing.T) {
		otherPR := fx.seed(model.PullRequestOpen)
		foreign := fx.commentBy(otherPR, member, "elsewhere")
		gone := fx.commentBy(pr, member, "gone")
		fx.comments.deleted = map[uuid.UUID]bool{gone.ID: true}
		for _, id := range []uuid.UUID{foreign.ID, gone.ID, uuid.New()} {
			if _, err := fx.svc.UpdateComment(ctx, member, "PROJ", fx.repo.ID, n, id, "x"); !errors.Is(err, model.ErrNotFound) {
				t.Errorf("update %s = %v; want ErrNotFound", id, err)
			}
			if err := fx.svc.DeleteComment(ctx, owner, "PROJ", fx.repo.ID, n, id); !errors.Is(err, model.ErrNotFound) {
				t.Errorf("delete %s = %v; want ErrNotFound", id, err)
			}
		}
		if fx.comments.deleted[foreign.ID] {
			t.Error("a comment of another pull request was deleted")
		}
	})

	t.Run("closed and merged pull requests take comments", func(t *testing.T) {
		for _, state := range []string{model.PullRequestClosed, model.PullRequestMerged} {
			other := fx.seed(state)
			c, err := fx.svc.CreateComment(ctx, member, "PROJ", fx.repo.ID, other.Number, "afterwards")
			if err != nil {
				t.Fatalf("%s: create: %v", state, err)
			}
			if _, err := fx.svc.UpdateComment(ctx, member, "PROJ", fx.repo.ID, other.Number, c.ID, "edited"); err != nil {
				t.Errorf("%s: update: %v", state, err)
			}
			if err := fx.svc.DeleteComment(ctx, member, "PROJ", fx.repo.ID, other.Number, c.ID); err != nil {
				t.Errorf("%s: delete: %v", state, err)
			}
		}
	})

	t.Run("comments write no pull request event", func(t *testing.T) {
		if len(fx.store.events) != 0 {
			t.Errorf("comments recorded %d pull request events; want none", len(fx.store.events))
		}
	})
}

func TestPullRequestComments_ListIsOldestFirstAndPerPullRequest(t *testing.T) {
	ctx := context.Background()
	fx := newPRFixture(t)
	pr, other := fx.seed(model.PullRequestOpen), fx.seed(model.PullRequestOpen)
	a := fx.commentBy(pr, fx.member, "a")
	fx.commentBy(other, fx.member, "elsewhere")
	b := fx.commentBy(pr, fx.member, "b")
	got, err := fx.svc.ListComments(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number)
	if err != nil || len(got) != 2 || got[0].ID != a.ID || got[1].ID != b.ID {
		t.Errorf("ListComments = %+v, %v; want a and b", got, err)
	}
	if _, err := fx.svc.ListComments(ctx, fx.member, "PROJ", fx.repo.ID, 99); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ListComments of a missing pull request = %v; want ErrNotFound", err)
	}
}

func TestPullRequestComments_StoreFailureIsWrapped(t *testing.T) {
	fx := newPRFixture(t)
	pr := fx.seed(model.PullRequestOpen)
	boom := errors.New("boom")
	fx.comments.err = boom
	_, err := fx.svc.CreateComment(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, "x")
	if !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
		t.Errorf("CreateComment = %v; want the store's error wrapped", err)
	}
}
