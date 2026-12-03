package repository

import (
	"strings"
	"testing"
)

// The chat queries run only against Postgres, which no Go test here reaches;
// these pin the shape their callers rely on.
func TestListChatsBySessionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"loom_session_row_id = $1",
		"ORDER BY is_current DESC, started_at NULLS LAST, loom_chat_id",
	} {
		if !strings.Contains(listChatsBySessionQuery, want) {
			t.Errorf("listChatsBySessionQuery lacks %q", want)
		}
	}
}

func TestUpsertChatQuery_Shape(t *testing.T) {
	if want := "ON CONFLICT (loom_session_row_id, kind, loom_chat_id) DO UPDATE"; !strings.Contains(upsertChatQuery, want) {
		t.Errorf("upsertChatQuery lacks %q", want)
	}
}
