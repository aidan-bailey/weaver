package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// screen queries of assistant_screen.go: the numbering under the chat's row
// lock, the cap, the cascade and the reset, which only the database decides.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_AssistantScreens(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRepository(db)
	ctx := context.Background()

	seedChat := func() uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary, agent_id)
			VALUES ($1, $2, NULL, true, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
			id, w.User); err != nil {
			t.Fatalf("seeding a chat: %v", err)
		}
		return id
	}
	convA, convB := seedChat(), seedChat()
	create := func(conv uuid.UUID, title, html string) *model.AssistantScreen {
		t.Helper()
		s, err := r.CreateScreen(ctx, conv, title, html, model.AssistantScreensPerChat)
		if err != nil {
			t.Fatalf("CreateScreen(%q): %v", title, err)
		}
		return s
	}

	htmls := []string{"<h1>one</h1>", "<h1>zwei ü</h1>", "<h1>three</h1>"}
	var made []*model.AssistantScreen
	for i, h := range htmls {
		s := create(convA, fmt.Sprintf("Screen %d", i+1), h)
		if s.Number != i+1 {
			t.Errorf("screen %d: Number = %d, want %d", i+1, s.Number, i+1)
		}
		made = append(made, s)
	}
	b1 := create(convB, "Other chat", "<p>b</p>")
	if b1.Number != 1 {
		t.Errorf("first screen of chat B: Number = %d, want 1", b1.Number)
	}

	list, err := r.ListScreens(ctx, convA)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListScreens = %d screens, %v, want 3", len(list), err)
	}
	for i, s := range list {
		if s.ID != made[i].ID || s.Number != i+1 || s.HTML != "" || s.Bytes != len(htmls[i]) || s.Title != made[i].Title {
			t.Errorf("list[%d] = %+v, want id %s number %d, no html, %d bytes", i, s, made[i].ID, i+1, len(htmls[i]))
		}
	}

	got, err := r.GetScreen(ctx, convA, made[1].ID)
	if err != nil || got.HTML != htmls[1] || got.Bytes != len(htmls[1]) || got.Number != 2 {
		t.Errorf("GetScreen = %+v, %v, want screen 2 with its html and %d bytes", got, err, len(htmls[1]))
	}
	if _, err := r.GetScreen(ctx, convB, made[0].ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetScreen(convB, a screen of convA) err = %v, want ErrNotFound", err)
	}

	if _, err := r.CreateScreen(ctx, convA, "Fourth", "<p>4</p>", 3); !errors.Is(err, model.ErrConflict) {
		t.Errorf("a fourth screen with max 3: err = %v, want ErrConflict", err)
	}
	if _, err := r.CreateScreen(ctx, uuid.New(), "Nobody", "<p></p>", 3); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a screen on a missing chat: err = %v, want ErrNotFound", err)
	}

	byID, err := r.ScreensByID(ctx, convA, []uuid.UUID{made[0].ID, b1.ID, uuid.New()})
	if err != nil || len(byID) != 1 || byID[made[0].ID].Title != made[0].Title || byID[made[0].ID].HTML != "" {
		t.Errorf("ScreensByID = %+v, %v, want only the first screen of A, without html", byID, err)
	}
	if byID, err := r.ScreensByID(ctx, convA, nil); err != nil || len(byID) != 0 {
		t.Errorf("ScreensByID(no ids) = %+v, %v, want empty", byID, err)
	}

	// Ten calls at once on a fresh chat take the numbers 1 to 10, each once.
	convC := seedChat()
	numbers := make(chan int, 10)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := r.CreateScreen(ctx, convC, "Racer", "<p>race</p>", model.AssistantScreensPerChat)
			if err != nil {
				t.Errorf("concurrent CreateScreen: %v", err)
				return
			}
			numbers <- s.Number
		}()
	}
	wg.Wait()
	close(numbers)
	seen := map[int]int{}
	for n := range numbers {
		seen[n]++
	}
	for n := 1; n <= 10; n++ {
		if seen[n] != 1 {
			t.Errorf("number %d was taken %d times, want once (all: %v)", n, seen[n], seen)
		}
	}

	// New chat deletes the screens and numbering starts again.
	if err := r.ResetConversation(ctx, convA); err != nil {
		t.Fatal(err)
	}
	if list, err := r.ListScreens(ctx, convA); err != nil || len(list) != 0 {
		t.Errorf("ListScreens after the reset = %d screens, %v, want none", len(list), err)
	}
	if s := create(convA, "After reset", "<p>x</p>"); s.Number != 1 {
		t.Errorf("first screen after the reset: Number = %d, want 1", s.Number)
	}
	if list, _ := r.ListScreens(ctx, convB); len(list) != 1 {
		t.Errorf("the reset of A left B with %d screens, want 1", len(list))
	}

	// Deleting the chat deletes its screens.
	if _, err := db.Exec(`DELETE FROM assistant_conversations WHERE id = $1`, convB); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM assistant_screens WHERE conversation_id = $1`, convB).Scan(&n); err != nil || n != 0 {
		t.Errorf("screens left after deleting the chat = %d, %v, want 0", n, err)
	}

	// The chat is found by its key.
	keyID := uuid.New()
	if _, err := db.Exec(`INSERT INTO api_keys (id, user_id, name, key_hash, key_prefix) VALUES ($1, $2, 'chat key', $3, 'wvr_test')`,
		keyID, w.User, "hash-"+keyID.String()); err != nil {
		t.Fatalf("seeding an API key: %v", err)
	}
	if _, err := r.ConversationByAPIKey(ctx, keyID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ConversationByAPIKey before SetAPIKey: err = %v, want ErrNotFound", err)
	}
	if err := r.SetAPIKey(ctx, convA, &keyID); err != nil {
		t.Fatal(err)
	}
	if c, err := r.ConversationByAPIKey(ctx, keyID); err != nil || c.ID != convA {
		t.Errorf("ConversationByAPIKey = %+v, %v, want chat A", c, err)
	}
	if _, err := r.ConversationByAPIKey(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ConversationByAPIKey(random) err = %v, want ErrNotFound", err)
	}
}

// A New chat that arrives while a CreateScreen holds the chat's row waits for
// it, then deletes the screen: no screen outlives the reset.
func TestDB_ResetConversation_WaitsForAnInFlightCreateScreen(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRepository(db)
	ctx := context.Background()
	conv := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary, agent_id)
		VALUES ($1, $2, NULL, true, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
		conv, w.User); err != nil {
		t.Fatalf("seeding a chat: %v", err)
	}

	// A CreateScreen that has locked the chat and inserted, and not committed.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked uuid.UUID
	if err := tx.QueryRowContext(ctx, lockScreenChatQuery, conv).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	var created time.Time
	if err := tx.QueryRowContext(ctx, insertScreenQuery, uuid.New(), conv, 1, "In flight", "<p>x</p>").Scan(&created); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- r.ResetConversation(ctx, conv) }()
	select {
	case err := <-done:
		t.Fatalf("the reset finished (%v) while a screen was being created on the chat", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ResetConversation: %v", err)
	}
	if list, err := r.ListScreens(ctx, conv); err != nil || len(list) != 0 {
		t.Errorf("ListScreens after the reset = %d screens, %v, want none", len(list), err)
	}
}
