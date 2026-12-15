package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

// ascDesignerID is an agent whose resolved tool set holds show_screen. No real
// tool set has it yet, so the fake resolver below hands one out by id.
var ascDesignerID = uuid.MustParse("0190a0a0-0000-7000-8000-0000000000d1")

// ascAgents resolves the Assistant to its real set and ascDesignerID to a set
// with show_screen.
type ascAgents struct{ AssistantAgentResolver }

func (a ascAgents) ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error) {
	if id != ascDesignerID {
		return a.AssistantAgentResolver.ResolveByID(ctx, id)
	}
	return &ResolvedAgent{
		AssistantAgent: model.AssistantAgent{ID: id, Key: "designer", Name: "Designer"},
		Set:            assistant.ToolSet{Name: "screens", Tools: []assistant.Tool{{Name: assistant.ToolShowScreen, Kind: assistant.ToolWrite}}},
	}, nil
}

// ascStore is an in-memory AssistantScreenStore over the harness's chats.
type ascStore struct {
	repo *asvRepo

	mu      sync.Mutex
	screens map[uuid.UUID][]model.AssistantScreen // by chat, oldest first
	calls   []string                              // "<method> <chat>"
	created []string                              // the titles stored
}

func (s *ascStore) record(method string, conv uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, method+" "+conv.String())
}

func (s *ascStore) ConversationByAPIKey(_ context.Context, keyID uuid.UUID) (*model.AssistantConversation, error) {
	s.repo.mu.Lock()
	defer s.repo.mu.Unlock()
	for _, c := range s.repo.convs {
		if c.APIKeyID != nil && *c.APIKeyID == keyID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *ascStore) CreateScreen(_ context.Context, conv uuid.UUID, title, html string, limit int) (*model.AssistantScreen, error) {
	s.record("create", conv)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.screens[conv]) >= limit {
		return nil, model.ErrConflict
	}
	sc := model.AssistantScreen{ID: uuid.New(), ConversationID: conv, Number: len(s.screens[conv]) + 1, Title: title, HTML: html, Bytes: len(html)}
	s.screens[conv] = append(s.screens[conv], sc)
	s.created = append(s.created, title)
	sc.HTML = ""
	return &sc, nil
}

func (s *ascStore) ListScreens(_ context.Context, conv uuid.UUID) ([]model.AssistantScreen, error) {
	s.record("list", conv)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []model.AssistantScreen{}
	for _, sc := range s.screens[conv] {
		sc.HTML = ""
		out = append(out, sc)
	}
	return out, nil
}

func (s *ascStore) GetScreen(_ context.Context, conv, id uuid.UUID) (*model.AssistantScreen, error) {
	s.record("get", conv)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sc := range s.screens[conv] {
		if sc.ID == id {
			return &sc, nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *ascStore) ScreensByID(_ context.Context, conv uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]model.AssistantScreen, error) {
	s.record("byid", conv)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uuid.UUID]model.AssistantScreen{}
	for _, sc := range s.screens[conv] {
		if slices.Contains(ids, sc.ID) {
			sc.HTML = ""
			out[sc.ID] = sc
		}
	}
	return out, nil
}

func (s *ascStore) callsCopy() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

// ascEnv is the harness with a screen store and the fake agent resolver.
type ascEnv struct {
	*asvEnv
	store *ascStore
}

func newAscEnv(t *testing.T) *ascEnv {
	t.Helper()
	e := &ascEnv{asvEnv: newAsvEnv(t)}
	e.store = &ascStore{repo: e.repo, screens: map[uuid.UUID][]model.AssistantScreen{}}
	e.svc.screens = e.store
	e.svc.agents = ascAgents{e.svc.agents}
	return e
}

// chat stores a General-kind chat of the agent holding a new key, and returns
// the chat and an auth info carrying that key (a user key, as mintKey's is).
func (e *ascEnv) chat(agent uuid.UUID) (uuid.UUID, *model.AuthInfo) {
	id, key := uuid.New(), uuid.New()
	e.repo.mu.Lock()
	e.repo.convs[id] = &model.AssistantConversation{ID: id, UserID: e.admin.UserID, AgentID: agent, APIKeyID: &key}
	e.repo.mu.Unlock()
	info := *e.admin
	info.KeyID, info.KeyType = key, model.KeyTypeUser
	return id, &info
}

// --- tests ---

func TestShowScreen_StoresOnTheKeysChatAndNumbersIt(t *testing.T) {
	e := newAscEnv(t)
	chat, info := e.chat(ascDesignerID)
	other, _ := e.chat(ascDesignerID)
	ctx := context.Background()

	first, err := e.svc.ShowScreen(ctx, info, "First", "<p>1</p>")
	if err != nil || first.Number != 1 || first.Title != "First" || first.HTML != "" || first.Bytes != 8 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if second, err := e.svc.ShowScreen(ctx, info, "Second", "<p>2</p>"); err != nil || second.Number != 2 {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if n := len(e.store.screens[chat]); n != 2 {
		t.Errorf("the key's chat holds %d screens, want 2", n)
	}
	if n := len(e.store.screens[other]); n != 0 {
		t.Errorf("another chat holds %d screens, want 0", n)
	}
}

func TestShowScreen_ChecksRunInOrder(t *testing.T) {
	ctx := context.Background()
	bigHTML := strings.Repeat("<", model.AssistantScreenMaxBytes+1)
	longTitle := strings.Repeat("t", model.AssistantScreenTitleMaxRunes+1)

	t.Run("gate", func(t *testing.T) {
		e := newAscEnv(t)
		_, info := e.chat(ascDesignerID)
		user := *info
		user.GlobalRole = model.RoleUser
		if _, err := e.svc.ShowScreen(ctx, &user, "T", "<p>"); !errors.Is(err, model.ErrForbidden) || errKey(err) != "" {
			t.Errorf("non-admin: err = %v, want the gate's plain forbidden", err)
		}
		*e.settings.enabled = false
		if _, err := e.svc.ShowScreen(ctx, info, "T", "<p>"); errKey(err) != "assistant_unavailable" {
			t.Errorf("assistant off: err = %v, want assistant_unavailable", err)
		}
	})

	t.Run("gate before the store check", func(t *testing.T) {
		e := newAscEnv(t)
		e.svc.screens = nil
		if _, err := e.svc.ShowScreen(ctx, &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, "T", "<p>"); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("err = %v, want the gate's forbidden", err)
		}
	})

	keyless := map[string]func(e *ascEnv) *model.AuthInfo{
		"a JWT (no key)": func(e *ascEnv) *model.AuthInfo { return e.admin },
		"a system key": func(e *ascEnv) *model.AuthInfo {
			_, info := e.chat(ascDesignerID)
			info.KeyType = model.KeyTypeSystem
			return info
		},
		"a user key no chat holds": func(e *ascEnv) *model.AuthInfo {
			info := *e.admin
			info.KeyID, info.KeyType = uuid.New(), model.KeyTypeUser
			return &info
		},
		"a key with the nil id": func(e *ascEnv) *model.AuthInfo {
			info := *e.admin
			info.KeyType = model.KeyTypeUser
			return &info
		},
	}
	for name, mk := range keyless {
		t.Run("no chat: "+name, func(t *testing.T) {
			e := newAscEnv(t)
			// Everything after the chat check is also wrong, to show the chat
			// check comes first.
			_, err := e.svc.ShowScreen(ctx, mk(e), "", "")
			if !errors.Is(err, model.ErrForbidden) || errKey(err) != "assistant_screens_no_chat" {
				t.Errorf("err = %v, want assistant_screens_no_chat", err)
			}
			if calls := e.store.callsCopy(); len(calls) != 0 {
				t.Errorf("the store was written: %v", calls)
			}
		})
	}

	t.Run("not allowed before the title and html", func(t *testing.T) {
		e := newAscEnv(t)
		_, info := e.chat(asvAssistantAgentID)
		_, err := e.svc.ShowScreen(ctx, info, "", "")
		if !errors.Is(err, model.ErrForbidden) || errKey(err) != "assistant_screens_not_allowed" {
			t.Errorf("err = %v, want assistant_screens_not_allowed", err)
		}
	})

	t.Run("a chat of an agent that is gone", func(t *testing.T) {
		e := newAscEnv(t)
		_, info := e.chat(uuid.New())
		if _, err := e.svc.ShowScreen(ctx, info, "T", "<p>"); errKey(err) != "assistant_agent_unknown" {
			t.Errorf("err = %v, want assistant_agent_unknown", err)
		}
	})

	t.Run("title before html", func(t *testing.T) {
		e := newAscEnv(t)
		_, info := e.chat(ascDesignerID)
		if _, err := e.svc.ShowScreen(ctx, info, longTitle, bigHTML); errKey(err) != "assistant_screen_title_invalid" {
			t.Errorf("err = %v, want assistant_screen_title_invalid", err)
		}
	})

	t.Run("html before the store", func(t *testing.T) {
		e := newAscEnv(t)
		_, info := e.chat(ascDesignerID)
		if _, err := e.svc.ShowScreen(ctx, info, "T", bigHTML); errKey(err) != "assistant_screen_too_large" {
			t.Errorf("err = %v, want assistant_screen_too_large", err)
		}
		if calls := e.store.callsCopy(); len(calls) != 0 {
			t.Errorf("the store was written: %v", calls)
		}
	})
}

func TestShowScreen_Title(t *testing.T) {
	ctx := context.Background()
	multibyte := strings.Repeat("é", model.AssistantScreenTitleMaxRunes) // 80 runes, 160 bytes
	cases := []struct {
		name, title, want string // want "" means refused
	}{
		{"plain", "Layout A", "Layout A"},
		{"trimmed", "  Layout A \t", "Layout A"},
		{"newline inside is removed", "Layout\nA", "LayoutA"},
		{"80 multibyte runes", multibyte, multibyte},
		{"81 runes", multibyte + "é", ""},
		{"spaces only", "   ", ""},
		{"control characters only", "\x00\x01\n\r\t\x7f", ""},
		{"empty", "", ""},
		{"brackets are kept", "[draft] (b)", "[draft] (b)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newAscEnv(t)
			_, info := e.chat(ascDesignerID)
			s, err := e.svc.ShowScreen(ctx, info, c.title, "<p>")
			if c.want == "" {
				if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_screen_title_invalid" {
					t.Fatalf("err = %v, want assistant_screen_title_invalid", err)
				}
				if _, params := model.ErrorKey(err); params["max"] != "80" {
					t.Errorf("params = %v, want max 80", params)
				}
				return
			}
			if err != nil || s.Title != c.want {
				t.Fatalf("s = %+v, err = %v, want title %q", s, err, c.want)
			}
		})
	}
}

func TestShowScreen_HTMLSize(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		n  int
		ok bool
	}{
		"empty":    {0, false},
		"1 byte":   {1, true},
		"at cap":   {model.AssistantScreenMaxBytes, true},
		"one over": {model.AssistantScreenMaxBytes + 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAscEnv(t)
			_, info := e.chat(ascDesignerID)
			_, err := e.svc.ShowScreen(ctx, info, "T", strings.Repeat("<", tc.n))
			if tc.ok != (err == nil) {
				t.Fatalf("err = %v, want ok = %v", err, tc.ok)
			}
			if !tc.ok {
				if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_screen_too_large" {
					t.Errorf("err = %v, want assistant_screen_too_large", err)
				}
			}
		})
	}
	// The cap counts UTF-8 bytes, not characters.
	e := newAscEnv(t)
	_, info := e.chat(ascDesignerID)
	if _, err := e.svc.ShowScreen(ctx, info, "T", strings.Repeat("é", model.AssistantScreenMaxBytes/2+1)); errKey(err) != "assistant_screen_too_large" {
		t.Errorf("multibyte html over the byte cap: err = %v", err)
	}
}

func TestShowScreen_NULsAreRemovedFromTheHTML(t *testing.T) {
	e := newAscEnv(t)
	chat, info := e.chat(ascDesignerID)
	ctx := context.Background()
	s, err := e.svc.ShowScreen(ctx, info, "T", "<p>a\x00b</p>\x00")
	if err != nil || s.Bytes != len("<p>ab</p>") {
		t.Fatalf("s = %+v, err = %v", s, err)
	}
	if got := e.store.screens[chat][0].HTML; got != "<p>ab</p>" {
		t.Errorf("stored %q, want <p>ab</p>", got)
	}
	for _, html := range []string{"\x00", strings.Repeat("\x00", 10)} {
		if _, err := e.svc.ShowScreen(ctx, info, "T", html); errKey(err) != "assistant_screen_too_large" {
			t.Errorf("html of NULs alone: err = %v, want assistant_screen_too_large", err)
		}
	}
	// NULs do not count toward the cap.
	if _, err := e.svc.ShowScreen(ctx, info, "T", strings.Repeat("<", model.AssistantScreenMaxBytes)+"\x00"); err != nil {
		t.Errorf("a screen at the cap plus a NUL: %v", err)
	}
}

func TestShowScreen_LimitIsTheKeyedConflict(t *testing.T) {
	e := newAscEnv(t)
	chat, info := e.chat(ascDesignerID)
	for i := 0; i < model.AssistantScreensPerChat; i++ {
		if _, err := e.svc.ShowScreen(context.Background(), info, "T", "<p>"); err != nil {
			t.Fatalf("screen %d: %v", i+1, err)
		}
	}
	_, err := e.svc.ShowScreen(context.Background(), info, "T", "<p>")
	if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_screen_limit" {
		t.Fatalf("101st: err = %v, want assistant_screen_limit", err)
	}
	if _, params := model.ErrorKey(err); params["max"] != "100" {
		t.Errorf("params = %v, want max 100", params)
	}
	if n := len(e.store.screens[chat]); n != 100 {
		t.Errorf("the chat holds %d screens, want 100", n)
	}
}

func TestShowScreen_StoreErrorIsNotTheLimit(t *testing.T) {
	e := newAscEnv(t)
	_, info := e.chat(ascDesignerID)
	e.svc.screens = ascFailing{e.store}
	_, err := e.svc.ShowScreen(context.Background(), info, "T", "<p>")
	if err == nil || errors.Is(err, model.ErrConflict) || errKey(err) != "" {
		t.Errorf("err = %v, want a plain error", err)
	}
}

// ascFailing fails CreateScreen with a plain error.
type ascFailing struct{ *ascStore }

func (ascFailing) CreateScreen(context.Context, uuid.UUID, string, string, int) (*model.AssistantScreen, error) {
	return nil, errors.New("disk full")
}

func TestScreens_NoStoreIsUnavailable(t *testing.T) {
	e := newAscEnv(t)
	e.svc.screens = nil
	_, info := e.chat(ascDesignerID)
	ctx := context.Background()
	if _, err := e.svc.ShowScreen(ctx, info, "T", "<p>"); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("ShowScreen: err = %v", err)
	}
	if _, err := e.svc.ListScreens(ctx, e.admin, uuid.New()); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("ListScreens: err = %v", err)
	}
	if _, err := e.svc.Screen(ctx, e.admin, uuid.New(), uuid.New()); !errors.Is(err, model.ErrUnavailable) {
		t.Errorf("Screen: err = %v", err)
	}
}

func TestListScreensAndScreen_GoThroughResolve(t *testing.T) {
	e := newAscEnv(t)
	ctx := context.Background()

	// An item chat of the caller's, with a screen stored through its key.
	conv := e.itemConv(t, e.admin.UserID, 1)
	key := uuid.New()
	_ = e.repo.with(conv, func(c *model.AssistantConversation) { c.APIKeyID = &key; c.AgentID = ascDesignerID })
	info := *e.admin
	info.KeyID, info.KeyType = key, model.KeyTypeUser
	shown, err := e.svc.ShowScreen(ctx, &info, "Hello", "<h1>hi</h1>")
	if err != nil {
		t.Fatal(err)
	}

	list, err := e.svc.ListScreens(ctx, e.admin, conv)
	if err != nil || len(list) != 1 || list[0].ID != shown.ID || list[0].HTML != "" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got, err := e.svc.Screen(ctx, e.admin, conv, shown.ID)
	if err != nil || got.HTML != "<h1>hi</h1>" {
		t.Fatalf("screen = %+v, %v", got, err)
	}
	if _, err := e.svc.Screen(ctx, e.admin, conv, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("an unknown screen: err = %v, want not found", err)
	}

	// Another user's chat, a missing chat and a chat on a deleted item answer as
	// an unknown chat, and the store is never read for them.
	before := len(e.store.callsCopy())
	otherUser := uuid.New()
	theirs := e.itemConv(t, otherUser, 2)
	gone := e.itemConv(t, e.admin.UserID, 3)
	e.repo.mu.Lock()
	for id := range e.repo.items {
		if e.repo.items[id].Number == 3 {
			e.repo.deleted[id] = true
		}
	}
	e.repo.mu.Unlock()
	for name, c := range map[string]uuid.UUID{"another user's": theirs, "a missing": uuid.New(), "a deleted item's": gone} {
		if _, err := e.svc.ListScreens(ctx, e.admin, c); errKey(err) != "assistant_conversation_not_found" {
			t.Errorf("ListScreens of %s chat: err = %v", name, err)
		}
		if _, err := e.svc.Screen(ctx, e.admin, c, shown.ID); errKey(err) != "assistant_conversation_not_found" {
			t.Errorf("Screen of %s chat: err = %v", name, err)
		}
	}
	if after := len(e.store.callsCopy()); after != before {
		t.Errorf("the store was read %d times for chats the caller doesn't own", after-before)
	}

	// The caller's own General chat with no row yet holds no screens.
	if list, err := e.svc.ListScreens(ctx, e.admin, e.admin.UserID); err != nil || list == nil || len(list) != 0 {
		t.Errorf("General without a row: %v, %v, want an empty list", list, err)
	}

	// A non-admin is refused before anything is read.
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	if _, err := e.svc.ListScreens(ctx, user, conv); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("ListScreens by a non-admin: err = %v", err)
	}
	if _, err := e.svc.Screen(ctx, user, conv, shown.ID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("Screen by a non-admin: err = %v", err)
	}
}

func TestListAgents_ScreensFlag(t *testing.T) {
	e := newAscEnv(t)
	// The agent list's flag reads the resolved set, which the fake gives the
	// designer through ListResolved.
	e.svc.agents = ascListing{ascAgents{e.svc.agents.(ascAgents).AssistantAgentResolver}}
	got, err := e.svc.ListAgents(context.Background(), e.admin)
	if err != nil {
		t.Fatal(err)
	}
	flags := map[string]bool{}
	for _, a := range got {
		flags[a.Key] = a.Screens
	}
	if len(flags) != 2 || flags["assistant"] || !flags["designer"] {
		t.Errorf("screens flags = %v, want designer only", flags)
	}
}

// ascListing adds the designer to ListResolved.
type ascListing struct{ ascAgents }

func (l ascListing) ListResolved(ctx context.Context) ([]ResolvedAgent, error) {
	out, err := l.AssistantAgentResolver.ListResolved(ctx)
	if err != nil {
		return nil, err
	}
	d, _ := l.ResolveByID(ctx, ascDesignerID)
	return append(out, *d), nil
}
