package repository

import (
	"strings"
	"testing"
)

// The screen queries run only against Postgres, which no Go test here
// reaches (TestDB_AssistantScreens does under make test-db). These pin the
// shape the callers rely on.

// TestCreateScreen_CountReadAfterLock pins the lock rule of api/CLAUDE.md: the
// FOR UPDATE statement selects only the chat's own id, and the count and the
// highest number come from a second statement, so a call that waited on the
// lock numbers from the screens the winner committed.
func TestCreateScreen_CountReadAfterLock(t *testing.T) {
	if !strings.Contains(lockScreenChatQuery, "SELECT id FROM assistant_conversations WHERE id = $1 FOR UPDATE") {
		t.Errorf("lockScreenChatQuery = %s", lockScreenChatQuery)
	}
	for _, bad := range []string{"JOIN", "assistant_screens", "count(", "MAX("} {
		if strings.Contains(lockScreenChatQuery, bad) {
			t.Errorf("lockScreenChatQuery reads %q in the locking statement: %s", bad, lockScreenChatQuery)
		}
	}
	for _, want := range []string{
		"count(*)",
		"COALESCE(MAX(number), 0)",
		"FROM assistant_screens WHERE conversation_id = $1",
	} {
		if !strings.Contains(screenCountQuery, want) {
			t.Errorf("screenCountQuery lacks %q: %s", want, screenCountQuery)
		}
	}
	if strings.Contains(screenCountQuery, "FOR UPDATE") {
		t.Errorf("screenCountQuery locks: %s", screenCountQuery)
	}
}

// TestScreenListQueries_Shape pins that a list never reads a screen's html
// (only its length), is scoped to the chat and runs oldest first.
func TestScreenListQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"listScreensQuery": listScreensQuery, "screensByIDQuery": screensByIDQuery} {
		if strings.Contains(q, "SELECT id, number, title, html") || !strings.Contains(q, "octet_length(html)") {
			t.Errorf("%s reads the html instead of its length: %s", name, q)
		}
		if !strings.Contains(q, "conversation_id = $1") {
			t.Errorf("%s is not scoped to the chat: %s", name, q)
		}
	}
	if !strings.Contains(listScreensQuery, "ORDER BY number") {
		t.Errorf("listScreensQuery does not run oldest first: %s", listScreensQuery)
	}
	if !strings.Contains(screensByIDQuery, "id = ANY($2::uuid[])") {
		t.Errorf("screensByIDQuery = %s", screensByIDQuery)
	}
}

// TestGetScreenQuery_ScopedToChat pins that a screen is found only through its
// own chat, and carries its html.
func TestGetScreenQuery_ScopedToChat(t *testing.T) {
	for _, want := range []string{"conversation_id = $1 AND id = $2", "number, title, html, octet_length(html)"} {
		if !strings.Contains(getScreenQuery, want) {
			t.Errorf("getScreenQuery lacks %q: %s", want, getScreenQuery)
		}
	}
}

func TestDeleteScreensQuery_ScopedToChat(t *testing.T) {
	if deleteScreensQuery != `DELETE FROM assistant_screens WHERE conversation_id = $1` {
		t.Errorf("deleteScreensQuery = %s", deleteScreensQuery)
	}
}
