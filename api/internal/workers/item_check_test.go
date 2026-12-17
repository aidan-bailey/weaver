package workers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// mockItemCheckMarker records what the worker asked of the item-check service.
// indexer, when set, lets a call note how many index/delete calls had finished
// before it, so a test can tell the marker ran after the embedding.
type mockItemCheckMarker struct {
	itemChanged    []uuid.UUID
	commentChanged []uuid.UUID
	markDue        [][]uuid.UUID
	rebuilt        int
	err            error
	// failFirst, when above zero, makes only that many EmbeddingsRebuilt calls
	// return err; the rest succeed.
	failFirst int

	indexer           *mockIndexer
	indexCallsBefore  int
	deleteCallsBefore int
}

func (m *mockItemCheckMarker) note() {
	if m.indexer != nil {
		m.indexCallsBefore = m.indexer.indexCalls
		m.deleteCallsBefore = m.indexer.deleteCalls
	}
}

func (m *mockItemCheckMarker) ItemChanged(_ context.Context, id uuid.UUID) error {
	m.note()
	m.itemChanged = append(m.itemChanged, id)
	return m.err
}

func (m *mockItemCheckMarker) CommentChanged(_ context.Context, id uuid.UUID) error {
	m.note()
	m.commentChanged = append(m.commentChanged, id)
	return m.err
}

func (m *mockItemCheckMarker) MarkDue(_ context.Context, ids []uuid.UUID) error {
	m.markDue = append(m.markDue, ids)
	return m.err
}

func (m *mockItemCheckMarker) EmbeddingsRebuilt(context.Context) error {
	m.rebuilt++
	if m.failFirst > 0 && m.rebuilt > m.failFirst {
		return nil
	}
	return m.err
}

func (m *mockItemCheckMarker) calls() int {
	return len(m.itemChanged) + len(m.commentChanged) + len(m.markDue) + m.rebuilt
}

func TestItemCheckMarkTask_NameMatchesSubject(t *testing.T) {
	task := NewItemCheckMarkTask(&mockItemCheckMarker{}, zerolog.Nop())
	if task.Name() != model.SubjectItemCheckMark {
		t.Fatalf("Name() = %q, want %q", task.Name(), model.SubjectItemCheckMark)
	}
	if task.Name() != "item_check.mark" {
		t.Fatalf("Name() = %q, want the literal item_check.mark", task.Name())
	}
}

func TestItemCheckMarkTask_Execute(t *testing.T) {
	ctx := context.Background()

	t.Run("the payload's IDs reach MarkDue", func(t *testing.T) {
		marker := &mockItemCheckMarker{}
		ids := []uuid.UUID{uuid.New(), uuid.New()}
		payload, _ := json.Marshal(model.ItemCheckMarkEvent{WorkItemIDs: ids})
		if err := NewItemCheckMarkTask(marker, zerolog.Nop()).Execute(ctx, payload); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(marker.markDue) != 1 || len(marker.markDue[0]) != 2 || marker.markDue[0][0] != ids[0] || marker.markDue[0][1] != ids[1] {
			t.Fatalf("MarkDue calls = %v, want one with %v", marker.markDue, ids)
		}
	})

	t.Run("a marker error is returned, so the event is redelivered", func(t *testing.T) {
		boom := errors.New("store down")
		marker := &mockItemCheckMarker{err: boom}
		payload, _ := json.Marshal(model.ItemCheckMarkEvent{WorkItemIDs: []uuid.UUID{uuid.New()}})
		err := NewItemCheckMarkTask(marker, zerolog.Nop()).Execute(ctx, payload)
		if !errors.Is(err, boom) {
			t.Fatalf("Execute error = %v, want %v", err, boom)
		}
	})

	t.Run("an unparsable payload is dropped", func(t *testing.T) {
		marker := &mockItemCheckMarker{}
		if err := NewItemCheckMarkTask(marker, zerolog.Nop()).Execute(ctx, []byte("not json")); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if marker.calls() != 0 {
			t.Fatalf("marker was called %d times for an unparsable payload", marker.calls())
		}
	})
}

func TestEmbedIndexTask_MarksItemChecks(t *testing.T) {
	ctx := context.Background()
	run := func(t *testing.T, entityType string, indexErr error, withMarker bool, markErr error) (*mockItemCheckMarker, *mockIndexer, uuid.UUID, error) {
		t.Helper()
		indexer := &mockIndexer{indexErr: indexErr}
		marker := &mockItemCheckMarker{indexer: indexer, err: markErr}
		task := NewEmbedIndexTask(indexer, enabledSettings(), zerolog.Nop())
		if withMarker {
			task.SetItemChecks(marker)
		}
		id := uuid.New()
		payload, _ := json.Marshal(model.EmbedIndexEvent{EntityType: entityType, EntityID: id})
		return marker, indexer, id, task.Execute(ctx, payload)
	}

	t.Run("a work item event calls ItemChanged after IndexEntity", func(t *testing.T) {
		marker, indexer, id, err := run(t, model.EntityTypeWorkItem, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(marker.itemChanged) != 1 || marker.itemChanged[0] != id || len(marker.commentChanged) != 0 {
			t.Fatalf("itemChanged=%v commentChanged=%v, want just %v", marker.itemChanged, marker.commentChanged, id)
		}
		if marker.indexCallsBefore != 1 || indexer.indexCalls != 1 {
			t.Fatalf("index calls before the mark = %d (total %d), want 1", marker.indexCallsBefore, indexer.indexCalls)
		}
	})

	t.Run("a comment event calls CommentChanged", func(t *testing.T) {
		marker, _, id, err := run(t, model.EntityTypeComment, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(marker.commentChanged) != 1 || marker.commentChanged[0] != id || len(marker.itemChanged) != 0 {
			t.Fatalf("itemChanged=%v commentChanged=%v, want just comment %v", marker.itemChanged, marker.commentChanged, id)
		}
		if marker.indexCallsBefore != 1 {
			t.Fatalf("index calls before the mark = %d, want 1", marker.indexCallsBefore)
		}
	})

	t.Run("a project event calls neither", func(t *testing.T) {
		marker, indexer, _, err := run(t, model.EntityTypeProject, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if marker.calls() != 0 || indexer.indexCalls != 1 {
			t.Fatalf("marker calls = %d, index calls = %d", marker.calls(), indexer.indexCalls)
		}
	})

	t.Run("an indexer error calls neither and is returned", func(t *testing.T) {
		boom := errors.New("ollama down")
		marker, _, _, err := run(t, model.EntityTypeWorkItem, boom, true, nil)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want %v", err, boom)
		}
		if marker.calls() != 0 {
			t.Fatalf("marker was called %d times after an indexer error", marker.calls())
		}
	})

	t.Run("with no marker the task behaves as before", func(t *testing.T) {
		_, indexer, _, err := run(t, model.EntityTypeWorkItem, nil, false, nil)
		if err != nil || indexer.indexCalls != 1 {
			t.Fatalf("err = %v, index calls = %d", err, indexer.indexCalls)
		}
	})

	t.Run("a marker error is returned", func(t *testing.T) {
		boom := errors.New("store down")
		_, _, _, err := run(t, model.EntityTypeWorkItem, nil, true, boom)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want %v", err, boom)
		}
	})
}

func TestEmbedDeleteTask_MarksItemChecks(t *testing.T) {
	ctx := context.Background()
	run := func(t *testing.T, entityType string, deleteErr error, withMarker bool, markErr error) (*mockItemCheckMarker, *mockIndexer, uuid.UUID, error) {
		t.Helper()
		indexer := &mockIndexer{deleteErr: deleteErr}
		marker := &mockItemCheckMarker{indexer: indexer, err: markErr}
		task := NewEmbedDeleteTask(indexer, enabledSettings(), zerolog.Nop())
		if withMarker {
			task.SetItemChecks(marker)
		}
		id := uuid.New()
		payload, _ := json.Marshal(model.EmbedDeleteEvent{EntityType: entityType, EntityID: id})
		return marker, indexer, id, task.Execute(ctx, payload)
	}

	t.Run("a work item event calls ItemChanged after DeleteEmbedding", func(t *testing.T) {
		marker, _, id, err := run(t, model.EntityTypeWorkItem, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(marker.itemChanged) != 1 || marker.itemChanged[0] != id || len(marker.commentChanged) != 0 {
			t.Fatalf("itemChanged=%v commentChanged=%v, want just %v", marker.itemChanged, marker.commentChanged, id)
		}
		if marker.deleteCallsBefore != 1 {
			t.Fatalf("delete calls before the mark = %d, want 1", marker.deleteCallsBefore)
		}
	})

	t.Run("a comment event calls CommentChanged", func(t *testing.T) {
		marker, _, id, err := run(t, model.EntityTypeComment, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(marker.commentChanged) != 1 || marker.commentChanged[0] != id || len(marker.itemChanged) != 0 {
			t.Fatalf("itemChanged=%v commentChanged=%v, want just comment %v", marker.itemChanged, marker.commentChanged, id)
		}
	})

	t.Run("an attachment event calls neither", func(t *testing.T) {
		marker, indexer, _, err := run(t, model.EntityTypeAttachment, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		if marker.calls() != 0 || indexer.deleteCalls != 1 {
			t.Fatalf("marker calls = %d, delete calls = %d", marker.calls(), indexer.deleteCalls)
		}
	})

	t.Run("a delete error calls neither and is returned", func(t *testing.T) {
		boom := errors.New("db down")
		marker, _, _, err := run(t, model.EntityTypeWorkItem, boom, true, nil)
		if !errors.Is(err, boom) || marker.calls() != 0 {
			t.Fatalf("error = %v, marker calls = %d", err, marker.calls())
		}
	})

	t.Run("with no marker the task behaves as before", func(t *testing.T) {
		_, indexer, _, err := run(t, model.EntityTypeWorkItem, nil, false, nil)
		if err != nil || indexer.deleteCalls != 1 {
			t.Fatalf("err = %v, delete calls = %d", err, indexer.deleteCalls)
		}
	})

	t.Run("a marker error is returned", func(t *testing.T) {
		boom := errors.New("store down")
		_, _, _, err := run(t, model.EntityTypeWorkItem, nil, true, boom)
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want %v", err, boom)
		}
	})
}
