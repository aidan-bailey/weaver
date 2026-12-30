package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They run the waiting messages' queries of assistant_waiting.go: the order,
// which states each method accepts, the take into the transcript, the unique
// line id and the cascade, which only the database decides.

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// seedWaitingChat makes a temp chat of the user.
func seedWaitingChat(t *testing.T, db *sql.DB, user uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary, agent_id)
		VALUES ($1, $2, NULL, true, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
		id, user); err != nil {
		t.Fatalf("seeding a chat: %v", err)
	}
	return id
}

// newWaiting is a waiting message of the chat whose text is text.
func newWaiting(conv, user uuid.UUID, text, state string) *model.AssistantWaitingMessage {
	return &model.AssistantWaitingMessage{
		ConversationID: conv,
		UserID:         user,
		Mode:           model.AssistantModeNextStep,
		State:          state,
		Content:        json.RawMessage(`{"text": "` + text + `"}`),
		Line:           "line of " + text,
		Request:        json.RawMessage(`{"text": "` + text + `", "tags": []}`),
	}
}

func TestDB_AssistantWaiting(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRepository(db)
	ctx := context.Background()

	add := func(conv uuid.UUID, text, state string, first bool) *model.AssistantWaitingMessage {
		t.Helper()
		m := newWaiting(conv, w.User, text, state)
		if err := r.AddWaiting(ctx, m, first); err != nil {
			t.Fatalf("AddWaiting(%q): %v", text, err)
		}
		return m
	}
	list := func(conv uuid.UUID) []model.AssistantWaitingMessage {
		t.Helper()
		got, err := r.ListWaiting(ctx, conv)
		if err != nil {
			t.Fatalf("ListWaiting: %v", err)
		}
		return got
	}
	order := func(conv uuid.UUID, want ...*model.AssistantWaitingMessage) {
		t.Helper()
		var got, ids []uuid.UUID
		for _, m := range list(conv) {
			got = append(got, m.ID)
		}
		for _, m := range want {
			ids = append(ids, m.ID)
		}
		if !slices.Equal(got, ids) {
			t.Fatalf("ids in order = %v, want %v", got, ids)
		}
	}
	find := func(conv, id uuid.UUID) model.AssistantWaitingMessage {
		t.Helper()
		for _, m := range list(conv) {
			if m.ID == id {
				return m
			}
		}
		t.Fatalf("no waiting message %s", id)
		return model.AssistantWaitingMessage{}
	}
	set := func(id uuid.UUID, state string, line *uuid.UUID) {
		t.Helper()
		if err := r.SetWaitingState(ctx, id, state, line); err != nil {
			t.Fatalf("SetWaitingState(%s): %v", state, err)
		}
	}
	did := func(what string, want bool) func(bool, error) {
		return func(ok bool, err error) {
			t.Helper()
			if err != nil || ok != want {
				t.Errorf("%s = %v, %v, want %v", what, ok, err, want)
			}
		}
	}

	t.Run("add, list and order", func(t *testing.T) {
		conv := seedWaitingChat(t, db, w.User)
		if got := list(conv); got == nil || len(got) != 0 {
			t.Errorf("ListWaiting of an empty chat = %#v, want an empty list", got)
		}
		a := add(conv, "a", model.AssistantWaitingHeld, false)
		b := add(conv, "b", model.AssistantWaitingHeld, false)
		c := add(conv, "c", model.AssistantWaitingHeld, true)
		order(conv, c, a, b)
		if a.ID.Version() != 7 || a.Position >= b.Position || c.Position >= a.Position {
			t.Errorf("ids and positions = %s %d, %d, %d", a.ID, a.Position, b.Position, c.Position)
		}
		if a.CreatedAt.IsZero() || a.CreatedAt.Location() != time.UTC {
			t.Errorf("CreatedAt = %v, want a UTC time", a.CreatedAt)
		}
		got := find(conv, a.ID)
		if got.ConversationID != conv || got.UserID != w.User || got.Position != a.Position ||
			got.Mode != model.AssistantModeNextStep || got.State != model.AssistantWaitingHeld || got.LineID != nil ||
			string(got.Content) != `{"text": "a"}` || got.Line != "line of a" ||
			string(got.Request) != `{"tags": [], "text": "a"}` || !got.CreatedAt.Equal(a.CreatedAt) || got.CreatedAt.Location() != time.UTC {
			t.Errorf("stored row = %+v", got)
		}
	})

	t.Run("a line id is kept and unique", func(t *testing.T) {
		conv := seedWaitingChat(t, db, w.User)
		a := add(conv, "a", model.AssistantWaitingHeld, false)
		b := add(conv, "b", model.AssistantWaitingHeld, false)
		line := uuid.New()
		set(a.ID, model.AssistantWaitingHanded, &line)
		if got := find(conv, a.ID); got.State != model.AssistantWaitingHanded || got.LineID == nil || *got.LineID != line {
			t.Errorf("after the hand-over = %+v", got)
		}
		if err := r.SetWaitingState(ctx, b.ID, model.AssistantWaitingHanded, &line); err == nil {
			t.Error("a second row took the same line id")
		}
		set(a.ID, model.AssistantWaitingHeld, nil)
		if got := find(conv, a.ID); got.State != model.AssistantWaitingHeld || got.LineID != nil {
			t.Errorf("after taking it back = %+v", got)
		}
		m := newWaiting(conv, w.User, "written", model.AssistantWaitingHanded)
		m.LineID = &line
		if err := r.AddWaiting(ctx, m, false); err != nil {
			t.Fatalf("AddWaiting with a line id: %v", err)
		}
		if got := find(conv, m.ID); got.LineID == nil || *got.LineID != line {
			t.Errorf("added row's line id = %v, want %s", got.LineID, line)
		}
	})

	t.Run("an unknown mode or state is refused", func(t *testing.T) {
		conv := seedWaitingChat(t, db, w.User)
		bad := newWaiting(conv, w.User, "a", "sent")
		if err := r.AddWaiting(ctx, bad, false); err == nil {
			t.Error("state sent was stored")
		}
		bad = newWaiting(conv, w.User, "a", model.AssistantWaitingHeld)
		bad.Mode = "soon"
		if err := r.AddWaiting(ctx, bad, false); err == nil {
			t.Error("mode soon was stored")
		}
		for _, mode := range []string{model.AssistantModeNextStep, model.AssistantModeNow, model.AssistantModeWhenFinished} {
			m := newWaiting(conv, w.User, mode, model.AssistantWaitingFailed)
			m.Mode = mode
			if err := r.AddWaiting(ctx, m, false); err != nil {
				t.Errorf("mode %s: %v", mode, err)
			}
		}
	})

	t.Run("promote", func(t *testing.T) {
		conv, other := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		a := add(conv, "a", model.AssistantWaitingHeld, false)
		b := add(conv, "b", model.AssistantWaitingHeld, false)
		c := add(conv, "c", model.AssistantWaitingFailed, false)
		d := add(conv, "d", model.AssistantWaitingHeld, false)
		line := uuid.New()
		set(d.ID, model.AssistantWaitingHanded, &line)

		did("PromoteWaiting(another chat's id)", false)(r.PromoteWaiting(ctx, other, b.ID))
		did("PromoteWaiting(failed)", false)(r.PromoteWaiting(ctx, conv, c.ID))
		order(conv, a, b, c, d)
		did("PromoteWaiting(held)", true)(r.PromoteWaiting(ctx, conv, b.ID))
		order(conv, b, a, c, d)
		if got := find(conv, b.ID); got.Mode != model.AssistantModeNow || got.State != model.AssistantWaitingHeld {
			t.Errorf("promoted row = %+v, want mode now", got)
		}
		did("PromoteWaiting(handed)", true)(r.PromoteWaiting(ctx, conv, d.ID))
		order(conv, d, b, a, c)
		if got := find(conv, d.ID); got.Mode != model.AssistantModeNow || got.State != model.AssistantWaitingHanded ||
			got.LineID == nil || *got.LineID != line {
			t.Errorf("promoted handed row = %+v, want mode now and its line id", got)
		}
		if got := find(conv, a.ID); got.Mode != model.AssistantModeNextStep {
			t.Errorf("another row's mode = %s", got.Mode)
		}
	})

	t.Run("requeue", func(t *testing.T) {
		conv, other := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		a := add(conv, "a", model.AssistantWaitingHeld, false)
		b := add(conv, "b", model.AssistantWaitingHeld, false)
		c := add(conv, "c", model.AssistantWaitingHeld, false)
		line := uuid.New()
		set(a.ID, model.AssistantWaitingFailed, &line)
		again := func(conv, id uuid.UUID) *model.AssistantWaitingMessage {
			m := newWaiting(conv, w.User, "again", model.AssistantWaitingHeld)
			m.ID, m.Mode = id, model.AssistantModeWhenFinished
			return m
		}

		for name, m := range map[string]*model.AssistantWaitingMessage{
			"a held one":   again(conv, b.ID),
			"another chat": again(other, a.ID),
			"none":         again(conv, uuid.New()),
		} {
			did("RequeueWaiting("+name+")", false)(r.RequeueWaiting(ctx, m, false))
		}
		order(conv, a, b, c)
		order(other)
		for _, text := range []string{find(conv, a.ID).Line, find(conv, b.ID).Line} {
			if text == "line of again" {
				t.Error("a refused requeue changed a row")
			}
		}

		m := again(conv, a.ID)
		did("RequeueWaiting(failed)", true)(r.RequeueWaiting(ctx, m, false))
		order(conv, b, c, a)
		got := find(conv, a.ID)
		if got.State != model.AssistantWaitingHeld || got.Mode != model.AssistantModeWhenFinished || got.UserID != w.User ||
			string(got.Content) != `{"text": "again"}` || got.Line != "line of again" || string(got.Request) != `{"tags": [], "text": "again"}` {
			t.Errorf("requeued row = %+v", got)
		}
		if got.LineID == nil || *got.LineID != line || m.LineID == nil || *m.LineID != line {
			t.Errorf("line ids %v and %v, want %s", got.LineID, m.LineID, line)
		}
		if m.Position != got.Position || !m.CreatedAt.Equal(a.CreatedAt) || m.CreatedAt.Location() != time.UTC {
			t.Errorf("answered %+v, stored %+v", m, got)
		}

		set(c.ID, model.AssistantWaitingFailed, nil)
		m = again(conv, c.ID)
		did("RequeueWaiting(first, never written)", true)(r.RequeueWaiting(ctx, m, true))
		order(conv, c, b, a)
		if m.LineID != nil || find(conv, c.ID).LineID != nil {
			t.Errorf("line ids %v and %v, want none", m.LineID, find(conv, c.ID).LineID)
		}
	})

	t.Run("cancel and delete", func(t *testing.T) {
		conv, other := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		held := add(conv, "held", model.AssistantWaitingHeld, false)
		written := add(conv, "written", model.AssistantWaitingHeld, false)
		line := uuid.New()
		set(written.ID, model.AssistantWaitingHeld, &line)
		handed := add(conv, "handed", model.AssistantWaitingHanded, false)
		failed := add(conv, "failed", model.AssistantWaitingFailed, false)

		did("CancelWaiting(another chat's id)", false)(r.CancelWaiting(ctx, other, held.ID))
		did("CancelWaiting(handed)", false)(r.CancelWaiting(ctx, conv, handed.ID))
		did("CancelWaiting(held with a line id)", false)(r.CancelWaiting(ctx, conv, written.ID))
		order(conv, held, written, handed, failed)
		did("CancelWaiting(held)", true)(r.CancelWaiting(ctx, conv, held.ID))
		did("CancelWaiting(failed)", true)(r.CancelWaiting(ctx, conv, failed.ID))
		did("CancelWaiting(gone)", false)(r.CancelWaiting(ctx, conv, failed.ID))
		order(conv, written, handed)

		if err := r.DeleteWaiting(ctx, other, handed.ID); err != nil {
			t.Fatal(err)
		}
		order(conv, written, handed)
		if err := r.DeleteWaiting(ctx, conv, handed.ID); err != nil {
			t.Fatal(err)
		}
		order(conv, written)
	})

	t.Run("take into the transcript", func(t *testing.T) {
		conv, other := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		before := &model.AssistantMessage{ConversationID: conv, UserID: w.User, Role: model.AssistantRoleAssistant, Content: json.RawMessage(`{"text": "reply"}`)}
		if err := r.AppendMessage(ctx, before); err != nil {
			t.Fatal(err)
		}
		a := add(conv, "a", model.AssistantWaitingHeld, false)
		b := add(conv, "b", model.AssistantWaitingHeld, false)
		line := uuid.New()
		set(a.ID, model.AssistantWaitingHanded, &line)

		for name, take := range map[string][2]uuid.UUID{
			"an unknown line": {conv, uuid.New()},
			"another chat":    {other, line},
			"a missing chat":  {uuid.New(), line},
		} {
			if m, id, err := r.TakeWaiting(ctx, take[0], take[1]); err != nil || m != nil || id != uuid.Nil {
				t.Errorf("TakeWaiting(%s) = %+v, %s, %v, want none", name, m, id, err)
			}
		}
		m, id, err := r.TakeWaiting(ctx, conv, line)
		if err != nil || m == nil || id != a.ID {
			t.Fatalf("TakeWaiting = %+v, %s, %v, want the message that was %s", m, id, err, a.ID)
		}
		if m.ID == a.ID || m.ID.Version() != 7 || m.ConversationID != conv || m.UserID != w.User || m.Role != model.AssistantRoleUser ||
			string(m.Content) != `{"text": "a"}` || m.CreatedAt.IsZero() || m.CreatedAt.Location() != time.UTC {
			t.Errorf("message = %+v", m)
		}
		if again, id, err := r.TakeWaiting(ctx, conv, line); err != nil || again != nil || id != uuid.Nil {
			t.Errorf("a second TakeWaiting = %+v, %s, %v, want none", again, id, err)
		}
		order(conv, b)
		transcript, err := r.ListMessages(ctx, conv, nil, 100)
		if err != nil || len(transcript) != 2 || transcript[0].ID != before.ID || transcript[1].ID != m.ID ||
			transcript[1].Role != model.AssistantRoleUser {
			t.Errorf("transcript = %+v, %v, want the reply, then the message once", transcript, err)
		}

		// Only the chat's own user message can be taken out again.
		for _, id := range []struct{ conv, msg uuid.UUID }{{other, m.ID}, {conv, before.ID}} {
			if err := r.DeleteMessage(ctx, id.conv, id.msg); err != nil {
				t.Fatal(err)
			}
		}
		if transcript, err = r.ListMessages(ctx, conv, nil, 100); err != nil || len(transcript) != 2 {
			t.Errorf("transcript = %+v, %v, want both messages still there", transcript, err)
		}
		if err := r.DeleteMessage(ctx, conv, m.ID); err != nil {
			t.Fatal(err)
		}
		if transcript, err = r.ListMessages(ctx, conv, nil, 100); err != nil || len(transcript) != 1 || transcript[0].ID != before.ID {
			t.Errorf("transcript after DeleteMessage = %+v, %v, want only the reply", transcript, err)
		}
	})

	t.Run("fail", func(t *testing.T) {
		// keep is nil below, so every other chat's rows must go first.
		if _, err := db.Exec(`DELETE FROM assistant_waiting_messages`); err != nil {
			t.Fatal(err)
		}
		convA, convB, convC := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		lines := map[uuid.UUID]uuid.UUID{}
		states := func(conv uuid.UUID, want ...string) {
			t.Helper()
			var got []string
			for _, m := range list(conv) {
				got = append(got, m.State)
				// The runner, not a failure, says what became of a line.
				if line, written := lines[m.ID]; written != (m.LineID != nil) || written && *m.LineID != line {
					t.Errorf("a %s row has line id %v, want %v", m.State, m.LineID, line)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("states = %v, want %v", got, want)
			}
		}
		handed := func(conv uuid.UUID, text string) *model.AssistantWaitingMessage {
			t.Helper()
			m := add(conv, text, model.AssistantWaitingHeld, false)
			line := uuid.New()
			set(m.ID, model.AssistantWaitingHanded, &line)
			lines[m.ID] = line
			return m
		}
		const held, sent, failed = model.AssistantWaitingHeld, model.AssistantWaitingHanded, model.AssistantWaitingFailed

		handed(convA, "a1")
		kept := handed(convA, "a2")
		add(convA, "a3", held, false)
		handed(convB, "b1")
		add(convC, "c1", held, false)

		did("FailWaiting", true)(r.FailWaiting(ctx, convA, kept.ID))
		states(convA, failed, sent, failed)
		states(convB, sent)
		did("FailWaiting with nothing left but except", false)(r.FailWaiting(ctx, convA, kept.ID))
		did("FailWaiting(no exception)", true)(r.FailWaiting(ctx, convA, uuid.Nil))
		states(convA, failed, failed, failed)

		if err := r.FailWaitingElsewhere(ctx, []uuid.UUID{convB}); err != nil {
			t.Fatal(err)
		}
		states(convB, sent)
		states(convC, failed)
		if err := r.FailWaitingElsewhere(ctx, nil); err != nil {
			t.Fatal(err)
		}
		states(convB, failed)

		add(convB, "b2", held, false)
		if err := r.FailWaitingElsewhere(ctx, []uuid.UUID{}); err != nil {
			t.Fatal(err)
		}
		states(convB, failed, failed)
	})

	t.Run("sent, its row not deleted yet", func(t *testing.T) {
		convA, convB, convC := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		names := func(conv, id uuid.UUID, role string) {
			t.Helper()
			if err := r.AppendMessage(ctx, &model.AssistantMessage{ConversationID: conv, UserID: w.User, Role: role,
				Content: json.RawMessage(`{"text": "a", "waiting_id": "` + id.String() + `"}`)}); err != nil {
				t.Fatal(err)
			}
		}
		sent := add(convA, "sent", model.AssistantWaitingFailed, false)
		twice := add(convA, "twice", model.AssistantWaitingHanded, false)
		waits := add(convA, "waits", model.AssistantWaitingHeld, false)
		names(convA, sent.ID, model.AssistantRoleUser)
		names(convA, twice.ID, model.AssistantRoleUser)
		names(convA, twice.ID, model.AssistantRoleUser)
		names(convA, waits.ID, model.AssistantRoleAssistant) // no message of a person
		elsewhere := add(convB, "elsewhere", model.AssistantWaitingFailed, false)
		names(convA, elsewhere.ID, model.AssistantRoleUser) // another chat's
		other := add(convC, "other", model.AssistantWaitingFailed, false)
		names(convC, other.ID, model.AssistantRoleUser)

		chats, err := r.ListSentWaiting(ctx)
		if err != nil || len(chats) != 2 || !slices.Contains(chats, convA) || !slices.Contains(chats, convC) {
			t.Fatalf("ListSentWaiting = %v, %v, want %s and %s", chats, err, convA, convC)
		}
		if err := r.DeleteSentWaiting(ctx, convA); err != nil {
			t.Fatal(err)
		}
		order(convA, waits)
		order(convB, elsewhere)
		order(convC, other)
		if chats, err := r.ListSentWaiting(ctx); err != nil || !slices.Equal(chats, []uuid.UUID{convC}) {
			t.Errorf("ListSentWaiting = %v, %v, want only %s", chats, err, convC)
		}
	})

	t.Run("clear, reset and delete the chat", func(t *testing.T) {
		convA, convB := seedWaitingChat(t, db, w.User), seedWaitingChat(t, db, w.User)
		add(convA, "a", model.AssistantWaitingHeld, false)
		b := add(convB, "b", model.AssistantWaitingHeld, false)
		if err := r.ClearWaiting(ctx, convA); err != nil {
			t.Fatal(err)
		}
		order(convA)
		order(convB, b)

		add(convA, "again", model.AssistantWaitingFailed, false)
		if err := r.ResetConversation(ctx, convA); err != nil {
			t.Fatal(err)
		}
		order(convA)
		order(convB, b)

		if _, err := db.Exec(`DELETE FROM assistant_conversations WHERE id = $1`, convB); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM assistant_waiting_messages WHERE conversation_id = $1`, convB).Scan(&n); err != nil || n != 0 {
			t.Errorf("rows left after deleting the chat = %d, %v, want 0", n, err)
		}
	})
}

// A take that arrives while a New chat holds the chat's row waits for it and
// finds its message gone: nothing lands in the emptied transcript, and the two
// never deadlock on the row and the chat.
func TestDB_AssistantWaiting_TakeWaitsForAReset(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRepository(db)
	ctx := context.Background()
	conv := seedWaitingChat(t, db, w.User)
	line := uuid.New()
	m := newWaiting(conv, w.User, "a", model.AssistantWaitingHanded)
	m.LineID = &line
	if err := r.AddWaiting(ctx, m, false); err != nil {
		t.Fatal(err)
	}

	// A ResetConversation that has locked the chat and not yet deleted.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked uuid.UUID
	if err := tx.QueryRowContext(ctx, lockScreenChatQuery, conv).Scan(&locked); err != nil {
		t.Fatal(err)
	}

	type taken struct {
		m   *model.AssistantMessage
		err error
	}
	done := make(chan taken, 1)
	go func() {
		m, _, err := r.TakeWaiting(ctx, conv, line)
		done <- taken{m, err}
	}()
	select {
	case got := <-done:
		t.Fatalf("the take finished (%+v, %v) while the chat was being reset", got.m, got.err)
	case <-time.After(500 * time.Millisecond):
	}
	if _, err := tx.ExecContext(ctx, clearWaitingQuery, conv); err != nil {
		t.Fatalf("the reset's delete: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || got.m != nil {
		t.Errorf("TakeWaiting = %+v, %v, want nil, nil", got.m, got.err)
	}
	if msgs, err := r.ListMessages(ctx, conv, nil, 10); err != nil || len(msgs) != 0 {
		t.Errorf("transcript = %+v, %v, want none", msgs, err)
	}
}
