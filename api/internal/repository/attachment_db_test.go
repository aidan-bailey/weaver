package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The agent chat's send takes a file it can read for one still on the item, so
// a deleted one must not be found.
func TestDB_AttachmentGetByID_NotADeletedOne(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	w := seedLabelWorld(t, db)
	repo := NewAttachmentRepository(db)
	a := &model.Attachment{ID: uuid.New(), WorkItemID: w.I1, UploaderID: w.User,
		Filename: "shot.png", ContentType: "image/png", SizeBytes: 1, StorageKey: "attachments/shot"}
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetByID(ctx, a.ID)
	if err != nil || got.WorkItemID != w.I1 {
		t.Fatalf("before delete: %+v, %v", got, err)
	}
	if err := repo.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetByID(ctx, a.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("after delete: %+v, %v, want not found", got, err)
	}
}
