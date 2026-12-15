package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantScreenStore stores the screens an agent shows on its chat
// (*repository.AssistantRepository). nil in AssistantDeps.Screens: every
// screen method answers model.ErrUnavailable.
type AssistantScreenStore interface {
	// ConversationByAPIKey returns the chat whose api_key_id is keyID, or
	// model.ErrNotFound.
	ConversationByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantConversation, error)
	// CreateScreen numbers the screen one past the chat's highest; a chat that
	// already holds limit screens answers model.ErrConflict.
	CreateScreen(ctx context.Context, conv uuid.UUID, title, html string, limit int) (*model.AssistantScreen, error)
	ListScreens(ctx context.Context, conv uuid.UUID) ([]model.AssistantScreen, error)
	GetScreen(ctx context.Context, conv, id uuid.UUID) (*model.AssistantScreen, error)
	ScreensByID(ctx context.Context, conv uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]model.AssistantScreen, error)
}

var (
	errAssistantScreensNoChat = model.NewKeyedError(model.ErrForbidden, "assistant_screens_no_chat",
		"screens can be shown only from an assistant chat's own key", nil)
	errAssistantScreensNotAllowed = model.NewKeyedError(model.ErrForbidden, "assistant_screens_not_allowed",
		"this agent can't show screens", nil)
	errAssistantScreenTitleInvalid = model.NewKeyedError(model.ErrValidation, "assistant_screen_title_invalid",
		"a screen's title must be 1 to "+strconv.Itoa(model.AssistantScreenTitleMaxRunes)+" characters",
		map[string]string{"max": strconv.Itoa(model.AssistantScreenTitleMaxRunes)})
	// ErrAssistantScreenTooLarge is also the handler's answer to a body over
	// its route's cap, which can only hold an html over the screen cap.
	ErrAssistantScreenTooLarge = model.NewKeyedError(model.ErrValidation, "assistant_screen_too_large",
		"a screen's html must be 1 byte to "+strconv.Itoa(model.AssistantScreenMaxBytes>>10)+" KiB",
		map[string]string{"max": strconv.Itoa(model.AssistantScreenMaxBytes>>10) + " KiB"})
	errAssistantScreenLimit = model.NewKeyedError(model.ErrConflict, "assistant_screen_limit",
		"this chat already holds "+strconv.Itoa(model.AssistantScreensPerChat)+" screens; tell the user, and suggest New chat",
		map[string]string{"max": strconv.Itoa(model.AssistantScreensPerChat)})
)

// screenStore returns the screen store after the gate, or model.ErrUnavailable
// when the service has none.
func (s *AssistantService) screenStore(ctx context.Context, info *model.AuthInfo) (AssistantScreenStore, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	if s.screens == nil {
		return nil, model.ErrUnavailable
	}
	return s.screens, nil
}

// cleanScreenTitle removes control characters (newlines included) and trims
// the rest. A title is never cut: one outside 1 to 80 characters is refused.
func cleanScreenTitle(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// ShowScreen stores a screen on the chat that holds info's key, numbered one
// past the chat's highest. The chat comes from the key alone: a request whose
// key no chat holds (a JWT, a personal key, a revoked chat key) is refused, as
// is a chat whose agent's tool set lacks show_screen.
func (s *AssistantService) ShowScreen(ctx context.Context, info *model.AuthInfo, title, html string) (*model.AssistantScreen, error) {
	store, err := s.screenStore(ctx, info)
	if err != nil {
		return nil, err
	}
	// A chat's key is a user key (mintKey).
	if info.KeyID == uuid.Nil || info.KeyType != model.KeyTypeUser {
		return nil, errAssistantScreensNoChat
	}
	row, err := store.ConversationByAPIKey(ctx, info.KeyID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAssistantScreensNoChat
	}
	if err != nil {
		return nil, fmt.Errorf("finding the chat of an assistant key: %w", err)
	}
	agent, err := s.agentByID(ctx, row.AgentID)
	if err != nil {
		return nil, err
	}
	if !agent.Set.Has(assistant.ToolShowScreen) {
		return nil, errAssistantScreensNotAllowed
	}
	title = cleanScreenTitle(title)
	if n := utf8.RuneCountInString(title); n == 0 || n > model.AssistantScreenTitleMaxRunes {
		return nil, errAssistantScreenTitleInvalid
	}
	// Postgres TEXT refuses NUL, and an HTML parser drops or replaces it, so a
	// screen never holds one; html of NULs alone is empty.
	html = strings.ReplaceAll(html, "\x00", "")
	if len(html) == 0 || len(html) > model.AssistantScreenMaxBytes {
		return nil, ErrAssistantScreenTooLarge
	}
	screen, err := store.CreateScreen(ctx, row.ID, title, html, model.AssistantScreensPerChat)
	if errors.Is(err, model.ErrConflict) {
		return nil, errAssistantScreenLimit
	}
	if err != nil {
		return nil, fmt.Errorf("storing an assistant screen: %w", err)
	}
	return screen, nil
}

// ListScreens returns the caller's chat's screens, oldest first, without their
// html. Another user's chat answers as an unknown one.
func (s *AssistantService) ListScreens(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) ([]model.AssistantScreen, error) {
	store, err := s.screenStore(ctx, info)
	if err != nil {
		return nil, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return nil, err
	}
	if c.row == nil { // a General chat with no row yet has no screens
		return []model.AssistantScreen{}, nil
	}
	return store.ListScreens(ctx, c.id)
}

// Screen returns one screen of the caller's chat with its html. A missing
// screen answers model.ErrNotFound.
func (s *AssistantService) Screen(ctx context.Context, info *model.AuthInfo, conv, screen uuid.UUID) (*model.AssistantScreen, error) {
	store, err := s.screenStore(ctx, info)
	if err != nil {
		return nil, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return nil, err
	}
	return store.GetScreen(ctx, c.id, screen)
}
