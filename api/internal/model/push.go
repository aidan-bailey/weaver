package model

import (
	"time"

	"github.com/google/uuid"
)

// PushSubscription is one device's Web Push endpoint and the keys that encrypt
// to it. It has no JSON tags on purpose: it holds the device's keys, so it is
// never encoded into a response.
type PushSubscription struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	Endpoint      string
	P256dh        string
	Auth          string
	UserAgent     string
	CreatedAt     time.Time
	LastSuccessAt *time.Time
}

// DueSessionWait is one session wait the check claimed.
type DueSessionWait struct {
	SessionID  uuid.UUID
	UserID     uuid.UUID // the item's assignee
	Namespace  string    // slug
	ProjectKey string
	ItemNumber int
	ItemTitle  string
	Group      string // needs_you or your_turn
	WaitReason string // "" when loom gave none
	WaitSince  time.Time
}

// DueChatWait is one chat verdict the check claimed.
type DueChatWait struct {
	ConversationID uuid.UUID
	UserID         uuid.UUID // the chat's owner
	Namespace      string
	ProjectKey     string
	ItemNumber     int
	ItemTitle      string
	AgentKey       string
	AgentName      string
	Gist           string
	AttentionAt    time.Time
}

// PushChatTarget is who an item chat's approval notification goes to, and where it links.
type PushChatTarget struct {
	UserID     uuid.UUID
	Namespace  string
	ProjectKey string
	ItemNumber int
	ItemTitle  string
	AgentKey   string
	AgentName  string
}
