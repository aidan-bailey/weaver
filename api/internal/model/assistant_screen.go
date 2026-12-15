package model

import (
	"time"

	"github.com/google/uuid"
)

// AssistantScreen is one screen an agent showed on its chat with show_screen.
type AssistantScreen struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"-"`
	Number         int       `json:"number"`
	Title          string    `json:"title"`
	HTML           string    `json:"html,omitempty"` // empty in lists
	Bytes          int       `json:"bytes"`
	CreatedAt      time.Time `json:"created_at"`
}

const (
	// AssistantScreenMaxBytes caps a screen's html, as UTF-8 bytes.
	AssistantScreenMaxBytes = 256 << 10
	// AssistantScreenTitleMaxRunes caps a screen's title, in characters.
	AssistantScreenTitleMaxRunes = 80
	// AssistantScreensPerChat caps the screens one chat holds.
	AssistantScreensPerChat = 100
	// AssistantPicksMax caps the picks sent with one message.
	AssistantPicksMax = 20
)
