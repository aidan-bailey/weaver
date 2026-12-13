package repository

import (
	"strings"
	"testing"
)

// The document queries run only against Postgres, which no Go test here
// reaches; these pin the shape their callers rely on.
func TestUpsertDocumentQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ON CONFLICT (loom_session_row_id, kind, path) DO UPDATE",
		"updated_at = now()",
		"RETURNING id, created_at, updated_at",
	} {
		if !strings.Contains(upsertDocumentQuery, want) {
			t.Errorf("upsertDocumentQuery lacks %q", want)
		}
	}
}

func TestListDocumentsBySessionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"loom_session_row_id = $1",
		"ORDER BY kind, loom_updated_at DESC NULLS LAST, path",
	} {
		if !strings.Contains(listDocumentsBySessionQuery, want) {
			t.Errorf("listDocumentsBySessionQuery lacks %q", want)
		}
	}
}

func TestListDocumentsForItemQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"JOIN loom_sessions s ON s.id = d.loom_session_row_id",
		"WHERE s.work_item_id = $1",
		"ORDER BY s.created_at DESC, s.id, d.kind, d.loom_updated_at DESC NULLS LAST, d.path",
	} {
		if !strings.Contains(listDocumentsForItemQuery, want) {
			t.Errorf("listDocumentsForItemQuery lacks %q", want)
		}
	}
}

func TestGetDocumentForItemQuery_Shape(t *testing.T) {
	if want := "WHERE d.id = $1 AND s.work_item_id = $2"; !strings.Contains(getDocumentForItemQuery, want) {
		t.Errorf("getDocumentForItemQuery lacks %q", want)
	}
}
