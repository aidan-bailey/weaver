package model

import (
	"strings"
	"time"
	"unicode"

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

// AssistantPick is one click on a screen, as a send names it.
type AssistantPick struct {
	Screen uuid.UUID `json:"screen"`
	Choice string    `json:"choice"`
	Text   string    `json:"text"`
	ID     string    `json:"id,omitempty"`
}

// AssistantStoredPick is a pick as the transcript stores it and the block
// prints it, named by its screen's number and title.
type AssistantStoredPick struct {
	ScreenNumber int    `json:"screen_number"`
	Title        string `json:"title"`
	Choice       string `json:"choice"`
	Text         string `json:"text"`
	ID           string `json:"id,omitempty"`
}

// NormalizeScreenTitle is a screen's title as the API stores it: control
// characters (newlines included) removed, the rest trimmed. A title is never
// cut; one outside 1 to AssistantScreenTitleMaxRunes characters is refused.
// The transcript's show_screen line uses it too, so the page can match a line
// to its screen by title.
func NormalizeScreenTitle(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}
