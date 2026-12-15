package repository

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The comment queries run only against Postgres (see TestDB_PullRequestComments
// below and scripts/pg-scratch.sh), so the shape test pins the text the
// guarantees rest on: a deleted comment never shows, a comment is read through
// its own pull request, and the order is the UUIDv7 order of creation.

func TestPullRequestCommentQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"list": listPullRequestCommentsQuery, "get": getPullRequestCommentQuery} {
		for _, want := range []string{"c.deleted_at IS NULL", "LEFT JOIN users", "FROM pull_request_comments c"} {
			if !strings.Contains(q, want) {
				t.Errorf("%s query lacks %q:\n%s", name, want, q)
			}
		}
	}
	if !strings.Contains(listPullRequestCommentsQuery, "c.pull_request_id = $1") || !strings.Contains(listPullRequestCommentsQuery, "ORDER BY c.id") {
		t.Errorf("the list query must filter by pull request and order by id:\n%s", listPullRequestCommentsQuery)
	}
	if !strings.Contains(getPullRequestCommentQuery, "c.pull_request_id = $1") || !strings.Contains(getPullRequestCommentQuery, "c.id = $2") {
		t.Errorf("the get query must filter by both IDs:\n%s", getPullRequestCommentQuery)
	}
	if !strings.Contains(updatePullRequestCommentQuery, "edit_count = edit_count + 1") ||
		!strings.Contains(updatePullRequestCommentQuery, "updated_at = now()") ||
		!strings.Contains(updatePullRequestCommentQuery, "deleted_at IS NULL") {
		t.Errorf("the update query must count the edit, stamp the time and skip deleted comments:\n%s", updatePullRequestCommentQuery)
	}
	if !strings.Contains(softDeletePullRequestCommentQuery, "SET deleted_at = now()") ||
		!strings.Contains(softDeletePullRequestCommentQuery, "deleted_at IS NULL") {
		t.Errorf("the delete query must soft-delete once:\n%s", softDeletePullRequestCommentQuery)
	}
}

func TestDB_PullRequestComments(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	prs := NewPullRequestRepository(db)
	r := NewPullRequestCommentRepository(db)
	ctx := context.Background()
	pr := createPR(t, ctx, db, prs, w, w.R1)
	other := createPR(t, ctx, db, prs, w, w.R1)

	user := w.User
	newComment := func(prID uuid.UUID, body string) *model.PullRequestComment {
		return &model.PullRequestComment{ID: uuid.Must(uuid.NewV7()), PullRequestID: prID, AuthorID: &user, Body: body}
	}
	first, second, foreign := newComment(pr.ID, "first"), newComment(pr.ID, "second"), newComment(other.ID, "elsewhere")
	for _, c := range []*model.PullRequestComment{first, second, foreign} {
		if err := r.Create(ctx, c); err != nil {
			t.Fatalf("Create: %v", err)
		}
		if c.CreatedAt.IsZero() || c.CreatedAt.Location().String() != "UTC" {
			t.Errorf("Create left CreatedAt = %v; want a UTC time", c.CreatedAt)
		}
	}

	got, err := r.List(ctx, pr.ID)
	if err != nil || len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Fatalf("List = %+v, %v; want the two comments of the pull request, oldest first", got, err)
	}
	if got[0].AuthorName == nil || *got[0].AuthorName != "Seed" || got[0].EditCount != 0 {
		t.Errorf("List[0] = %+v; want the author joined and no edits", got[0])
	}
	if n, _ := prs.GetByNumber(ctx, w.R1, pr.Number); n == nil || n.CommentCount != 2 {
		t.Errorf("the pull request's comment_count = %+v; want 2", n)
	}

	if _, err := r.Get(ctx, pr.ID, foreign.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get of another pull request's comment = %v; want ErrNotFound", err)
	}
	if err := r.Update(ctx, first.ID, "first, edited"); err != nil {
		t.Fatalf("Update: %v", err)
	}
	edited, err := r.Get(ctx, pr.ID, first.ID)
	if err != nil || edited.Body != "first, edited" || edited.EditCount != 1 || edited.UpdatedAt.Before(edited.CreatedAt) {
		t.Errorf("Get after Update = %+v, %v; want the new body and one edit", edited, err)
	}

	if err := r.SoftDelete(ctx, first.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	if _, err := r.Get(ctx, pr.ID, first.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get of a deleted comment = %v; want ErrNotFound", err)
	}
	if err := r.SoftDelete(ctx, first.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SoftDelete twice = %v; want ErrNotFound", err)
	}
	if err := r.Update(ctx, first.ID, "again"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update of a deleted comment = %v; want ErrNotFound", err)
	}
	if got, _ := r.List(ctx, pr.ID); len(got) != 1 || got[0].ID != second.ID {
		t.Errorf("List after a delete = %+v; want only the second comment", got)
	}
	if n, _ := prs.GetByNumber(ctx, w.R1, pr.Number); n == nil || n.CommentCount != 1 {
		t.Errorf("the comment_count after a delete = %+v; want 1", n)
	}

	// The author's account going away leaves the comment, authorless.
	if _, err := db.Exec(`UPDATE pull_request_comments SET author_id = NULL WHERE id = $1`, second.ID); err != nil {
		t.Fatal(err)
	}
	if c, err := r.Get(ctx, pr.ID, second.ID); err != nil || c.AuthorID != nil || c.AuthorName != nil {
		t.Errorf("Get of an authorless comment = %+v, %v; want nil author fields", c, err)
	}
}
