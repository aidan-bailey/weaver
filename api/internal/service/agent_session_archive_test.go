package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// archivedRow adds an archived session row for the env's item, created at
// the given offset from e.now, with one stored chat.
func (e *asEnv) archivedRow(t *testing.T, age time.Duration, chatBody string) (*model.LoomSession, *model.LoomSessionChat) {
	t.Helper()
	at := e.now.Add(-age)
	row := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, CreatedAt: at, ArchivedAt: &at, EndedAt: &at}
	e.sessions.rows[row.ID] = row
	chat := &model.LoomSessionChat{LoomSessionRowID: row.ID, Kind: model.LoomChatConversation, LoomChatID: "c1",
		StorageKey: "loom/" + row.ID.String() + "/c1.jsonl"}
	if err := e.chats.Upsert(context.Background(), chat); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Put(context.Background(), chat.StorageKey, strings.NewReader(chatBody), int64(len(chatBody)), "application/x-ndjson"); err != nil {
		t.Fatal(err)
	}
	return row, chat
}

func readAll(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAgentArchives_ListWithChats(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)

	empty, err := e.svc.ListArchives(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("no archives: want empty non-nil, got %#v", empty)
	}

	older, olderChat := e.archivedRow(t, 48*time.Hour, "old")
	newer, newerChat := e.archivedRow(t, time.Hour, "new")
	got, err := e.svc.ListArchives(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Session.ID != newer.ID || got[1].Session.ID != older.ID {
		t.Fatalf("want newest first [%s %s], got %+v", newer.ID, older.ID, got)
	}
	if len(got[0].Chats) != 1 || got[0].Chats[0].ID != newerChat.ID || len(got[1].Chats) != 1 || got[1].Chats[0].ID != olderChat.ID {
		t.Errorf("chats not attached to their sessions: %+v", got)
	}
}

func TestAgentArchives_Roles(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row, chat := e.archivedRow(t, time.Hour, "x")
	if _, err := e.svc.ListArchives(ctx, e.user(""), "PROJ", 23); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member list: %v", err)
	}
	if _, err := e.svc.ArchivedChat(ctx, e.user(""), "PROJ", 23, row.ID, chat.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member chat: %v", err)
	}
	if _, _, _, err := e.svc.ArchiveZip(ctx, e.user(""), "PROJ", 23, row.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member zip: %v", err)
	}
	sysKey := &model.AuthInfo{Email: "k", GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}
	if !sysKey.IsSystemKey() {
		t.Fatal("test setup: not a system key")
	}
	if _, err := e.svc.ListArchives(ctx, sysKey, "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key list: %v", err)
	}
	if _, err := e.svc.ArchivedChat(ctx, sysKey, "PROJ", 23, row.ID, chat.ID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key chat: %v", err)
	}
	if _, _, _, err := e.svc.ArchiveZip(ctx, sysKey, "PROJ", 23, row.ID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key zip: %v", err)
	}
}

func TestAgentArchives_ChatStreamsStoredFile(t *testing.T) {
	e := newASEnv(t)
	row, chat := e.archivedRow(t, time.Hour, `{"n":1}`+"\n")
	rc, err := e.svc.ArchivedChat(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23, row.ID, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, rc); got != `{"n":1}`+"\n" {
		t.Errorf("body %q", got)
	}
}

func TestAgentArchives_OtherItemRefused(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	viewer := e.user(model.ProjectRoleViewer)

	// A session row belonging to another item.
	other, otherChat := e.archivedRow(t, time.Hour, "x")
	other.WorkItemID = uuid.New()
	zip := "loom/zip"
	other.ArchiveZipKey = &zip
	if _, err := e.svc.ArchivedChat(ctx, viewer, "PROJ", 23, other.ID, otherChat.ID); asKey(err) != "agent_archive_not_found" || !errors.Is(err, model.ErrNotFound) {
		t.Errorf("other item's chat: %v", err)
	}
	if _, _, _, err := e.svc.ArchiveZip(ctx, viewer, "PROJ", 23, other.ID); asKey(err) != "agent_archive_not_found" {
		t.Errorf("other item's zip: %v", err)
	}

	// A chat of another session of the same item.
	mine, _ := e.archivedRow(t, 2*time.Hour, "y")
	_, theirChat := e.archivedRow(t, 3*time.Hour, "z")
	if _, err := e.svc.ArchivedChat(ctx, viewer, "PROJ", 23, mine.ID, theirChat.ID); asKey(err) != "agent_archive_not_found" {
		t.Errorf("another session's chat: %v", err)
	}
	if _, err := e.svc.ArchivedChat(ctx, viewer, "PROJ", 23, uuid.New(), uuid.New()); asKey(err) != "agent_archive_not_found" {
		t.Errorf("unknown ids: %v", err)
	}
}

func TestAgentArchives_ZipAndNoZip(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	viewer := e.user(model.ProjectRoleViewer)
	row, _ := e.archivedRow(t, time.Hour, "x")

	if _, _, _, err := e.svc.ArchiveZip(ctx, viewer, "PROJ", 23, row.ID); asKey(err) != "agent_archive_not_found" || !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("no zip key: %v", err)
	}

	key, body := "loom/"+row.ID.String()+"/chats.zip", "PK-zip-bytes"
	size := int64(len(body))
	row.ArchiveZipKey, row.ArchiveZipBytes = &key, &size
	if _, err := e.store.Put(ctx, key, strings.NewReader(body), size, "application/zip"); err != nil {
		t.Fatal(err)
	}
	rc, n, title, err := e.svc.ArchiveZip(ctx, viewer, "PROJ", 23, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != size || readAll(t, rc) != body {
		t.Errorf("zip size %d, want %d", n, size)
	}
	if title != row.Title {
		t.Errorf("zip title %q, want the session's %q", title, row.Title)
	}
}

func TestAgentArchives_WorkWhileLoomDisabled(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row, chat := e.archivedRow(t, time.Hour, "kept")
	e.svc = NewAgentSessionService(e.deps(nil))
	if e.svc.Enabled() {
		t.Fatal("test setup: loom should be off")
	}
	viewer := e.user(model.ProjectRoleViewer)
	got, err := e.svc.ListArchives(ctx, viewer, "PROJ", 23)
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %v %+v", err, got)
	}
	rc, err := e.svc.ArchivedChat(ctx, viewer, "PROJ", 23, row.ID, chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if readAll(t, rc) != "kept" {
		t.Error("wrong body")
	}
}

func TestAgentArchives_StorageNotWired(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row, chat := e.archivedRow(t, time.Hour, "x")
	zip := "k"
	row.ArchiveZipKey = &zip
	d := e.deps(e.loom)
	d.Storage = nil
	svc := NewAgentSessionService(d)
	viewer := e.user(model.ProjectRoleViewer)
	if _, err := svc.ArchivedChat(ctx, viewer, "PROJ", 23, row.ID, chat.ID); err == nil {
		t.Error("chat: want an error, got nil")
	}
	if _, _, _, err := svc.ArchiveZip(ctx, viewer, "PROJ", 23, row.ID); err == nil {
		t.Error("zip: want an error, got nil")
	}
}
